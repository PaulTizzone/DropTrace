package main

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// set --stdin reads KEY=value lines, so secrets needn't be on a command line.
func TestSetArgsStdin(t *testing.T) {
	var warn bytes.Buffer
	in := "\ufeffWEB_PASSWORD=s3cret=with=equals\r\n# a comment\n\nWEBHOOK_URL=https://ntfy.sh/x\n"
	got, err := setArgs([]string{"KEEP_DAYS=30", "--stdin"}, strings.NewReader(in), &warn)
	if err != nil {
		t.Fatal(err)
	}
	if got["KEEP_DAYS"] != "30" || got["WEB_PASSWORD"] != "s3cret=with=equals" || got["WEBHOOK_URL"] != "https://ntfy.sh/x" {
		t.Fatalf("got %v", got)
	}
	if warn.Len() != 0 {
		t.Fatalf("secrets from stdin shouldn't warn: %q", warn.String())
	}
	if _, err := setArgs([]string{"WEB_PASSWORD=x"}, strings.NewReader(""), &warn); err != nil || !strings.Contains(warn.String(), "--stdin") {
		t.Fatalf("a secret on the command line should warn: %v %q", err, warn.String())
	}
	_, err = setArgs([]string{"--stdin"}, strings.NewReader("NOT_A_KEY=hunter2\n"), &warn)
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("an unknown key should fail without echoing its value: %v", err)
	}
	if _, err := setArgs(nil, strings.NewReader(""), &warn); err == nil {
		t.Fatal("no changes should be an error")
	}
}

// The web page doesn't start without a login (WEB_USER and a password) unless
// WEB_NO_LOGIN is yes. WEB_USER alone isn't a login (#9).
func TestWebNeedsLogin(t *testing.T) {
	cases := []struct {
		port          int
		user, hash    string
		noLogin, want bool
	}{
		{0, "", "", false, false},
		{443, "", "", false, true},
		{443, "", "", true, false},
		{443, "paul", "", false, true},
		{443, "paul", "", true, false},
		{443, "paul", "pbkdf2-sha256$x", false, false},
	}
	for _, c := range cases {
		cfg := &Config{WebPort: c.port, WebUser: c.user, WebPassHash: c.hash, WebNoLogin: c.noLogin}
		if got := webNeedsLogin(cfg); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
		if c.want {
			if stop, err := startWebServer(cfg, &runner{}); err == nil || stop != nil {
				t.Errorf("%+v: the page started without a login", c)
			}
		}
	}
	if _, err := buildConfig(map[string]string{"WEB_NO_LOGIN": "maybe"}, false); err == nil {
		t.Error("WEB_NO_LOGIN=maybe should be refused")
	}
}

// Cleanup, compression and purge never follow a link in the log folder.
func TestLogLinksIgnored(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	target := filepath.Join(other, "precious.txt")
	os.WriteFile(target, []byte("keep me"), 0o644)
	link := filepath.Join(dir, "droptrace-2026-01-01.log")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("can't make links here:", err)
	}
	os.WriteFile(filepath.Join(dir, "droptrace-2026-01-02.log"), []byte("x\n"), 0o640)
	for _, d := range listDays(dir) {
		for _, f := range d.Files {
			if f == link {
				t.Fatal("listDays listed a link")
			}
		}
	}
	if err := gzipFile(link); err == nil {
		t.Fatal("gzipFile compressed through a link")
	}
	if b, _ := os.ReadFile(target); string(b) != "keep me" {
		t.Fatal("the link's target changed")
	}
	// A planted .gz.tmp link isn't written through either.
	real := filepath.Join(dir, "droptrace-2026-01-02.log")
	os.Symlink(target, real+".gz.tmp")
	if err := gzipFile(real); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep me" {
		t.Fatal("compression wrote through a planted .gz.tmp link")
	}
}

// Every installer setting the MSI passes on is a known, non-secret setting, and
// every non-secret setting the MSI declares is passed on.
func TestMSIProperties(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "droptrace.wxs"))
	if err != nil {
		t.Skip(err)
	}
	wxs := string(b)
	for _, key := range []string{"WEB_PASSWORD", "WEB_PASSWORD_HASH", "WEBHOOK_URL"} {
		if strings.Contains(wxs, "["+key+"]") || strings.Contains(wxs, `Property Id="`+key+`"`) {
			t.Errorf("the MSI must not take the secret %s", key)
		}
	}
	for _, key := range []string{"WEB_NO_LOGIN", "LOGS_READABLE_BY", "DNS_SERVERS"} {
		if !strings.Contains(wxs, key+"=["+key+"]") || !strings.Contains(wxs, `Property Id="`+key+`"`) {
			t.Errorf("the MSI should take %s", key)
		}
	}
}

// The MSI's source must stay valid XML: WiX refuses a comment holding "--".
func TestMSISourceIsXML(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "droptrace.wxs"))
	if err != nil {
		t.Skip(err)
	}
	var v struct{}
	if err := xml.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
}
