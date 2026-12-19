// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

func TestRedirectToHTTPS(t *testing.T) {
	for _, c := range []struct {
		port      int
		host, url string
		want      string
	}{
		{443, "nas.lan", "/details?range=7d", "https://nas.lan/details?range=7d"},
		{8443, "192.168.1.5:80", "/", "https://192.168.1.5:8443/"},
		{443, "evil.example", "//evil.example/x", "https://evil.example/"},
	} {
		req := httptest.NewRequest("GET", c.url, nil)
		req.Host = c.host
		rec := httptest.NewRecorder()
		toHTTPS(c.port).ServeHTTP(rec, req)
		if got := rec.Header().Get("Location"); got != c.want || rec.Code != http.StatusTemporaryRedirect {
			t.Errorf("%s%s: %d %q, want %q", c.host, c.url, rec.Code, got, c.want)
		}
	}
}

func TestLoginLockout(t *testing.T) {
	cfg, err := config.BuildConfig(map[string]string{"WEB_LOGIN_ATTEMPTS": "3", "WEB_LOGIN_LOCKOUT": "1h", "WEB_TRUSTED_PROXY": "10.0.0.2"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var locked []string
	lock := newLockout(cfg, func(ip string, n int) { locked = append(locked, ip) })
	ok := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("page")) })
	h := withLogin("paul", NewWebCredentials("paul", "", "s3cret"), lock, testSessions(), nil, ok)
	try := func(remote, xff, pass string) int {
		req := httptest.NewRequest("GET", "/metrics", nil)
		req.RemoteAddr = remote + ":5555"
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		req.SetBasicAuth("paul", pass)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < 3; i++ {
		if c := try("192.168.1.50", "", "wrong"); c != 401 {
			t.Fatalf("wrong login %d: %d", i, c)
		}
	}
	if c := try("192.168.1.50", "", "s3cret"); c != 429 {
		t.Errorf("a locked-out address got %d with the right password", c)
	}
	if c := try("192.168.1.51", "", "s3cret"); c != 200 {
		t.Errorf("another address got %d", c)
	}
	if len(locked) != 1 || locked[0] != "192.168.1.50" {
		t.Errorf("lockouts reported: %v", locked)
	}
	// Through the trusted proxy, the visitor is locked out, not the proxy.
	for i := 0; i < 3; i++ {
		try("10.0.0.2", "1.2.3.4, 203.0.113.7", "wrong")
	}
	if c := try("10.0.0.2", "203.0.113.8", "s3cret"); c != 200 {
		t.Errorf("another visitor through the proxy got %d", c)
	}
	if c := try("10.0.0.2", "203.0.113.7", "s3cret"); c != 429 {
		t.Errorf("the locked-out visitor through the proxy got %d", c)
	}
	// From an address that isn't a trusted proxy, X-Forwarded-For is ignored.
	if got := lock.client(&http.Request{RemoteAddr: "192.168.1.9:1", Header: http.Header{"X-Forwarded-For": {"9.9.9.9"}}}); got != "192.168.1.9" {
		t.Errorf("an untrusted X-Forwarded-For was used: %s", got)
	}
	// A right login clears the count.
	for i := 0; i < 2; i++ {
		try("192.168.1.60", "", "wrong")
	}
	try("192.168.1.60", "", "s3cret")
	for i := 0; i < 2; i++ {
		try("192.168.1.60", "", "wrong")
	}
	if c := try("192.168.1.60", "", "s3cret"); c != 200 {
		t.Errorf("wrong logins before a right one still counted: %d", c)
	}
	off, _ := config.BuildConfig(map[string]string{"WEB_LOGIN_ATTEMPTS": "0"}, false)
	if newLockout(off, nil).on() {
		t.Error("WEB_LOGIN_ATTEMPTS=0 still locks out")
	}
}

func TestWebPageServesHTTPS(t *testing.T) {
	dir := t.TempDir()
	config.CfgExplicit = true
	defer func() { config.CfgExplicit = false }()
	cfg, err := config.BuildConfig(map[string]string{"LOG_DIR": dir, "WEB_PORT": "1", "WEB_BIND": "127.0.0.1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	tc, note, err := system.WebTLSConfig(cfg)
	if err != nil || note != "" {
		t.Fatalf("tls config: %v %q", err, note)
	}
	// httptest's Close waits for the server's connections, and the request
	// is made here rather than by an http.Client (whose connections close in
	// goroutines of their own): nothing is left running for a later test that
	// changes time.Local.
	ts := httptest.NewUnstartedServer(webGuard(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("ok")) }), false))
	ts.TLS = tc
	ts.StartTLS()
	defer ts.Close()
	addr := ts.Listener.Addr().String()
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", addr)
	r, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, r.Body)
	r.Body.Close()
	st := conn.ConnectionState()
	if r.StatusCode != 200 || !st.HandshakeComplete || len(st.PeerCertificates) == 0 || !bytes.Equal(st.PeerCertificates[0].Raw, tc.Certificates[0].Certificate[0]) {
		t.Errorf("status %d, handshake %v, served the web page's own certificate %v", r.StatusCode, st.HandshakeComplete,
			len(st.PeerCertificates) > 0 && bytes.Equal(st.PeerCertificates[0].Raw, tc.Certificates[0].Certificate[0]))
	}
}

func TestWebSettingsChecks(t *testing.T) {
	for k, v := range map[string]string{"WEB_TLS": "maybe", "WEB_LOGIN_LOCKOUT": "forever", "WEB_TRUSTED_PROXY": "not-an-ip", "WEB_CERT": "/x.pem"} {
		if _, err := config.BuildConfig(map[string]string{k: v}, false); err == nil {
			t.Errorf("%s=%q was accepted", k, v)
		}
	}
	if _, err := config.BuildConfig(map[string]string{"WEB_PORT": "443", "WEB_REDIRECT_PORT": "443"}, false); err == nil {
		t.Error("the redirect on the page's own port was accepted")
	}
}
