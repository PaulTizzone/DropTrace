// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
)

// With LOGS_READABLE_BY=admins a user can't read the logs: the tray says so
// rather than "waiting for the service".
func TestTrayNoAccess(t *testing.T) {
	state, tip := trayView(&engine.StatusSnapshot{Stale: true, NoAccess: true}, "running")
	if state != IconStopped || !strings.Contains(tip, "only administrators") {
		t.Fatalf("got %v %q", state, tip)
	}
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("needs a Unix user other than root (Windows folders aren't locked by mode bits)")
	}
	dir := t.TempDir()
	if engine.LogsLocked(dir) {
		t.Fatal("an empty, readable folder counted as locked")
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if !engine.LogsLocked(dir) {
		t.Fatal("an unreadable folder didn't count as locked")
	}
}
