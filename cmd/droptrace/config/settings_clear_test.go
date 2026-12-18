// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestClearRemoved: CLEAR_REMOVED_SETTINGS takes out only the removed
// settings' lines (#107); unknown names and real settings stay.
func TestClearRemoved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "droptrace.conf")
	if err := SaveConfigSet(path, nil, true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	text := string(b) + "DROP_AFTER=\"3\"\nTARGET=\"1.1.1.1\"\nNOT_A_SETTING=\"x\"\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(RemovedSettings(path), ","); got != "DROP_AFTER,TARGET" {
		t.Fatalf("RemovedSettings = %q", got)
	}
	if ch, _ := PendingSettings(path, map[string]string{ClearRemovedKey: "1"}); len(ch) != 1 || ch[ClearRemovedKey] != "1" {
		t.Fatalf("PendingSettings = %v", ch)
	}
	if err := SaveConfigSet(path, map[string]string{ClearRemovedKey: "1"}, false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if s := string(b); strings.Contains(s, "DROP_AFTER=") || strings.Contains(s, "TARGET=\"1.1.1.1\"") || !strings.Contains(s, "NOT_A_SETTING=") || strings.Contains(s, ClearRemovedKey) {
		t.Fatalf("after clearing:\n%s", s)
	}
	if len(RemovedSettings(path)) != 0 {
		t.Fatal("removed settings still listed")
	}
	if ch, _ := PendingSettings(path, map[string]string{ClearRemovedKey: "1"}); len(ch) != 0 {
		t.Fatalf("nothing left to clear, but PendingSettings = %v", ch)
	}
}
