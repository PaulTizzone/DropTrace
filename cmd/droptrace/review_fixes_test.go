package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func TestPurgeKeepsOtherFilesInACustomLogDir(t *testing.T) {
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	custom := filepath.Join(t.TempDir(), "droptrace-and-other-things")
	os.MkdirAll(custom, 0o755)
	for _, f := range []string{"droptrace-2026-12-01.log", "droptrace-2026-12-01.jsonl", "baseline.json", "my-notes.txt"} {
		os.WriteFile(filepath.Join(custom, f), []byte("x"), 0o644)
	}
	logstore.RemoveLogDir(custom)
	if _, err := os.Stat(filepath.Join(custom, "my-notes.txt")); err != nil {
		t.Fatal("purge deleted a file DropTrace didn't write")
	}
	for _, f := range []string{"droptrace-2026-12-01.log", "baseline.json"} {
		if _, err := os.Stat(filepath.Join(custom, f)); err == nil {
			t.Errorf("%s was kept", f)
		}
	}
	own := filepath.Join(config.LogRoot(), "default")
	os.MkdirAll(own, 0o755)
	os.WriteFile(filepath.Join(own, "anything"), []byte("x"), 0o644)
	logstore.RemoveLogDir(own)
	if _, err := os.Stat(own); err == nil {
		t.Error("a profile's own log folder was kept")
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
