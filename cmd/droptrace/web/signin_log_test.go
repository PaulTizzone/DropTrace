// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Every wrong login is logged with why (never the password or a wrong user
// name), and a right basic authentication (/metrics, sent with every scrape)
// once per address until it's been quiet an hour or got the login wrong
// since. Sign-ins on the sign-in page are each logged (session_test.go).
func TestWebSignInLog(t *testing.T) {
	var lines []string
	lock := &lockout{max: 5, window: time.Hour, clients: map[string]*loginTries{}}
	lock.log = &signInLog{
		ok:  func(ip, user, how string) { lines = append(lines, "ok "+ip+" "+user) },
		bad: func(ip, why string) { lines = append(lines, "bad "+ip+" "+why) },
	}
	ok := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("page")) })
	h := withLogin("paul", NewWebCredentials("paul", "", "s3cret"), lock, testSessions(), nil, ok)
	try := func(remote, user, pass string, auth bool) int {
		req := httptest.NewRequest("GET", "/metrics", nil) // basic authentication, for Prometheus
		req.RemoteAddr = remote + ":5555"
		if auth {
			req.SetBasicAuth(user, pass)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	try("192.168.1.5", "", "", false)            // the browser's first request: not a failure
	try("192.168.1.5", "paul", "s3cret", true)   // logged
	try("192.168.1.5", "paul", "s3cret", true)   // same address again: not logged
	try("192.168.1.5", "paul", "nope", true)     // wrong password
	try("192.168.1.5", "s3cret", "s3cret", true) // wrong user name (a password typed there)
	try("192.168.1.5", "paul", "s3cret", true)   // logged again after a failure
	try("192.168.1.6", "paul", "s3cret", true)   // another address
	want := []string{
		"ok 192.168.1.5 paul",
		"bad 192.168.1.5 wrong password",
		"bad 192.168.1.5 wrong user name",
		"ok 192.168.1.5 paul",
		"ok 192.168.1.6 paul",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("logged:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	for _, l := range lines {
		if strings.Contains(l, "s3cret") || strings.Contains(l, "nope") {
			t.Errorf("a password reached the log: %q", l)
		}
	}

	// An address quiet for an hour is logged again.
	s := lock.log
	lines = nil
	now := time.Now()
	s.good("10.0.0.1", "paul", now)
	s.good("10.0.0.1", "paul", now.Add(59*time.Minute))
	s.good("10.0.0.1", "paul", now.Add(59*time.Minute+signInQuiet))
	if len(lines) != 2 {
		t.Errorf("quiet-hour logging: %v", lines)
	}

	// With no sign-in log, nothing breaks.
	var none *lockout
	none.signIns().good("1.2.3.4", "paul", now)
	none.signIns().wrong("1.2.3.4", "wrong password")
}
