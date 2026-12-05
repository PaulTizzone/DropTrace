package main

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestEngineForgetsIdleHops(t *testing.T) {
	cfg, _ := buildConfig(map[string]string{"EVENT_HOP_LOSS": "low | any hop | 1 lost"}, false)
	e := newEngine(cfg, EngineOut{Line: func(time.Time, string) {}, Shown: func(time.Time, Rule, subject, string, IncStep) {}})
	t0 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	old := subject{key: "h2:100.64.0.1", name: "hop 2", kind: "hop", ttl: 2}
	e.ping(t0, old, e.probeSample(old.key, true, 5), false, false)
	if len(e.st) == 0 || len(e.prevRTT) == 0 {
		t.Fatal("no state was kept for the hop")
	}
	now := subject{key: "h2:100.64.0.9", name: "hop 2", kind: "hop", ttl: 2}
	t1 := t0.Add(25 * time.Hour)
	e.ping(t1, now, e.probeSample(now.key, true, 5), false, false)
	e.tick(t1, false)
	for k, st := range e.st {
		if st.subj.key == old.key {
			t.Errorf("state %s kept for a hop not seen for 25 hours", k)
		}
	}
	if _, ok := e.prevRTT[old.key]; ok {
		t.Error("the old hop's last RTT was kept")
	}
	if _, ok := e.prevRTT[now.key]; !ok {
		t.Error("the current hop's last RTT was dropped")
	}
}

func TestCSVCellsCantBeFormulas(t *testing.T) {
	for in, want := range map[string]string{
		"=HYPERLINK(\"x\")": "'=HYPERLINK(\"x\")",
		"+cmd":              "'+cmd",
		"@SUM(A1)":          "'@SUM(A1)",
		"-1.5":              "-1.5",
		"Dropout":           "Dropout",
		"":                  "",
		"  =1+1":            "'  =1+1",
		"\n=1":              "'\n=1",
		"a b":               "a b",
	} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlainHTTPWebhookWarning(t *testing.T) {
	for u, want := range map[string]bool{
		"http://ntfy.sh/topic":            true,
		"http://203.0.113.9/x":            true,
		"https://ntfy.sh/topic":           false,
		"http://192.168.1.10:8080/topic":  false,
		"http://gotify.lan/message?token": false,
		"http://homeassistant:8123/api":   false,
	} {
		if got := plainHTTPOffLAN(u); got != want {
			t.Errorf("plainHTTPOffLAN(%q) = %v", u, got)
		}
	}
}
