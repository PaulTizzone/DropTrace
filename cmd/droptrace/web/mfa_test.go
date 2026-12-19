// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// mfaRig is the sign-in rig with two-step sign-in on (#109).
type mfaRig struct {
	*signInRig
	m      *mfa
	codes  []string
	secret []byte
	dir    string
	lock   *lockout
}

func newMFARig(t *testing.T) *mfaRig {
	g := &mfaRig{signInRig: &signInRig{t: t, sess: testSessions(), now: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}, dir: t.TempDir()}
	g.sess.now = func() time.Time { return g.now }
	secret, _ := config.NewTOTPSecret()
	codes, stored, err := config.NewRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	g.codes = codes
	g.m = newMFA(&config.Config{WebTOTP: secret, WebRecovery: stored}, g.dir)
	g.m.now = func() time.Time { return g.now }
	g.secret = g.m.secret
	g.lock = &lockout{max: 3, window: time.Hour, clients: map[string]*loginTries{}}
	g.lock.log = &signInLog{
		ok:  func(ip, user, how string) { g.lines = append(g.lines, "ok "+user+" "+how) },
		bad: func(ip, why string) { g.lines = append(g.lines, "bad "+why) },
	}
	page := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("page")) })
	g.h = webGuard(withLogin("paul", NewWebCredentials("paul", testPasswordHash(t, "s3cret"), ""), g.lock, g.sess, g.m, page), false, "/logout")
	return g
}

// password signs in with the password and gives the second step's cookie.
func (g *mfaRig) password(remember bool) *http.Cookie {
	r, c := g.signIn("paul", "s3cret", remember)
	if c != nil {
		g.t.Fatal("a session before the code")
	}
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login/code" {
		g.t.Fatalf("the password: %d %q", r.Code, r.Header().Get("Location"))
	}
	for _, c := range r.Result().Cookies() {
		if c.Name == "__Host-droptrace-step" {
			return c
		}
	}
	g.t.Fatal("no second step cookie")
	return nil
}

// code posts a code with the step's cookie, and gives the session cookie
// it got (nil for none).
func (g *mfaRig) code(step *http.Cookie, code string) (*httptest.ResponseRecorder, *http.Cookie) {
	req := httptest.NewRequest("POST", "/login/code", strings.NewReader(url.Values{"code": {code}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := g.do(req, step)
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-droptrace" {
			return rec, c
		}
	}
	return rec, nil
}

func (g *mfaRig) now0() string { return config.TOTPCode(g.secret, config.TOTPStep(g.now)) }

func TestMFASignIn(t *testing.T) {
	g := newMFARig(t)
	step := g.password(true)
	if !step.HttpOnly || !step.Secure || step.SameSite != http.SameSiteStrictMode || step.MaxAge != 300 {
		t.Errorf("the second step's cookie: %+v", step)
	}
	r := g.get("/login/code", step, false)
	if body := r.Body.String(); r.Code != 200 || !strings.Contains(body, `autocomplete="one-time-code"`) || !strings.Contains(body, "Use a recovery code") {
		t.Errorf("the code page: %d\n%s", r.Code, body)
	}
	if r := g.get("/login/code?recovery=1", step, false); !strings.Contains(r.Body.String(), "Recovery code") {
		t.Error("the recovery code page")
	}
	if r := g.get("/", step, false); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Errorf("the page with only the password: %d", r.Code)
	}
	r, c := g.code(step, "000000")
	if r.Code != http.StatusUnauthorized || c != nil || !strings.Contains(r.Body.String(), "Wrong code") {
		t.Errorf("a wrong code: %d", r.Code)
	}
	r, c = g.code(step, g.now0())
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/" || c == nil || c.MaxAge != 30*24*3600 {
		t.Fatalf("the right code: %d, %+v", r.Code, c)
	}
	if r := g.get("/api/status", c, false); r.Code != 200 {
		t.Errorf("signed in: %d", r.Code)
	}
	// The same code again is refused, even with a new password step.
	step = g.password(false)
	if r, c := g.code(step, g.now0()); c != nil || !strings.Contains(r.Body.String(), "already used") {
		t.Errorf("a code used twice: %d", r.Code)
	}
	g.now = g.now.Add(30 * time.Second)
	if _, c := g.code(step, g.now0()); c == nil || c.MaxAge != 0 {
		t.Errorf("the next code, without Remember me: %+v", c)
	}
	want := "bad wrong code\nok paul with the authenticator app\nbad a code that was already used\nok paul with the authenticator app"
	if got := strings.Join(g.lines, "\n"); got != want {
		t.Errorf("logged:\n%s\nwant:\n%s", got, want)
	}
}

