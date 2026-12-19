// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// The web page's sign-in (#111): a sign-in page, then a session cookie, so
// the page can sign people out when nobody's using it (WEB_SESSION_IDLE) and
// on Sign out, which HTTP basic authentication can't. Remember me keeps a
// browser signed in for WEB_SESSION_REMEMBER, used or not. Sessions are kept
// in memory only (Paul, 2026-12-19): a service restart signs everyone out.
// Only /metrics still takes basic authentication, for Prometheus.

// sessions are the signed-in browsers. Each is known by a SHA-256 of its
// cookie's random token, so the map never holds what the cookie carries.
type sessions struct {
	idle   time.Duration // 0: no idle limit
	keep   time.Duration // Remember me; 0: not offered
	secure bool          // HTTPS: a Secure __Host- cookie
	now    func() time.Time
	mu     sync.Mutex
	m      map[[32]byte]*session
	steps  map[[32]byte]*secondStep // signed in with the password, waiting for the code (#109)
}

// secondStep is a sign-in that got the password right and waits for a code
// from the authenticator app or a recovery code (#109).
type secondStep struct {
	user     string
	remember bool
	started  time.Time
	wrong    int // wrong codes typed for it
}

// Second steps last secondStepTime, take at most secondStepTries wrong
// codes (each also counts towards the address's lockout), and at most
// sessionCap are kept at once.
const (
	secondStepTime  = 5 * time.Minute
	secondStepTries = 5
)

type session struct {
	user     string
	remember bool
	started  time.Time
	last     time.Time // the last time someone used the page
}

// sessionCap is the most sessions kept at once; past it, the one used
// longest ago goes, so signing in again and again can't fill memory.
const sessionCap = 1000

// idleHeader marks a request the page made by itself (its refreshes) while
// nobody has touched it: it doesn't keep the session from timing out.
const idleHeader = "X-DropTrace-Idle"

func newSessions(cfg *config.Config) *sessions {
	return &sessions{idle: cfg.SessionIdle, keep: cfg.SessionKeep, secure: cfg.WebTLS, now: time.Now, m: map[[32]byte]*session{}, steps: map[[32]byte]*secondStep{}}
}

func (s *sessions) cookieName() string {
	if s.secure {
		return "__Host-droptrace" // only over HTTPS, for this host, for every path
	}
	return "droptrace"
}

func (s *sessions) stepCookieName() string { return s.cookieName() + "-step" }

// startStep keeps a sign-in that got the password right until its code is
// typed, with a cookie of its own that lasts as long.
func (s *sessions) startStep(rw http.ResponseWriter, user string, remember bool) {
	var tok [32]byte
	rand.Read(tok[:])
	value := base64.RawURLEncoding.EncodeToString(tok[:])
	now := s.now()
	s.mu.Lock()
	if s.steps == nil {
		s.steps = map[[32]byte]*secondStep{}
	}
	for k, v := range s.steps {
		if now.Sub(v.started) >= secondStepTime {
			delete(s.steps, k)
		}
	}
	if len(s.steps) >= sessionCap {
		var oldest [32]byte
		var at time.Time
		for k, v := range s.steps {
			if at.IsZero() || v.started.Before(at) {
				oldest, at = k, v.started
			}
		}
		delete(s.steps, oldest)
	}
	s.steps[sha256.Sum256([]byte(value))] = &secondStep{user: user, remember: remember, started: now}
	s.mu.Unlock()
	http.SetCookie(rw, &http.Cookie{Name: s.stepCookieName(), Value: value, Path: "/", MaxAge: int(secondStepTime / time.Second), HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode}) // #nosec G124 -- as in start
}

// step is the request's second step waiting for its code, and its key; nil
// when there's none (or it ran out of time).
func (s *sessions) step(r *http.Request) (*secondStep, [32]byte) {
	var key [32]byte
	c, err := r.Cookie(s.stepCookieName())
	if err != nil || c.Value == "" {
		return nil, key
	}
	key = sha256.Sum256([]byte(c.Value))
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.steps[key]
	if v != nil && s.now().Sub(v.started) >= secondStepTime {
		delete(s.steps, key)
		v = nil
	}
	return v, key
}

