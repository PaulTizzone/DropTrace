// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
	"time"
)

func TestUpdateWhen(t *testing.T) {
	syd, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Skip(err)
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, syd)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct{ when, now, last, next string }{
		{"daily 03:00", "2027-01-10 12:00", "2027-01-10 03:00", "2027-01-11 03:00"},
		{"daily 03:00", "2027-01-10 03:00", "2027-01-10 03:00", "2027-01-11 03:00"},
		{"daily 03:00", "2027-01-10 02:59", "2027-01-09 03:00", "2027-01-10 03:00"},
		{"weekly sun 03:00", "2027-01-13 12:00", "2027-01-10 03:00", "2027-01-17 03:00"},
		{"weekly sun 03:00", "2027-01-10 02:00", "2027-01-03 03:00", "2027-01-10 03:00"},
		// Daylight saving starts 2026-10-04 at 02:00 (no 02:30 that day)
		// and ends 2027-04-04 at 03:00 (02:30 comes twice).
		{"daily 02:30", "2026-10-04 12:00", "2026-10-04 03:30", "2026-10-05 02:30"},
		{"daily 03:00", "2027-04-04 12:00", "2027-04-04 03:00", "2027-04-05 03:00"},
	} {
		w, err := ParseUpdateWhen(tc.when)
		if err != nil {
			t.Fatal(err)
		}
		if got := w.Last(at(tc.now)); !got.Equal(at(tc.last)) {
			t.Errorf("%s at %s: last %s, want %s", tc.when, tc.now, got, tc.last)
		}
		if got := w.Next(at(tc.now)); !got.Equal(at(tc.next)) {
			t.Errorf("%s at %s: next %s, want %s", tc.when, tc.now, got, tc.next)
		}
		if w.String() != tc.when {
			t.Errorf("%q came back as %q", tc.when, w.String())
		}
	}
	for _, bad := range []string{"", "each", "every 2h", "daily", "daily 25:00", "weekly 03:00", "weekly xyz 03:00", "now 03:00"} {
		if _, err := ParseUpdateWhen(bad); err == nil {
			t.Errorf("UPDATE_WHEN=%q was accepted", bad)
		}
	}
	if w, err := ParseUpdateWhen("now"); err != nil || !w.Now || w.String() != "now" {
		t.Errorf("now: %v %v", w, err)
	}
}

func TestUpdateDelay(t *testing.T) {
	for s, want := range map[string]time.Duration{"0": 0, "0d": 0, "3d": 72 * time.Hour, " 30D ": 720 * time.Hour} {
		if got, err := ParseUpdateDelay(s); err != nil || got != want {
			t.Errorf("%q: %v %v", s, got, err)
		}
	}
	for _, bad := range []string{"", "3", "-1d", "31d", "3h", "d", "1.5d"} {
		if _, err := ParseUpdateDelay(bad); err == nil {
			t.Errorf("UPDATE_DELAY=%q was accepted", bad)
		}
	}
}

// Anything UPDATE_AUTO can't be read as leaves it off.
func TestAutoUpdateSettings(t *testing.T) {
	c, err := BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if a := c.AutoUpdate; a.On() || !a.SecurityNow || a.Delay != 72*time.Hour || a.When.String() != "daily 03:00" {
		t.Errorf("defaults: %+v", a)
	}
	for v, on := range map[string]bool{"all": true, "Security": true, "off": false, "on": false, "yes": false} {
		c, err := BuildConfig(map[string]string{"UPDATE_AUTO": v}, false)
		if (v == "on" || v == "yes") != (err != nil) {
			t.Errorf("UPDATE_AUTO=%s: %v", v, err)
		}
		if c != nil && c.AutoUpdate.On() != on {
			t.Errorf("UPDATE_AUTO=%s: on is %v", v, c.AutoUpdate.On())
		}
	}
}

// The web page can't turn automatic updates on, off or change them (#148).
func TestWebCantChangeAutoUpdate(t *testing.T) {
	cur := map[string]string{"UPDATE_AUTO": "off", "UPDATE_WHEN": "daily 03:00", "UPDATE_SECURITY_NOW": "on", "UPDATE_DELAY": "3d"}
	for k, v := range map[string]string{"UPDATE_AUTO": "all", "UPDATE_WHEN": "now", "UPDATE_SECURITY_NOW": "off", "UPDATE_DELAY": "0"} {
		if bad := WebSaveCheck(map[string]string{k: v}, cur); bad[k] == "" {
			t.Errorf("the web page may change %s", k)
		}
		if bad := WebSaveCheck(map[string]string{k: cur[k]}, cur); len(bad) > 0 {
			t.Errorf("%s unchanged was refused: %v", k, bad)
		}
	}
}

// A new profile has the install's automatic updates, whatever it's made from.
func TestProfileKeepsAutoUpdate(t *testing.T) {
	profileEnv(t)
	if err := SaveConfigSet(DefaultConfigPath(), map[string]string{"UPDATE_AUTO": "all", "UPDATE_WHEN": "weekly sun 03:00", "KEEP_DAYS": "42"}, true); err != nil {
		t.Fatal(err)
	}
	for name, from := range map[string]string{"blank": "", "copy": DefaultProfile} {
		p, err := CreateProfile(name, from)
		if err != nil {
			t.Fatal(err)
		}
		v, _, _ := FileValues(p)
		if v["UPDATE_AUTO"] != "all" || v["UPDATE_WHEN"] != "weekly sun 03:00" {
			t.Errorf("%s: UPDATE_AUTO=%q UPDATE_WHEN=%q", name, v["UPDATE_AUTO"], v["UPDATE_WHEN"])
		}
		if (v["KEEP_DAYS"] == "42") != (from != "") {
			t.Errorf("%s: KEEP_DAYS=%q", name, v["KEEP_DAYS"])
		}
	}
}

// What the installed-by file may say: a name only, and nothing else shown.
func TestInstalledByName(t *testing.T) {
	for s, ok := range map[string]bool{"install": true, "msi": true, "chocolatey": true, "apt-deb": true, "": false, "MSI": false,
		"a b": false, "../x": false, "<b>": false, "-x": false, strings.Repeat("a", 21): false} {
		if installedByName.MatchString(s) != ok {
			t.Errorf("%q: want %v", s, ok)
		}
	}
}
