package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The elevated helper's payload goes through a file, read once.
func TestPendingPayload(t *testing.T) {
	t.Setenv("ProgramData", t.TempDir())
	if err := os.MkdirAll(pendingDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	arg, cleanup, err := elevatedPayload([]byte(`{"WEB_PASSWORD":"x"}`), true)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if !strings.HasPrefix(arg, "@") || strings.Contains(arg, "WEB_PASSWORD") {
		t.Fatalf("payload went on the command line: %q", arg)
	}
	b, err := payloadArg(arg)
	if err != nil || string(b) != `{"WEB_PASSWORD":"x"}` {
		t.Fatalf("got %q, %v", b, err)
	}
	if _, err := payloadArg(arg); err == nil {
		t.Fatal("a payload file was read twice")
	}

	// Names outside the pattern, and old files, are refused.
	for _, bad := range []string{`@..\droptrace.conf`, "@x.json", "@" + strings.Repeat("0", 32) + ".txt"} {
		if _, err := payloadArg(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	old := filepath.Join(pendingDir(), strings.Repeat("a", 32)+".json")
	os.WriteFile(old, []byte("{}"), 0o600)
	past := time.Now().Add(-pendingMaxAge - time.Minute)
	os.Chtimes(old, past, past)
	if _, err := readPending(filepath.Base(old)); err == nil {
		t.Error("an old payload was accepted")
	}

	// Without the folder: no secrets on the command line, others still work.
	os.RemoveAll(pendingDir())
	if _, _, err := elevatedPayload([]byte(`{"WEB_PASSWORD":"x"}`), true); err == nil {
		t.Error("a secret went on the command line")
	}
	if arg, _, err := elevatedPayload([]byte(`{"KEEP_DAYS":"30"}`), false); err != nil || strings.HasPrefix(arg, "@") {
		t.Errorf("got %q, %v", arg, err)
	}
}
