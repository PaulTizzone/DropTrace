// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// testSessions are sessions on HTTPS with the default limits and a clock the
// test moves.
func testSessions() *sessions {
	return &sessions{idle: 15 * time.Minute, keep: 30 * 24 * time.Hour, secure: true, now: time.Now, m: map[[32]byte]*session{}}
}

type signInRig struct {
	t     *testing.T
	h     http.Handler
	sess  *sessions
	now   time.Time
	lines []string
}

func newSignInRig(t *testing.T) *signInRig {
	g := &signInRig{t: t, sess: testSessions(), now: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}
	g.sess.now = func() time.Time { return g.now }
	lock := &lockout{max: 3, window: time.Hour, clients: map[string]*loginTries{}}
	lock.log = &signInLog{
		ok:  func(ip, user, how string) { g.lines = append(g.lines, "ok "+ip+" "+user) },
		bad: func(ip, why string) { g.lines = append(g.lines, "bad "+ip+" "+why) },
	}
	page := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("page")) })
	g.h = webGuard(withLogin("paul", NewWebCredentials("paul", testPasswordHash(t, "s3cret"), ""), lock, g.sess, nil, page), false, "/logout")
	return g
}

func (g *signInRig) do(req *http.Request, cookie *http.Cookie) *httptest.ResponseRecorder {
	if req.RemoteAddr == "192.0.2.1:1234" {
		req.RemoteAddr = "192.168.1.5:5555"
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, req)
	return rec
}

func (g *signInRig) get(path string, cookie *http.Cookie, idle bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	if idle {
		req.Header.Set(idleHeader, "1")
	}
	return g.do(req, cookie)
}

func (g *signInRig) signIn(user, pass string, remember bool) (*httptest.ResponseRecorder, *http.Cookie) {
	f := url.Values{"user": {user}, "password": {pass}}
	if remember {
		f.Set("remember", "on")
	}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := g.do(req, nil)
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-droptrace" {
			return rec, c
		}
	}
	return rec, nil
}

