// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// Through pkexec, only the desktop app's admin commands run, and only on a
// profile's config in the system config folder.
func TestPkexecAllowed(t *testing.T) {
	good := config.ProfileConfigPath("default")
	for _, c := range []struct {
		cfg  string
		args []string
		ok   bool
	}{
		{good, []string{"apply-config", "e30"}, true},
		{good, []string{"service-control", "restart"}, true},
		{good, []string{"cleanup"}, true},
		{good, []string{"profile", "use", "Work"}, true},
		{good, []string{"profile", "list"}, false},
		{good, []string{"profile", "network", "add", "Work"}, true},
		{good, []string{"profile", "network", "forget", "Work"}, false},
		{good, []string{"profile", "network"}, false},
		{good, []string{"export", "txt", "--out", "/etc/cron.d/x"}, false},
		{good, []string{"set", "LOG_DIR=/etc"}, false},
		{good, []string{"update", "--yes"}, true},
		{good, []string{"update"}, false},
		{good, []string{"update", "--yes", "--reinstall"}, false},
		{good, []string{"update", "--check"}, false},
		{good, []string{"logs-access"}, true},
		{good, []string{"logs-access", "someone"}, false},
		{good, nil, false},
		{"/tmp/evil/droptrace.conf", []string{"apply-config", "e30"}, false},
		{filepath.Join(filepath.Dir(good), "events.conf"), []string{"apply-config", "e30"}, false},
	} {
		if err := pkexecAllowed(c.cfg, c.args); (err == nil) != c.ok {
			t.Errorf("%s %v: got %v, want ok=%v", c.cfg, c.args, err, c.ok)
		}
	}
}

// The tray build's options alone open the tray: the autostart entry runs
// `droptrace-gui --background`.
func TestWithDefaultCommand(t *testing.T) {
	was := about.DefaultCommand
	defer func() { about.DefaultCommand = was }()
	about.DefaultCommand = "tray"
	for in, want := range map[string]string{
		"":                "tray",
		"--background":    "tray --background",
		"--settings":      "tray --settings",
		"--open":          "tray --open",
		"tray --settings": "tray --settings",
		"status":          "status",
		"--version":       "--version",
		"--help":          "--help",
	} {
		if got := strings.Join(withDefaultCommand(strings.Fields(in)), " "); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	about.DefaultCommand = ""
	if got := withDefaultCommand([]string{"--background"}); len(got) != 1 || got[0] != "--background" {
		t.Errorf("the CLI build changed its arguments: %v", got)
	}
}
