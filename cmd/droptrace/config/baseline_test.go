// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"runtime"
	"testing"
)

// In user mode (the Flatpak) the config and logs are the person's own.
func TestUserModePaths(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("user mode is for the Linux desktop app")
	}
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", "/home/paul/.config")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/paul")
	if p := DefaultConfigPath(); p != "/home/paul/.config/droptrace/profiles/default/droptrace.conf" {
		t.Errorf("config %s", p)
	}
	if p := ProfileLogDir(DefaultProfile); p != "/home/paul/.local/state/droptrace/default" {
		t.Errorf("logs %s", p)
	}
	if p := SystemLogDir(); p == DefaultLogDir() {
		t.Error("the system's log folder is still the system's")
	}
}