// The sign-in page, its session cookie, and signing out (#111).
func TestWebSignIn(t *testing.T) {
	g := newSignInRig(t)
	if r := g.get("/", nil, false); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Errorf("the page without a session: %d %q", r.Code, r.Header().Get("Location"))
	}
	if r := g.get("/api/status", nil, false); r.Code != http.StatusUnauthorized || r.Header().Get("WWW-Authenticate") != "" {
		t.Errorf("the API without a session: %d (no basic auth prompt)", r.Code)
	}
	if r := g.get("/static/app.css", nil, false); r.Code != 200 {
		t.Errorf("the sign-in page's style sheet: %d", r.Code)
	}
	r := g.get("/login", nil, false)
	if body := r.Body.String(); r.Code != 200 || !strings.Contains(body, `action="/login"`) || !strings.Contains(body, "for 30 days") ||
		!strings.Contains(r.Header().Get("Content-Security-Policy"), "form-action 'self'") {
		t.Errorf("the sign-in page: %d\n%s", r.Code, body)
	}

	r, c := g.signIn("paul", "nope", false)
	if r.Code != http.StatusUnauthorized || c != nil || !strings.Contains(r.Body.String(), "Wrong user name or password") || !strings.Contains(r.Body.String(), `value="paul"`) {
		t.Errorf("a wrong password: %d, cookie %v", r.Code, c)
	}
	r, _ = g.signIn("<b>x</b>", "s3cret", false)
	if r.Code != http.StatusUnauthorized || strings.Contains(r.Body.String(), "<b>x") {
		t.Error("the typed user name must come back escaped")
	}
	r, c = g.signIn("paul", "s3cret", false)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/" || c == nil {
		t.Fatalf("the right login: %d, cookie %v", r.Code, c)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge != 0 || len(c.Value) < 40 {
		t.Errorf("the session cookie: %+v", c)
	}
	want := "bad 192.168.1.5 wrong password\nbad 192.168.1.5 wrong user name\nok 192.168.1.5 paul"
	if got := strings.Join(g.lines, "\n"); got != want {
		t.Errorf("logged:\n%s\nwant:\n%s", got, want)
	}
	if r := g.get("/api/status", c, false); r.Code != 200 {
		t.Errorf("with the session: %d", r.Code)
	}
	if r := g.get("/login", c, false); r.Code != http.StatusSeeOther {
		t.Errorf("the sign-in page when signed in: %d", r.Code)
	}
	for k := range g.sess.m {
		if string(k[:]) == c.Value {
			t.Error("the session map holds the cookie's own value")
		}
	}

	// Signing out: only from the page itself, and the cookie no longer works.
	out := httptest.NewRequest("POST", "/logout", strings.NewReader("{}"))
	if r := g.do(out, c); r.Code != http.StatusForbidden {
		t.Errorf("a sign-out without the page's headers: %d", r.Code)
	}
	if r := g.get("/api/status", c, false); r.Code != 200 {
		t.Error("a refused sign-out signed out")
	}
	out = httptest.NewRequest("POST", "/logout", strings.NewReader("{}"))
	out.Header.Set("X-DropTrace", "1")
	out.Header.Set("Content-Type", "application/json")
	r = g.do(out, c)
	if r.Code != 200 || len(r.Result().Cookies()) != 1 || r.Result().Cookies()[0].MaxAge >= 0 {
		t.Errorf("signing out: %d %v", r.Code, r.Result().Cookies())
	}
	if r := g.get("/api/status", c, false); r.Code != http.StatusUnauthorized {
		t.Errorf("after signing out: %d", r.Code)
	}

	// A sign-in from another site is refused before the password is checked.
	f := url.Values{"user": {"paul"}, "password": {"s3cret"}}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if r := g.do(req, nil); r.Code != http.StatusForbidden {
		t.Errorf("a cross-site sign-in: %d", r.Code)
	}
	req = httptest.NewRequest("POST", "/login", strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	if r := g.do(req, nil); r.Code != http.StatusForbidden {
		t.Errorf("a sign-in from another origin: %d", r.Code)
	}
	req = httptest.NewRequest("POST", "/login", strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	if r := g.do(req, nil); r.Code != http.StatusForbidden {
		t.Errorf("an Origin of null without Sec-Fetch-Site: %d", r.Code)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if r := g.do(req, nil); r.Code == http.StatusForbidden {
		t.Errorf("an Origin of null from the same origin: %d", r.Code)
	}
	if r := g.get("/login", nil, false); r.Header().Get("Referrer-Policy") != "same-origin" {
		t.Error("the sign-in page must send its Origin with the form")
	}
	if r := g.do(httptest.NewRequest("PUT", "/login", nil), nil); r.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT /login: %d", r.Code)
	}
}

// WEB_SESSION_IDLE signs a session out after nobody's used the page that
// long; the page's own refreshes (marked idle) don't count. Remember me lasts
// WEB_SESSION_REMEMBER, used or not.
func TestWebSessionTimeout(t *testing.T) {
	g := newSignInRig(t)
	_, c := g.signIn("paul", "s3cret", false)
	_, used := g.signIn("paul", "s3cret", false)
	start := g.now
	for m := 1; m < 15; m++ {
		g.now = start.Add(time.Duration(m) * time.Minute)
		if r := g.get("/api/status", c, true); r.Code != 200 {
			t.Fatalf("a refresh at %d minutes: %d", m, r.Code)
		}
	}
	g.now = start.Add(10 * time.Minute)
	g.get("/api/report", used, false) // someone used the page
	g.now = start.Add(15 * time.Minute)
	if r := g.get("/api/status", c, true); r.Code != http.StatusUnauthorized {
		t.Errorf("15 idle minutes of refreshes kept the session: %d", r.Code)
	}
	if r := g.get("/", c, false); r.Code != http.StatusSeeOther {
		t.Errorf("the page after timing out: %d", r.Code)
	}
	if r := g.get("/api/status", used, true); r.Code != 200 {
		t.Errorf("a session used 5 minutes ago timed out: %d", r.Code)
	}

	g.now = start
	r, kept := g.signIn("paul", "s3cret", true)
	if kept == nil || kept.MaxAge != 30*24*3600 {
		t.Fatalf("Remember me: %d %+v", r.Code, kept)
	}
	g.now = start.Add(29 * 24 * time.Hour)
	if r := g.get("/api/status", kept, true); r.Code != 200 {
		t.Errorf("Remember me after 29 idle days: %d", r.Code)
	}
	g.now = start.Add(30 * 24 * time.Hour)
	if r := g.get("/api/status", kept, false); r.Code != http.StatusUnauthorized {
		t.Errorf("Remember me after 30 days: %d", r.Code)
	}

	// Without Remember me (WEB_SESSION_REMEMBER=0) the box isn't offered and
	// a forged tick is ignored.
	g.sess.keep = 0
	if body := g.get("/login", nil, false).Body.String(); strings.Contains(body, "remember") {
		t.Error("Remember me shown with WEB_SESSION_REMEMBER=0")
	}
	if _, c := g.signIn("paul", "s3cret", true); c == nil || c.MaxAge != 0 {
		t.Errorf("a ticked box with Remember me off: %+v", c)
	}
	// WEB_SESSION_IDLE=0: no idle limit.
	g.sess.idle = 0
	_, c = g.signIn("paul", "s3cret", false)
	g.now = g.now.Add(1000 * time.Hour)
	if r := g.get("/api/status", c, true); r.Code != 200 {
		t.Errorf("WEB_SESSION_IDLE=0 timed out: %d", r.Code)
	}
}

// Too many wrong sign-ins lock the address out of the sign-in page.
func TestWebSignInLockout(t *testing.T) {
	g := newSignInRig(t)
	for i := 0; i < 2; i++ {
		if r, _ := g.signIn("paul", "wrong", false); r.Code != http.StatusUnauthorized {
			t.Fatalf("wrong sign-in %d: %d", i, r.Code)
		}
	}
	if r, _ := g.signIn("paul", "wrong", false); r.Code != http.StatusTooManyRequests || !strings.Contains(r.Body.String(), "Too many wrong logins") {
		t.Errorf("the sign-in that reached the limit: %d", r.Code)
	}
	if r, c := g.signIn("paul", "s3cret", false); r.Code != http.StatusTooManyRequests || c != nil {
		t.Errorf("a locked-out address signed in: %d", r.Code)
	}
}

// /metrics takes basic authentication (Prometheus) or a session; nothing
// else takes basic authentication.
func TestWebMetricsBasicAuth(t *testing.T) {
	g := newSignInRig(t)
	basic := func(path, user, pass string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.SetBasicAuth(user, pass)
		return g.do(req, nil).Code
	}
	if c := basic("/metrics", "paul", "s3cret"); c != 200 {
		t.Errorf("/metrics with basic auth: %d", c)
	}
	if c := basic("/metrics", "paul", "nope"); c != http.StatusUnauthorized {
		t.Errorf("/metrics with a wrong password: %d", c)
	}
	if r := g.get("/metrics", nil, false); r.Code != http.StatusUnauthorized || r.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("/metrics with nothing: %d", r.Code)
	}
	if c := basic("/api/status", "paul", "s3cret"); c != http.StatusUnauthorized {
		t.Errorf("basic auth on the API: %d", c)
	}
	_, c := g.signIn("paul", "s3cret", false)
	if r := g.get("/metrics", c, false); r.Code != 200 {
		t.Errorf("/metrics with a session: %d", r.Code)
	}
}

