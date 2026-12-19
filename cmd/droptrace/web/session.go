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
}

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
	return &sessions{idle: cfg.SessionIdle, keep: cfg.SessionKeep, secure: cfg.WebTLS, now: time.Now, m: map[[32]byte]*session{}}
}

func (s *sessions) cookieName() string {
	if s.secure {
		return "__Host-droptrace" // only over HTTPS, for this host, for every path
	}
	return "droptrace"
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
// routed here) when there's a login. /metrics alone also takes basic
// authentication, for Prometheus. An address that gets the login wrong
// WEB_LOGIN_ATTEMPTS times is locked out of signing in for WEB_LOGIN_LOCKOUT.
func withLogin(user string, creds *webCredentials, lock *lockout, sess *sessions, next http.Handler) http.Handler {
	if user == "" {
		return next
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			signInPage(rw, r, user, creds, lock, sess)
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
func signInPage(rw http.ResponseWriter, r *http.Request, user string, creds *webCredentials, lock *lockout, sess *sessions) {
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
	lock.succeeded(ip)
	lock.signIns().signedIn(ip, u)
	sess.start(rw, u, r.PostForm.Get("remember") == "on")
	http.Redirect(rw, r, "/", http.StatusSeeOther)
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
	"expired": "Signed out after a time with nobody using the page. Sign in again.",
}

type signInData struct {
	User, Error, Note, Keep string
	Remember                bool
}

func showSignIn(rw http.ResponseWriter, code int, d signInData) {
	h := rw.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	// So the browser sends the form's real Origin (no-referrer makes it
	// "null"); the address still never goes to another site.
	h.Set("Referrer-Policy", "same-origin")
	// The form posts to this page itself; nothing else may.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	rw.WriteHeader(code)
	signInTmpl.Execute(rw, d)
}

var signInTmpl = template.Must(template.New("signin").Parse(`<!doctype html>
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
  <h1>Sign in</h1>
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
