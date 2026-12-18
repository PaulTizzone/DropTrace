// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The desktop app says why it can't read the logs (#77), not always that only
// administrators may.
func TestLogsLockedWhy(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	cfg.Path = filepath.Join(t.TempDir(), "droptrace.conf")
	os.WriteFile(cfg.Path, nil, 0o644)
	cfg.LogsAdminOnly = true
	if w := LogsLockedWhy(cfg); w != "admins" {
		t.Errorf("LOGS_READABLE_BY=admins: %q", w)
	}
	cfg.LogsAdminOnly = false
	w := LogsLockedWhy(cfg)
	if runtime.GOOS != "linux" {
		if w != "admins" {
			t.Errorf("not Linux: %q", w)
		}
		return
	}
	listed, effective := platform.LogGroupMember()
	want := map[[2]bool]string{{false, false}: "not-in-group", {true, false}: "log-in-again", {true, true}: "unreadable"}[[2]bool{listed, effective}]
	if w != want {
		t.Errorf("in droptrace-logs %v, in effect %v: %q, want %q", listed, effective, w, want)
	}
	if os.Getuid() != 0 {
		os.Chmod(cfg.Path, 0)
		if w := LogsLockedWhy(cfg); w != "admins" {
			t.Errorf("a config this account can't read (admins): %q", w)
		}
	}
}