// Sessions are capped; the one used longest ago goes first.
func TestWebSessionCap(t *testing.T) {
	s := testSessions()
	s.idle = 0 // none time out while they're made
	at := time.Now()
	s.now = func() time.Time { return at }
	for i := 0; i < sessionCap+5; i++ {
		at = at.Add(time.Second)
		s.start(httptest.NewRecorder(), "paul", false)
	}
	if len(s.m) != sessionCap {
		t.Errorf("%d sessions kept", len(s.m))
	}
	// Over plain HTTP the cookie can't be Secure or __Host-.
	s.secure = false
	rec := httptest.NewRecorder()
	s.start(rec, "paul", false)
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != "droptrace" || c[0].Secure {
		t.Errorf("plain HTTP cookie: %+v", c)
	}
}

func TestWebSessionSettings(t *testing.T) {
	c, err := config.BuildConfig(map[string]string{}, false)
	if err != nil || c.SessionIdle != 15*time.Minute || c.SessionKeep != 30*24*time.Hour {
		t.Fatalf("defaults: %v %v %v", c.SessionIdle, c.SessionKeep, err)
	}
	c, err = config.BuildConfig(map[string]string{"WEB_SESSION_IDLE": "0", "WEB_SESSION_REMEMBER": "0"}, false)
	if err != nil || c.SessionIdle != 0 || c.SessionKeep != 0 {
		t.Errorf("0s: %v %v %v", c.SessionIdle, c.SessionKeep, err)
	}
	c, err = config.BuildConfig(map[string]string{"WEB_SESSION_IDLE": "1h", "WEB_SESSION_REMEMBER": "365d"}, false)
	if err != nil || c.SessionIdle != time.Hour || c.SessionKeep != 365*24*time.Hour {
		t.Errorf("1h and 365d: %v %v %v", c.SessionIdle, c.SessionKeep, err)
	}
	for k, v := range map[string]string{"WEB_SESSION_IDLE": "30s", "WEB_SESSION_REMEMBER": "366d"} {
		if _, err := config.BuildConfig(map[string]string{k: v}, false); err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s=%s accepted: %v", k, v, err)
		}
	}
	for _, v := range []string{"25h", "x"} {
		if _, err := config.BuildConfig(map[string]string{"WEB_SESSION_IDLE": v}, false); err == nil {
			t.Errorf("WEB_SESSION_IDLE=%s accepted", v)
		}
	}
}
