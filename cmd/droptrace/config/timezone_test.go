// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestZoneText(t *testing.T) {
	for _, c := range []struct {
		loc  *time.Location
		want string
	}{
		{time.UTC, "UTC"},
		{time.FixedZone("", 0), "UTC"},
		{time.FixedZone("AEST", 10*3600), "AEST, UTC+10:00"},
		{time.FixedZone("ACST", 9*3600+1800), "ACST, UTC+09:30"},
		{time.FixedZone("NST", -(3*3600 + 1800)), "NST, UTC-03:30"},
		{time.FixedZone("GMT", 0), "GMT, UTC+00:00"}, // a local zone at UTC+0 isn't UTC
	} {
		if got := ZoneText(c.loc); got != c.want {
			t.Errorf("ZoneText(%v) = %q, want %q", c.loc, got, c.want)
		}
	}
}

// #41: warn only when nothing chose a zone and the system's is UTC.
func TestDefaultsToUTC(t *testing.T) {
	saved := systemLocal
	defer func() { systemLocal = saved }()
	t.Setenv("TZ", "")
	sydney := time.FixedZone("AEST", 10*3600)
	for _, c := range []struct {
		sys      *time.Location
		timezone string
		tz       string
		want     bool
	}{
		{time.UTC, "", "", true},
		{time.UTC, "Australia/Sydney", "", false},
		{sydney, "", "", false},
		{time.FixedZone("GMT", 0), "", "", false},
		{time.UTC, "", "UTC", runtime.GOOS == "windows"}, // Go ignores TZ on Windows
	} {
		systemLocal = c.sys
		t.Setenv("TZ", c.tz)
		if got := DefaultsToUTC(&Config{Timezone: c.timezone}); got != c.want {
			t.Errorf("system %v, TIMEZONE %q, TZ %q: got %v, want %v", c.sys, c.timezone, c.tz, got, c.want)
		}
	}
	if w := UTCZoneWarning("sudo droptrace set TIMEZONE=Australia/Sydney"); !strings.Contains(w, "sudo droptrace set TIMEZONE=Australia/Sydney") || !strings.Contains(w, "UTC") {
		t.Errorf("warning doesn't say how: %q", w)
	}
}

// Clearing TIMEZONE goes back to the system's zone (the desktop app and the
// web page re-read the settings while running).
func TestApplyTimezoneClears(t *testing.T) {
	savedLocal, savedSys := time.Local, systemLocal
	defer func() { time.Local, systemLocal = savedLocal, savedSys }()
	systemLocal = time.FixedZone("SYS", 3600)
	ApplyTimezone(&Config{Timezone: "Asia/Tokyo"})
	if time.Local.String() != "Asia/Tokyo" {
		t.Fatalf("TIMEZONE not applied: %v", time.Local)
	}
	ApplyTimezone(&Config{})
	if time.Local != systemLocal {
		t.Errorf("cleared TIMEZONE left %v, want the system's", time.Local)
	}
}
