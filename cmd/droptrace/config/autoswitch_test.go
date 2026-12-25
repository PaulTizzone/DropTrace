// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutoProfileName(t *testing.T) {
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	day := time.Date(2026, 12, 26, 9, 0, 0, 0, time.Local)
	long := strings.Repeat("x", 40)
	for wifi, want := range map[string]string{
		"HomeNet":               "HomeNet",
		"Café WiFi!":            "Caf-WiFi",
		"Paul's iPhone":         "Paul-s-iPhone",
		"../../etc/passwd":      "etc-passwd",
		"_guest":                "_guest",
		"":                      "Network-2026-12-26",
		"日本":                    "Network-2026-12-26",
		"NUL":                   "Network-2026-12-26",
		"default":               "default-2",
		long:                    long[:32],
		"a\nWEB_PORT=\"1\"\x00": "a-WEB_PORT-1",
	} {
		got := AutoProfileName(wifi, day)
		if got != want || ValidProfileName(got) != nil {
			t.Errorf("%q gave %q, want %q", wifi, got, want)
		}
	}
	// Taken: by a profile, or by the logs of one that was deleted.
	if _, err := CreateProfile("cafe", ""); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(ProfileLogDir("Cafe-2"), 0o750)
	if got := AutoProfileName("Cafe", day); got != "Cafe-3" {
		t.Errorf("taken twice: %q", got)
	}
	if _, err := CreateProfile(long[:32], ""); err != nil {
		t.Fatal(err)
	}
	if got := AutoProfileName(long, day); got != long[:30]+"-2" {
		t.Errorf("a long name taken: %q", got)
	}
}

func TestAutomaticProfiles(t *testing.T) {
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	if AutoSwitch() {
		t.Fatal("it should be off unless turned on")
	}
	if err := SaveConfigSet(ProfileConfigPath(DefaultProfile), nil, true); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"One", "Two"} {
		if _, err := CreateAutomatic(n, DefaultProfile); err != nil {
			t.Fatal(err)
		}
	}
	if err := RenameProfile("One", "One"); err != nil {
		t.Fatal(err)
	}
	if got := AutomaticProfiles(); len(got) != 1 || got[0] != "Two" {
		t.Errorf("after keeping One's name: %v", got)
	}
	if err := RenameProfile("Two", "Work"); err != nil {
		t.Fatal(err)
	}
	if got := AutomaticProfiles(); len(got) != 0 {
		t.Errorf("after naming Two: %v", got)
	}
}
