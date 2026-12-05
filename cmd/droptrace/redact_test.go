package main

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestRedactURLHidesSecrets(t *testing.T) {
	for in, want := range map[string]string{
		"https://discord.com/api/webhooks/123/abc":        "https://discord.com/…",
		"https://user:pass@ntfy.example.org/topic":        "https://ntfy.example.org/…",
		"https://gotify.example.org/message?token=SECRET": "https://gotify.example.org/…",
		"https://ntfy.sh": "https://ntfy.sh/…",
		"not a url":       "(set)",
	} {
		if got := redactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", in, got, want)
		}
	}
	u := "https://user:pass@ntfy.example.org/secret-topic"
	err := &url.Error{Op: "Post", URL: "https://user:***@ntfy.example.org/secret-topic", Err: errors.New("connection refused")}
	if got := webhookErrText(err, u); strings.Contains(got, "secret-topic") || strings.Contains(got, "pass") {
		t.Errorf("webhookErrText leaks the URL: %q", got)
	}
}

func TestSaveRejectsBadKeyNames(t *testing.T) {
	for _, k := range []string{"FOO\nLOG_DIR", "A=B", "A B", "", "_X", "1X"} {
		if validKeyName(k) {
			t.Errorf("validKeyName(%q) = true", k)
		}
	}
	for _, k := range []string{"TARGETS", "EVENT_MY_RULE_2", "dt_x"} {
		if !validKeyName(k) {
			t.Errorf("validKeyName(%q) = false", k)
		}
	}
	if err := saveConfigSet(t.TempDir()+"/droptrace.conf", map[string]string{"X\nLOG_DIR": "/tmp"}, false); err == nil {
		t.Error("a key with a newline was saved")
	}
}