// stepWrong counts a wrong code against a second step; at secondStepTries
// the step ends, and the password has to be typed again.
func (s *sessions) stepWrong(key [32]byte) (over bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.steps[key]
	if v == nil {
		return true
	}
	v.wrong++
	if v.wrong >= secondStepTries {
		delete(s.steps, key)
		return true
	}
	return false
}

// endStep forgets a second step and clears its cookie.
func (s *sessions) endStep(rw http.ResponseWriter, key [32]byte) {
	s.mu.Lock()
	delete(s.steps, key)
	s.mu.Unlock()
	http.SetCookie(rw, &http.Cookie{Name: s.stepCookieName(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode}) // #nosec G124 -- as in start
}

// key is the request's session's key (a SHA-256 of its cookie), for
// two-step sign-in's setup to belong to one session; ok is false without a
// live one.
func (s *sessions) key(r *http.Request) (key [32]byte, ok bool) {
	c, err := r.Cookie(s.cookieName())
	if err != nil || c.Value == "" {
		return key, false
	}
	key = sha256.Sum256([]byte(c.Value))
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.m[key]
	return key, v != nil && !s.expired(v, s.now())
}

// expired says a session is over at now.
func (s *sessions) expired(v *session, now time.Time) bool {
	if v.remember {
		return now.Sub(v.started) >= s.keep
	}
	return s.idle > 0 && now.Sub(v.last) >= s.idle
}

// start signs a browser in: a new session and its cookie.
func (s *sessions) start(rw http.ResponseWriter, user string, remember bool) {
	remember = remember && s.keep > 0
	var tok [32]byte
	rand.Read(tok[:])
	value := base64.RawURLEncoding.EncodeToString(tok[:])
	now := s.now()
	s.mu.Lock()
	for k, v := range s.m {
		if s.expired(v, now) {
			delete(s.m, k)
		}
	}
	if len(s.m) >= sessionCap {
		var oldest [32]byte
		var at time.Time
		for k, v := range s.m {
			if at.IsZero() || v.last.Before(at) {
				oldest, at = k, v.last
			}
		}
		delete(s.m, oldest)
	}
	s.m[sha256.Sum256([]byte(value))] = &session{user: user, remember: remember, started: now, last: now}
	s.mu.Unlock()
	c := &http.Cookie{Name: s.cookieName(), Value: value, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode} // #nosec G124 -- Secure over HTTPS; with WEB_TLS off a browser would drop a Secure cookie
	if remember {
		c.MaxAge = int(s.keep / time.Second)
	}
	http.SetCookie(rw, c)
}

// check says the request carries a live session, and notes that the page
// was used unless the page says nobody touched it.
func (s *sessions) check(r *http.Request) bool {
	c, err := r.Cookie(s.cookieName())
	if err != nil || c.Value == "" {
		return false
	}
	key := sha256.Sum256([]byte(c.Value))
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.m[key]
	if v == nil {
		return false
	}
	if s.expired(v, now) {
		delete(s.m, key)
		return false
	}
	if r.Header.Get(idleHeader) != "1" {
		v.last = now
	}
	return true
}

// end signs a browser out: its session goes and its cookie is cleared.
func (s *sessions) end(rw http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookieName()); err == nil {
		key := sha256.Sum256([]byte(c.Value))
		s.mu.Lock()
		delete(s.m, key)
		s.mu.Unlock()
	}
	http.SetCookie(rw, &http.Cookie{Name: s.cookieName(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode}) // #nosec G124 -- as above
}

// formSameSite says a sign-in form came from this page: a browser's
// Sec-Fetch-Site and Origin, when sent, must be this page's. (The form can't
// carry X-DropTrace as the page's own requests do.) An Origin of "null" (a
// browser hiding it) passes only with Sec-Fetch-Site saying same-origin.
func formSameSite(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" {
		return false
	}
	if o := r.Header.Get("Origin"); o == "null" {
		return site == "same-origin"
	} else if o != "" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

// withLogin puts the sign-in page in front of everything but /healthz (not
// routed here) when there's a login. With two-step sign-in (m, #109) the
// password leads to /login/code, which asks for the code. /metrics alone
// also takes basic authentication, for Prometheus, with the password only.
// An address that gets the login or a code wrong WEB_LOGIN_ATTEMPTS times is
// locked out of signing in for WEB_LOGIN_LOCKOUT.
func withLogin(user string, creds *webCredentials, lock *lockout, sess *sessions, m *mfa, next http.Handler) http.Handler {
	if user == "" {
		return next
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			signInPage(rw, r, user, creds, lock, sess, m)
			return
		case "/login/code":
			codePage(rw, r, lock, sess, m)
			return
		case "/logout":
			if r.Method != http.MethodPost {
				http.Redirect(rw, r, "/login", http.StatusSeeOther)
				return
			}
			sess.end(rw, r)
			rw.Header().Set("Content-Type", "application/json")
			rw.Write([]byte("{}"))
			return
		case "/static/app.css": // the sign-in page's look
			next.ServeHTTP(rw, r)
			return
		case "/metrics":
			if _, _, ok := r.BasicAuth(); ok || !sess.check(r) {
				basicAuth(rw, r, user, creds, lock, next)
				return
			}
		}
		if !sess.check(r) {
			if r.URL.Path == "/" || r.URL.Path == "/index.html" {
				http.Redirect(rw, r, "/login", http.StatusSeeOther)
				return
			}
			http.Error(rw, "Signed out: sign in again.", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// basicAuth is HTTP basic authentication, for /metrics.
func basicAuth(rw http.ResponseWriter, r *http.Request, user string, creds *webCredentials, lock *lockout, next http.Handler) {
	ip := lock.client(r)
	if left := lock.locked(ip, time.Now()); left > 0 {
		tooMany(rw, left)
		return
	}
	u, p, ok := r.BasicAuth()
	if !ok || !creds.Check(u, p) {
		if ok { // a first request carries no login: only a wrong one counts
			wrongLogin(lock, ip, u, user)
		}
		rw.Header().Set("WWW-Authenticate", `Basic realm="DropTrace", charset="UTF-8"`)
		http.Error(rw, "Log in to see this page.", http.StatusUnauthorized)
		return
	}
	lock.succeeded(ip)
	lock.signIns().good(ip, u, time.Now())
	next.ServeHTTP(rw, r)
}

func tooMany(rw http.ResponseWriter, left time.Duration) {
	rw.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
	http.Error(rw, lockedText(left), http.StatusTooManyRequests)
}

func lockedText(left time.Duration) string {
	return "Too many wrong logins from this address. Try again in " + human.Dur(left.Truncate(time.Second)+time.Second) + "."
}

func wrongLogin(lock *lockout, ip, typed, user string) {
	why := "wrong password"
	if typed != user {
		why = "wrong user name"
	}
	lock.signIns().wrong(ip, why)
	lock.failed(ip, time.Now())
}

// signInPage shows the sign-in form (GET) and signs in (POST).
func signInPage(rw http.ResponseWriter, r *http.Request, user string, creds *webCredentials, lock *lockout, sess *sessions, m *mfa) {
	page := signInData{Remember: sess.keep > 0, Keep: keepText(sess.keep)}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if sess.check(r) {
			http.Redirect(rw, r, "/", http.StatusSeeOther)
			return
		}
		page.Note = signInNotes[r.URL.Query().Get("why")]
		showSignIn(rw, http.StatusOK, page)
		return
	case http.MethodPost:
	default:
		rw.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(rw, "Sign in with the form.", http.StatusMethodNotAllowed)
		return
	}
	if !formSameSite(r) {
		http.Error(rw, "Refused: this sign-in didn't come from DropTrace's own page.", http.StatusForbidden)
		return
	}
	ip := lock.client(r)
	if left := lock.locked(ip, time.Now()); left > 0 {
		rw.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
		page.Error = lockedText(left)
		showSignIn(rw, http.StatusTooManyRequests, page)
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "The sign-in form was too big or damaged.", http.StatusBadRequest)
		return
	}
	u, p := r.PostForm.Get("user"), r.PostForm.Get("password")
	page.User = u
	if !creds.Check(u, p) {
		wrongLogin(lock, ip, u, user)
		if left := lock.locked(ip, time.Now()); left > 0 {
			page.Error = lockedText(left)
			showSignIn(rw, http.StatusTooManyRequests, page)
			return
		}
		page.Error = "Wrong user name or password."
		showSignIn(rw, http.StatusUnauthorized, page)
		return
	}
	remember := r.PostForm.Get("remember") == "on"
	if m != nil {
		// The password was right, but the wrong logins aren't forgotten
		// until the code is: the password alone can't reset the lockout.
		sess.startStep(rw, u, remember)
		http.Redirect(rw, r, "/login/code", http.StatusSeeOther)
		return
	}
	lock.succeeded(ip)
	lock.signIns().signedIn(ip, u, "")
	sess.start(rw, u, remember)
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

// codePage is two-step sign-in's second step (#109): it shows the code form
// (GET) and checks the code (POST). Without a second step waiting (none, or
// it ran out of time) it goes back to the password.
func codePage(rw http.ResponseWriter, r *http.Request, lock *lockout, sess *sessions, m *mfa) {
	page := codeData{Recovery: r.URL.Query().Get("recovery") == "1"}
	st, key := sess.step(r)
	if m == nil || st == nil {
		where := "/login"
		if _, err := r.Cookie(sess.stepCookieName()); err == nil && m != nil {
			where = "/login?why=code" // it ran out of time
		}
		http.Redirect(rw, r, where, http.StatusSeeOther)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		showCode(rw, http.StatusOK, page)
		return
	case http.MethodPost:
	default:
		rw.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(rw, "Sign in with the form.", http.StatusMethodNotAllowed)
		return
	}
	if !formSameSite(r) {
		http.Error(rw, "Refused: this sign-in didn't come from DropTrace's own page.", http.StatusForbidden)
		return
	}
	ip := lock.client(r)
	if left := lock.locked(ip, time.Now()); left > 0 {
		sess.endStep(rw, key)
		rw.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
		showSignIn(rw, http.StatusTooManyRequests, signInData{Error: lockedText(left), Remember: sess.keep > 0, Keep: keepText(sess.keep)})
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "The sign-in form was too big or damaged.", http.StatusBadRequest)
		return
	}
	page.Recovery = r.PostForm.Get("recovery") == "1"
	how, why, ok := m.check(r.PostForm.Get("code"))
	if !ok {
		lock.signIns().wrong(ip, why)
		lock.failed(ip, time.Now())
		over := sess.stepWrong(key)
		if left := lock.locked(ip, time.Now()); left > 0 {
			sess.endStep(rw, key)
			rw.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
			showSignIn(rw, http.StatusTooManyRequests, signInData{Error: lockedText(left), Remember: sess.keep > 0, Keep: keepText(sess.keep)})
			return
		}
		if over {
			sess.endStep(rw, key)
			showSignIn(rw, http.StatusUnauthorized, signInData{Error: "Too many wrong codes: sign in again.", Remember: sess.keep > 0, Keep: keepText(sess.keep)})
			return
		}
		page.Error = codeErrors[why]
		if page.Error == "" {
			page.Error = "That recovery code couldn't be used (DropTrace's system log says why). Try another, or use the authenticator app."
		}
		showCode(rw, http.StatusUnauthorized, page)
		return
	}
	sess.endStep(rw, key)
	lock.succeeded(ip)
	lock.signIns().signedIn(ip, st.user, how)
	sess.start(rw, st.user, st.remember)
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

// codeErrors are what the code page says for each of mfa.check's reasons.
var codeErrors = map[string]string{
	"wrong code":                            "Wrong code. Check the time on this computer and your phone if it keeps happening.",
	"a code that was already used":          "That code was already used: wait for the next one.",
	"wrong recovery code":                   "Wrong recovery code.",
	"a recovery code that was already used": "That recovery code was already used: each works once.",
}

type codeData struct {
	Error    string
	Recovery bool
}

func showCode(rw http.ResponseWriter, code int, d codeData) {
	signInHeaders(rw)
	rw.WriteHeader(code)
	codeTmpl.Execute(rw, d)
}

// keepText is how long Remember me lasts, in words: "30 days".
func keepText(d time.Duration) string {
	if d%(24*time.Hour) == 0 {
		if n := int(d / (24 * time.Hour)); n != 1 {
			return strconv.Itoa(n) + " days"
		}
		return "1 day"
	}
	return human.Dur(d)
}

// signInNotes are what the page says when it sends someone back here.
var signInNotes = map[string]string{
	"out":     "Signed out.",
	"expired": "Signed out: nobody used the page for a while, or the service restarted. Sign in again.",
	"restart": "Saved. The service restarted with the new settings, which signs everyone out: sign in again.",
	"code":    "The sign-in took too long: type the password again, then the code.",
	"mfa":     "Two-step sign-in changed and the service restarted: sign in again.",
}

type signInData struct {
	User, Error, Note, Keep string
	Remember                bool
}

func showSignIn(rw http.ResponseWriter, code int, d signInData) {
	signInHeaders(rw)
	rw.WriteHeader(code)
	signInTmpl.Execute(rw, d)
}

func signInHeaders(rw http.ResponseWriter) {
	h := rw.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	// So the browser sends the form's real Origin (no-referrer makes it
	// "null"); the address still never goes to another site.
	h.Set("Referrer-Policy", "same-origin")
	// The form posts to this page itself; nothing else may.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
}

// signInTop is the start of both sign-in pages.
const signInTop = `{{define "top"}}<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sign in · DropTrace</title>
<link rel="icon" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%23257de0'/%3E%3Cpath d='M5 18h5l3-8 5 14 3-6h6' fill='none' stroke='white' stroke-width='2.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E">
<link rel="stylesheet" href="/static/app.css">
</head>
<body class="signin">
<main class="signin-box card">
  <div class="brand">
    <svg viewBox="0 0 32 32" aria-hidden="true"><rect width="32" height="32" rx="8" class="brand-bg"/><path d="M5 18h5l3-8 5 14 3-6h6" fill="none" stroke="#fff" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/></svg>
    <div class="brand-name">DropTrace</div>
  </div>
  <h1>Sign in</h1>{{end}}`

var signInTmpl = template.Must(template.Must(template.New("signin").Parse(signInTop)).Parse(`{{template "top"}}
  {{if .Error}}<p class="signin-error" role="alert">{{.Error}}</p>{{else if .Note}}<p class="muted" role="status">{{.Note}}</p>{{end}}
  <form method="post" action="/login">
    <label for="user">User name</label>
    <input id="user" name="user" type="text" autocomplete="username" autocapitalize="none" spellcheck="false" value="{{.User}}" required{{if not .User}} autofocus{{end}}>
    <label for="password">Password</label>
    <input id="password" name="password" type="password" autocomplete="current-password" required{{if .User}} autofocus{{end}}>
    {{if .Remember}}<label class="signin-check"><input name="remember" type="checkbox"> Remember me on this browser for {{.Keep}}</label>{{end}}
    <button class="btn primary" type="submit">Sign in</button>
  </form>
</main>
</body>
</html>
`))

// codeTmpl is the second step: the code from the app, or a recovery code.
var codeTmpl = template.Must(template.Must(template.New("code").Parse(signInTop)).Parse(`{{template "top"}}
  {{if .Error}}<p class="signin-error" role="alert">{{.Error}}</p>{{end}}
  <form method="post" action="/login/code">
    {{if .Recovery}}<label for="code">Recovery code</label>
    <input id="code" name="code" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" placeholder="xxxxx-xxxxx" maxlength="20" required autofocus>
    <input type="hidden" name="recovery" value="1">
    <p class="muted small">Each recovery code works once.</p>
    {{else}}<label for="code">Code from your authenticator app</label>
    <input id="code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9 ]*" maxlength="7" required autofocus>
    {{end}}<button class="btn primary" type="submit">Sign in</button>
  </form>
  <p class="small">{{if .Recovery}}<a href="/login/code">Use the authenticator app</a>{{else}}<a href="/login/code?recovery=1">Use a recovery code</a>{{end}} · <a href="/login">Start again</a></p>
</main>
</body>
</html>
`))
