package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSelfSignedCertificate(t *testing.T) {
	c, k, err := makeSelfSigned(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(c, k)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(c)
	cert, _ := x509.ParseCertificate(blk.Bytes)
	if cert.NotAfter.Before(time.Now().AddDate(certYears, 0, -1)) {
		t.Errorf("valid only until %v", cert.NotAfter)
	}
	if err := cert.VerifyHostname("localhost"); err != nil {
		t.Error(err)
	}
	if err := cert.VerifyHostname("127.0.0.1"); err != nil {
		t.Error(err)
	}
	_ = pair
}

func TestEnsureSelfSignedWritesOnceWithAPrivateKey(t *testing.T) {
	cfgExplicit = true
	defer func() { cfgExplicit = false }()
	dir := t.TempDir()
	cfg, _ := buildConfig(map[string]string{"LOG_DIR": dir, "WEB_PORT": "443"}, false)
	if made, err := ensureSelfSigned(cfg); err != nil || !made {
		t.Fatalf("made %v err %v", made, err)
	}
	fi, err := os.Stat(filepath.Join(dir, keyFileName))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 { // Windows: an ACL, not mode bits
		t.Errorf("key mode %v", fi.Mode().Perm())
	}
	before, _ := os.ReadFile(filepath.Join(dir, certFileName))
	if made, _ := ensureSelfSigned(cfg); made {
		t.Error("made a second certificate")
	}
	after, _ := os.ReadFile(filepath.Join(dir, certFileName))
	if string(before) != string(after) {
		t.Error("the certificate changed")
	}
	if s, err := certSummary(cfg); err != nil || !strings.Contains(s, "self-signed") {
		t.Errorf("summary %q err %v", s, err)
	}
	off, _ := buildConfig(map[string]string{"LOG_DIR": t.TempDir(), "WEB_TLS": "off"}, false)
	if made, _ := ensureSelfSigned(off); made {
		t.Error("made a certificate with WEB_TLS off")
	}
}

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
	cfg, err := buildConfig(map[string]string{"WEB_LOGIN_ATTEMPTS": "3", "WEB_LOGIN_LOCKOUT": "1h", "WEB_TRUSTED_PROXY": "10.0.0.2"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var locked []string
	lock := newLockout(cfg, func(ip string, n int) { locked = append(locked, ip) })
	ok := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("page")) })
	h := withLogin("paul", newWebCredentials("paul", "", "s3cret"), lock, ok)
	try := func(remote, xff, pass string) int {
		req := httptest.NewRequest("GET", "/", nil)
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
	off, _ := buildConfig(map[string]string{"WEB_LOGIN_ATTEMPTS": "0"}, false)
	if newLockout(off, nil).on() {
		t.Error("WEB_LOGIN_ATTEMPTS=0 still locks out")
	}
}

func TestWebPageServesHTTPS(t *testing.T) {
	dir := t.TempDir()
	cfgExplicit = true
	defer func() { cfgExplicit = false }()
	cfg, err := buildConfig(map[string]string{"LOG_DIR": dir, "WEB_PORT": "1", "WEB_BIND": "127.0.0.1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	tc, note, err := webTLSConfig(cfg)
	if err != nil || note != "" {
		t.Fatalf("tls config: %v %q", err, note)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", tc)
	if err != nil {
		t.Skip(err)
	}
	srv := &http.Server{Handler: webGuard(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("ok")) }))}
	go srv.Serve(ln)
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 5 * time.Second}
	r, err := client.Get("https://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 || r.TLS == nil {
		t.Errorf("status %d tls %v", r.StatusCode, r.TLS != nil)
	}
	_ = net.IPv4len
}

func TestWebSettingsChecks(t *testing.T) {
	for k, v := range map[string]string{"WEB_TLS": "maybe", "WEB_LOGIN_LOCKOUT": "forever", "WEB_TRUSTED_PROXY": "not-an-ip", "WEB_CERT": "/x.pem"} {
		if _, err := buildConfig(map[string]string{k: v}, false); err == nil {
			t.Errorf("%s=%q was accepted", k, v)
		}
	}
	if _, err := buildConfig(map[string]string{"WEB_PORT": "443", "WEB_REDIRECT_PORT": "443"}, false); err == nil {
		t.Error("the redirect on the page's own port was accepted")
	}
}
