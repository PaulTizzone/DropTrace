// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

// systemLocal is the system's own time zone, kept before ApplyTimezone
// replaces time.Local, so clearing TIMEZONE goes back to it.
var systemLocal = time.Local

// ApplyTimezone makes TIMEZONE the zone every time is written in; empty uses
// the system's.
func ApplyTimezone(cfg *Config) {
	if cfg.Timezone == "" {
		time.Local = systemLocal
		return
	}
	if loc, err := time.LoadLocation(cfg.Timezone); err == nil {
		time.Local = loc
	}
}

// ZoneText names a time zone as it is now: "AEDT, UTC+11:00", or "UTC".
func ZoneText(loc *time.Location) string {
	name, off := time.Now().In(loc).Zone()
	if off == 0 && (name == "UTC" || name == "") {
		return "UTC"
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	return fmt.Sprintf("%s, UTC%s%02d:%02d", name, sign, off/3600, off%3600/60)
}

// SystemZoneText is the system's time zone, as ZoneText names it.
func SystemZoneText() string { return ZoneText(systemLocal) }

// DefaultsToUTC says the times in the logs and reports are UTC only because
// nothing chose a zone: TIMEZONE is empty, TZ isn't set (Go reads it on
// Linux and macOS, not Windows) and the system's zone is UTC (#41).
func DefaultsToUTC(cfg *Config) bool {
	if strings.TrimSpace(cfg.Timezone) != "" {
		return false
	}
	if runtime.GOOS != "windows" && os.Getenv("TZ") != "" {
		return false
	}
	return SystemZoneText() == "UTC"
}

// UTCZoneWarning is the warning for DefaultsToUTC, ending with how to set
// the zone: setHow, such as "sudo droptrace set TIMEZONE=Australia/Sydney".
func UTCZoneWarning(setHow string) string {
	return "this computer's time zone is UTC and TIMEZONE is empty, so the logs and reports show UTC times. " +
		"Reports go to your ISP, so use the time zone where the service is: " + setHow + " (docs/configuration.md#time-zone)."
}