// The password alone never resets the lockout: wrong codes keep counting
// across new password steps.
func TestMFALockout(t *testing.T) {
	g := newMFARig(t)
	for i := 0; i < 2; i++ {
		g.code(g.password(false), "000000")
	}
	r, _ := g.code(g.password(false), "000000")
	if r.Code != http.StatusTooManyRequests {
		t.Errorf("the third wrong code: %d", r.Code)
	}
	if r, _ := g.signIn("paul", "s3cret", false); r.Code != http.StatusTooManyRequests {
		t.Errorf("the password while locked out: %d", r.Code)
	}
}

func TestMFAStepEnds(t *testing.T) {
	g := newMFARig(t)
	g.lock.max = 0 // no lockout: only the step's own limit
	step := g.password(false)
	for i := 0; i < secondStepTries-1; i++ {
		if r, _ := g.code(step, "000000"); r.Code != http.StatusUnauthorized || !strings.Contains(r.Body.String(), `action="/login/code"`) {
			t.Fatalf("wrong code %d: %d", i+1, r.Code)
		}
	}
	if r, _ := g.code(step, "000000"); !strings.Contains(r.Body.String(), "Too many wrong codes") || !strings.Contains(r.Body.String(), `action="/login"`) {
		t.Errorf("the last wrong code: %d\n%s", r.Code, r.Body.String())
	}
	if _, c := g.code(step, g.now0()); c != nil {
		t.Error("the right code after the step ended")
	}
	step = g.password(false)
	g.now = g.now.Add(secondStepTime)
	if r := g.get("/login/code", step, false); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login?why=code" {
		t.Errorf("a step that ran out of time: %d %q", r.Code, r.Header().Get("Location"))
	}
	if r := g.get("/login/code", nil, false); r.Header().Get("Location") != "/login" {
		t.Errorf("no step: %q", r.Header().Get("Location"))
	}
}

func TestMFARecoveryCodes(t *testing.T) {
	g := newMFARig(t)
	if _, c := g.code(g.password(false), strings.ToUpper(g.codes[3])); c == nil {
		t.Fatal("a recovery code")
	}
	if g.m.left() != config.RecoveryCodeCount-1 {
		t.Errorf("left: %d", g.m.left())
	}
	if r, c := g.code(g.password(false), g.codes[3]); c != nil || !strings.Contains(r.Body.String(), "already used") {
		t.Error("a recovery code used twice")
	}
	if !strings.Contains(strings.Join(g.lines, "\n"), "ok paul with a recovery code (9 left)") {
		t.Errorf("logged: %v", g.lines)
	}
	// After a restart it's still used, and so is the last code's step.
	code := g.now0()
	if _, c := g.code(g.password(false), code); c == nil {
		t.Fatal("a code")
	}
	m2 := newMFA(&config.Config{WebTOTP: config.GroupTOTPSecret("x")}, g.dir) // a bad secret: off
	if m2 != nil {
		t.Error("a bad secret made two-step sign-in")
	}
	m2 = &mfa{secret: g.m.secret, codes: g.m.codes, path: g.m.path, now: g.m.now, used: map[string]bool{}}
	m2.load()
	if _, _, ok := m2.check(g.codes[3]); ok {
		t.Error("a used recovery code worked after a restart")
	}
	if _, _, ok := m2.check(code); ok {
		t.Error("a used code worked after a restart")
	}
	if _, _, ok := m2.check(g.codes[4]); !ok {
		t.Error("an unused recovery code after a restart")
	}
	b, _ := os.ReadFile(filepath.Join(g.dir, mfaStateFile))
	for _, c := range g.codes {
		if strings.Contains(string(b), strings.ReplaceAll(c, "-", "")) {
			t.Error("the state file holds a code")
		}
	}
	if fi, err := os.Stat(filepath.Join(g.dir, mfaStateFile)); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 { // Windows has no mode bits: its folder's ACL decides
		t.Errorf("the state file's mode: %v %v", fi, err)
	}
	// A record in another format: recovery codes are refused, codes still work.
	os.WriteFile(filepath.Join(g.dir, mfaStateFile), []byte(`{"format":99}`), 0o600)
	m3 := &mfa{secret: g.m.secret, codes: g.m.codes, path: g.m.path, now: g.m.now, used: map[string]bool{}}
	m3.load()
	if _, why, ok := m3.check(g.codes[5]); ok || !strings.Contains(why, "format 99") {
		t.Errorf("a recovery code with the record in another format: %v %q", ok, why)
	}
	g.now = g.now.Add(time.Minute)
	if _, _, ok := m3.check(g.now0()); !ok {
		t.Error("a code with the record in another format")
	}
}

// /metrics stays password-only: Prometheus can't type a code.
func TestMFAMetricsPasswordOnly(t *testing.T) {
	g := newMFARig(t)
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.SetBasicAuth("paul", "s3cret")
	if r := g.do(req, nil); r.Code != 200 {
		t.Errorf("/metrics with the password: %d", r.Code)
	}
	if r := g.get("/api/status", nil, false); r.Code != http.StatusUnauthorized {
		t.Errorf("the API without a session: %d", r.Code)
	}
}

