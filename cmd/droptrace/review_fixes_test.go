package main

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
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

func TestPurgeKeepsOtherFilesInACustomLogDir(t *testing.T) {
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	custom := filepath.Join(t.TempDir(), "droptrace-and-other-things")
	os.MkdirAll(custom, 0o755)
	for _, f := range []string{"droptrace-2026-12-01.log", "droptrace-2026-12-01.jsonl", "baseline.json", "my-notes.txt"} {
		os.WriteFile(filepath.Join(custom, f), []byte("x"), 0o644)
	}
	removeLogDir(custom)
	if _, err := os.Stat(filepath.Join(custom, "my-notes.txt")); err != nil {
		t.Fatal("purge deleted a file DropTrace didn't write")
	}
	for _, f := range []string{"droptrace-2026-12-01.log", "baseline.json"} {
		if _, err := os.Stat(filepath.Join(custom, f)); err == nil {
			t.Errorf("%s was kept", f)
		}
	}
	own := filepath.Join(logRoot(), "default")
	os.MkdirAll(own, 0o755)
	os.WriteFile(filepath.Join(own, "anything"), []byte("x"), 0o644)
	removeLogDir(own)
	if _, err := os.Stat(own); err == nil {
		t.Error("a profile's own log folder was kept")
	}
}

func TestNaNAndInfinityAreRefused(t *testing.T) {
	for k, v := range map[string]string{"PING_EVERY": "NaN", "PING_TIMEOUT": "Inf", "LATENCY_HIGH": "nan", "MAX_LOG_SIZE": "Inf", "DISK_MIN_FREE": "NaN%", "KEEP_DAYS": "NaN"} {
		if _, err := buildConfig(map[string]string{k: v}, false); err == nil {
			t.Errorf("%s=%q was accepted", k, v)
		}
	}
	if _, err := parseRule("EVENT_X", "medium | internet | latency over NaNms for 1m"); err == nil {
		t.Error("a rule with a NaN limit was accepted")
	}
}
