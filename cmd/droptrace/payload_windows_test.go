// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The elevated helper's payload goes through a file, read once.
func TestPendingPayload(t *testing.T) {
	t.Setenv("ProgramData", t.TempDir())
	if err := os.MkdirAll(system.PendingDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	arg, cleanup, err := system.ElevatedPayload([]byte(`{"WEB_PASSWORD":"x"}`), true)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if !strings.HasPrefix(arg, "@") || strings.Contains(arg, "WEB_PASSWORD") {
		t.Fatalf("payload went on the command line: %q", arg)
	}
	b, err := web.PayloadArg(arg)
	if err != nil || string(b) != `{"WEB_PASSWORD":"x"}` {
		t.Fatalf("got %q, %v", b, err)
	}
	if _, err := web.PayloadArg(arg); err == nil {
		t.Fatal("a payload file was read twice")
	}

	// Names outside the pattern, and old files, are refused.
	for _, bad := range []string{`@..\droptrace.conf`, "@x.json", "@" + strings.Repeat("0", 32) + ".txt"} {
		if _, err := web.PayloadArg(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	old := filepath.Join(system.PendingDir(), strings.Repeat("a", 32)+".json")
	os.WriteFile(old, []byte("{}"), 0o600)
	past := time.Now().Add(-system.PendingMaxAge - time.Minute)
	os.Chtimes(old, past, past)
	if _, err := system.ReadPending(filepath.Base(old)); err == nil {
		t.Error("an old payload was accepted")
	}

	// Without the folder: no secrets on the command line, others still work.
	os.RemoveAll(system.PendingDir())
	if _, _, err := system.ElevatedPayload([]byte(`{"WEB_PASSWORD":"x"}`), true); err == nil {
		t.Error("a secret went on the command line")
	}
	if arg, _, err := system.ElevatedPayload([]byte(`{"KEEP_DAYS":"30"}`), false); err != nil || strings.HasPrefix(arg, "@") {
		t.Errorf("got %q, %v", arg, err)
	}
}