// The Settings page's setup steps (#109), up to the save (the helper's,
// tested in package main).
func TestMFASetupSteps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "droptrace.conf")
	os.WriteFile(path, []byte("WEB_PORT=8443\nWEB_USER=paul\n"), 0o600)
	sess := testSessions()
	lock := &lockout{max: 5, window: time.Hour, clients: map[string]*loginTries{}}
	s := &webSaver{a: NewApp(path), user: "paul", lock: lock, sess: sess, creds: NewWebCredentials("paul", testPasswordHash(t, "s3cret"), "")}
	session := func() *http.Cookie {
		rec := httptest.NewRecorder()
		sess.start(rec, "paul", false)
		return rec.Result().Cookies()[0]
	}
	mine, other := session(), session()
	call := func(what string, body map[string]any, c *http.Cookie, https bool) map[string]any {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/app/native/"+what, strings.NewReader(string(b)))
		r.RemoteAddr = "192.0.2.7:5000"
		if https {
			r.TLS = &tls.ConnectionState{}
		}
		if c != nil {
			r.AddCookie(c)
		}
		rw := httptest.NewRecorder()
		s.ServeHTTP(rw, r)
		out := map[string]any{}
		json.Unmarshal(rw.Body.Bytes(), &out)
		return out
	}
	errOf := func(out map[string]any) string { e, _ := out["error"].(string); return e }

	if e := errOf(call("mfa-start", map[string]any{"password": "s3cret"}, mine, false)); !strings.Contains(e, "HTTPS") {
		t.Errorf("over HTTP: %q", e)
	}
	if e := errOf(call("mfa-start", map[string]any{"password": "s3cret"}, nil, true)); !strings.Contains(e, "signed out") {
		t.Errorf("no session: %q", e)
	}
	if e := errOf(call("mfa-start", map[string]any{"password": "nope"}, mine, true)); e != "wrong password" {
		t.Errorf("a wrong password: %q", e)
	}
	if e := errOf(call("mfa-codes", map[string]any{"password": "s3cret", "code": "123456"}, mine, true)); !strings.Contains(e, "off") {
		t.Errorf("new codes while off: %q", e)
	}
	out := call("mfa-start", map[string]any{"password": "s3cret"}, mine, true)
	secret, _ := out["secret"].(string)
	rows, _ := out["qr"].([]any)
	if out["ok"] != true || len(secret) != 39 || len(rows) < 21 || !strings.HasPrefix(out["uri"].(string), "otpauth://totp/DropTrace:paul") {
		t.Fatalf("start: %v", out)
	}
	key, _ := config.ParseTOTPSecret(secret)
	code := config.TOTPCode(key, config.TOTPStep(time.Now()))
	if e := errOf(call("mfa-verify", map[string]any{"code": code}, other, true)); !strings.Contains(e, "start again") {
		t.Errorf("another session's setup: %q", e)
	}
	if e := errOf(call("mfa-save", map[string]any{}, mine, true)); !strings.Contains(e, "start again") {
		t.Errorf("saving before the code: %q", e)
	}
	if e := errOf(call("mfa-verify", map[string]any{"code": "000000"}, mine, true)); !strings.Contains(e, "isn't the code") {
		t.Errorf("a wrong code: %q", e)
	}
	out = call("mfa-verify", map[string]any{"code": code}, mine, true)
	if codes, _ := out["codes"].([]any); out["ok"] != true || len(codes) != config.RecoveryCodeCount {
		t.Fatalf("verify: %v", out)
	}
	if lock.clients["192.0.2.7"].n != 2 {
		t.Errorf("wrong tries counted: %d, want 2 (a password, a code)", lock.clients["192.0.2.7"].n)
	}

	// With it on: no second setup, and new codes or off need a right code.
	s.mfa = &mfa{secret: key, path: filepath.Join(dir, mfaStateFile), now: time.Now, used: map[string]bool{}}
	if e := errOf(call("mfa-start", map[string]any{"password": "s3cret"}, mine, true)); !strings.Contains(e, "already on") {
		t.Errorf("setting up twice: %q", e)
	}
	for _, what := range []string{"mfa-codes", "mfa-off"} {
		if e := errOf(call(what, map[string]any{"password": "s3cret", "code": "000000"}, mine, true)); e != "wrong code" {
			t.Errorf("%s with a wrong code: %q", what, e)
		}
	}
	lock.clients = map[string]*loginTries{}
	out = call("mfa-codes", map[string]any{"password": "s3cret", "code": code}, mine, true)
	if codes, _ := out["codes"].([]any); out["ok"] != true || len(codes) != config.RecoveryCodeCount {
		t.Fatalf("new codes: %v", out)
	}
}
