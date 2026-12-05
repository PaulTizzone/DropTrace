package main

import (
	"bytes"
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

// The web page doesn't start without a login unless WEB_NO_LOGIN is yes.
func TestWebNeedsLogin(t *testing.T) {
	cases := []struct {
		port          int
		user          string
		noLogin, want bool
	}{
		{0, "", false, false},
		{443, "", false, true},
		{443, "", true, false},
		{443, "paul", false, false},
	}
	for _, c := range cases {
		cfg := &Config{WebPort: c.port, WebUser: c.user, WebNoLogin: c.noLogin}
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
