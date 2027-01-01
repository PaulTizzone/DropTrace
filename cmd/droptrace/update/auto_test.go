// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

var autoHave = map[string]FormatRange{"config": {1, 1}, "state": {1, 1}, "log": {1, 1}, "layout": {1, 1}}

var autoSydney = func() *time.Location {
	l, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		panic(err)
	}
	return l
}()

func autoAt(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, autoSydney)
	if err != nil {
		panic(err)
	}
	return t
}

// autoRel is a release out at a time, with the security fixes named, each
// "v0.12.0" or "v0.12.0/windows".
func autoRel(version, out string, fixes ...string) AutoRelease {
	t := autoAt(out)
	f := &ReleaseFile{Format: 1, Version: version, Date: t.Format("2006-01-02"), Formats: autoHave}
	for _, x := range fixes {
		v, on, one := strings.Cut(x, "/")
		s := SecurityFix{Version: v, Text: "A fix."}
		if one {
			s.Platforms = []string{on}
		}
		f.Security = append(f.Security, s)
	}
	return AutoRelease{Version: version, Published: t.Unix(), File: f}
}

func autoSet(t *testing.T, mode, when, secNow, delay string) config.AutoUpdate {
	t.Helper()
	c, err := config.BuildConfig(map[string]string{"UPDATE_AUTO": mode, "UPDATE_WHEN": when, "UPDATE_SECURITY_NOW": secNow, "UPDATE_DELAY": delay}, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.AutoUpdate
}

// Every plan is from v0.12.0, with the schedule last dealt with at slot.
func TestPlanAuto(t *testing.T) {
	changed := autoRel("v0.13.0", "2027-01-01 10:00")
	changed.File.Formats = map[string]FormatRange{"config": {1, 1}, "state": {1, 1}, "log": {2, 2}, "layout": {1, 1}}
	upgrades := autoRel("v0.13.0", "2027-01-01 10:00")
	upgrades.File.Formats = map[string]FormatRange{"config": {1, 1}, "state": {1, 1}, "log": {2, 1}, "layout": {1, 1}}
	unsaid := autoRel("v0.13.0", "2027-01-01 10:00")
	unsaid.File.Formats = map[string]FormatRange{"config": {1, 1}, "state": {1, 1}, "log": {1, 1}}
	secChanged := autoRel("v0.13.0", "2027-01-01 10:00", "v0.13.0")
	secChanged.File.Formats = changed.File.Formats
	badFile := AutoRelease{Version: "v0.14.0", Published: autoAt("2027-01-01 10:00").Unix(), Bad: "no release.json"}

	for _, tc := range []struct {
		name                      string
		mode, when, secNow, delay string
		rels                      []AutoRelease
		failed                    []string
		slot, now                 string
		pick                      string // "" none
		security, isNow           bool
		due, held                 string
	}{
		{name: "off", mode: "off", when: "now", delay: "0", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00", "v0.13.0")}},
		{name: "nothing newer", mode: "all", when: "now", delay: "0"},
		{name: "due at the time", mode: "all", delay: "3d", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00")},
			now: "2027-01-05 03:20", slot: "2027-01-04 03:00", pick: "v0.13.0", isNow: true},
		{name: "not before the time", mode: "all", delay: "3d", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00")},
			now: "2027-01-05 02:20", slot: "2027-01-04 03:00", pick: "v0.13.0", due: "2027-01-05 03:00"},
		{name: "the time's been dealt with", mode: "all", delay: "3d", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00")},
			now: "2027-01-05 04:20", slot: "2027-01-05 03:00", pick: "v0.13.0", due: "2027-01-06 03:00"},
		{name: "off at the time: soon after", mode: "all", when: "weekly sun 03:00", delay: "3d", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00")},
			now: "2027-01-12 16:20", slot: "2027-01-03 03:00", pick: "v0.13.0", isNow: true},
		{name: "too new", mode: "all", delay: "3d", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-04 10:00")},
			now: "2027-01-05 03:20", slot: "2027-01-04 03:00", pick: "v0.13.0", due: "2027-01-08 03:00"},
		{name: "no delay", mode: "all", delay: "0", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-05 01:00")},
			now: "2027-01-05 03:20", slot: "2027-01-04 03:00", pick: "v0.13.0", isNow: true},
		{name: "the newest that's old enough", mode: "all", delay: "3d",
			rels: []AutoRelease{autoRel("v0.15.0", "2027-01-08 10:00"), autoRel("v0.14.0", "2027-01-05 10:00"), autoRel("v0.13.0", "2027-01-01 10:00")},
			now:  "2027-01-09 03:20", slot: "2027-01-08 03:00", pick: "v0.14.0", isNow: true},
		{name: "a failed release is skipped", mode: "all", delay: "3d", failed: []string{"v0.14.0"},
			rels: []AutoRelease{autoRel("v0.14.0", "2027-01-05 10:00"), autoRel("v0.13.0", "2027-01-01 10:00")},
			now:  "2027-01-09 03:20", slot: "2027-01-08 03:00", pick: "v0.13.0", isNow: true},
		{name: "security only leaves others", mode: "security", when: "now", delay: "0", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00")}},
		{name: "a fix already here", mode: "security", when: "now", delay: "0", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00", "v0.12.0")}},
		{name: "another platform's fix", mode: "security", when: "now", delay: "0", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00", "v0.13.0/windows")}},
		{name: "security is never delayed", mode: "security", delay: "30d", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-05 01:00", "v0.13.0/linux")},
			now: "2027-01-05 12:20", slot: "2027-01-05 03:00", pick: "v0.13.0", security: true, isNow: true},
		{name: "security at the time", mode: "security", secNow: "off", delay: "30d", rels: []AutoRelease{autoRel("v0.13.0", "2027-01-05 10:00", "v0.13.0")},
			now: "2027-01-05 12:20", slot: "2027-01-05 03:00", pick: "v0.13.0", security: true, due: "2027-01-06 03:00"},
		{name: "security only: the first with every fix", mode: "security", delay: "0",
			rels: []AutoRelease{autoRel("v0.15.0", "2027-01-04 10:00", "v0.13.0", "v0.14.0"), autoRel("v0.14.0", "2027-01-03 10:00", "v0.13.0", "v0.14.0"), autoRel("v0.13.0", "2027-01-01 10:00", "v0.13.0")},
			pick: "v0.14.0", security: true, isNow: true},
		{name: "all: security from the newest old enough", mode: "all", delay: "1d",
			rels: []AutoRelease{autoRel("v0.15.0", "2027-01-05 11:00", "v0.13.0"), autoRel("v0.14.0", "2027-01-03 10:00", "v0.13.0"), autoRel("v0.13.0", "2027-01-01 10:00", "v0.13.0")},
			pick: "v0.14.0", security: true, isNow: true},
		{name: "the fix's release failed: the next has it", mode: "security", delay: "3d", failed: []string{"v0.13.0"},
			rels: []AutoRelease{autoRel("v0.14.0", "2027-01-05 10:00", "v0.13.0"), autoRel("v0.13.0", "2027-01-01 10:00", "v0.13.0")},
			pick: "v0.14.0", security: true, isNow: true},
		{name: "held: a format with no upgrade", mode: "all", when: "now", delay: "0", rels: []AutoRelease{changed}, held: "v0.13.0"},
		{name: "held: a format it doesn't name", mode: "all", when: "now", delay: "0", rels: []AutoRelease{unsaid}, held: "v0.13.0"},
		{name: "a format it upgrades", mode: "all", when: "now", delay: "0", rels: []AutoRelease{upgrades}, pick: "v0.13.0", isNow: true},
		{name: "held ordinary isn't security's", mode: "security", when: "now", delay: "0", rels: []AutoRelease{changed}},
		{name: "held security", mode: "security", when: "now", delay: "0", rels: []AutoRelease{secChanged}, held: "v0.13.0"},
		{name: "held: release.json failed", mode: "all", when: "now", delay: "0", rels: []AutoRelease{badFile, autoRel("v0.13.0", "2027-01-01 10:00")},
			pick: "v0.13.0", isNow: true, held: "v0.14.0"},
		{name: "a stable version takes no pre-release", mode: "all", when: "now", delay: "0", rels: []AutoRelease{autoRel("v0.13.0-beta", "2027-01-01 10:00")}},
		{name: "never an older one", mode: "all", when: "now", delay: "0", rels: []AutoRelease{autoRel("v0.11.0", "2027-01-01 10:00", "v0.13.0")}},
	} {
		or := func(s, d string) string {
			if s == "" {
				return d
			}
			return s
		}
		set := autoSet(t, tc.mode, or(tc.when, "daily 03:00"), or(tc.secNow, "on"), tc.delay)
		now := autoAt(or(tc.now, "2027-01-05 12:20"))
		st := &AutoState{Releases: tc.rels, When: set.When.String(), Slot: autoAt(or(tc.slot, "2027-01-05 03:00")).Unix()}
		for _, v := range tc.failed {
			st.Fail(v, "installer")
		}
		st.Ready(set, "v0.12.0", now)
		p := PlanAuto(set, st, "v0.12.0", autoHave, []string{"linux"}, now)
		got, held, due := "", "", ""
		if p.Pick != nil {
			got = p.Pick.Version
		}
		if p.Held != nil {
			held = p.Held.Version
		}
		if !p.Due.IsZero() {
			due = p.Due.Format("2006-01-02 15:04")
		}
		if got != tc.pick || p.Security != tc.security || p.Now != tc.isNow || due != tc.due || held != tc.held {
			t.Errorf("%s: pick %q security %v now %v due %q held %q (%s), want %q %v %v %q %q", tc.name, got, p.Security, p.Now, due, held, p.HeldWhy,
				tc.pick, tc.security, tc.isNow, tc.due, tc.held)
		}
	}
}

// Turning it on, or changing the schedule, starts with the next time: the
// one that's just gone by isn't caught up with.
func TestAutoScheduleStarts(t *testing.T) {
	now := autoAt("2027-01-05 12:20")
	set := autoSet(t, "all", "daily 03:00", "on", "0")
	st := &AutoState{Releases: []AutoRelease{autoRel("v0.13.0", "2027-01-01 10:00")}}
	st.Ready(set, "v0.12.0", now)
	if p := PlanAuto(set, st, "v0.12.0", autoHave, []string{"linux"}, now); p.Now {
		t.Error("turned on in the day, it installed straight away")
	}
	now = autoAt("2027-01-06 03:10")
	st.Ready(set, "v0.12.0", now)
	if p := PlanAuto(set, st, "v0.12.0", autoHave, []string{"linux"}, now); !p.Now {
		t.Error("not due at the next time")
	}
	set = autoSet(t, "all", "daily 02:00", "on", "0")
	st.Ready(set, "v0.12.0", now)
	if p := PlanAuto(set, st, "v0.12.0", autoHave, []string{"linux"}, now); p.Now || p.Due.Format("2 15:04") != "7 02:00" {
		t.Errorf("the schedule changed: now %v, due %v", p.Now, p.Due)
	}
	// A clock that was ahead doesn't put updates off until it catches up.
	st.Slot = autoAt("2030-01-01 02:00").Unix()
	st.Ready(set, "v0.12.0", now)
	if st.Slot > now.Unix() {
		t.Error("the schedule is stuck in the future")
	}
	if !(&AutoState{Asked: autoAt("2030-01-01 02:00").Unix()}).AskDue(now) {
		t.Error("the check is stuck in the future")
	}
	// The running version has caught up with what it knew.
	st.Fail("v0.13.0", "installer")
	st.Ready(set, "v0.13.0", now)
	if len(st.Releases) != 0 || len(st.Failed) != 0 {
		t.Errorf("after the update: %+v", st)
	}
}

// Each night over a daylight saving change has one time, and only one.
func TestAutoOverDaylightSaving(t *testing.T) {
	for _, start := range []string{"2026-10-02 12:00", "2027-04-02 12:00"} {
		for _, when := range []string{"daily 02:30", "daily 03:00"} {
			set := autoSet(t, "all", when, "on", "0")
			st := &AutoState{}
			now := autoAt(start)
			st.Ready(set, "v0.12.0", now)
			times := 0
			for end := now.AddDate(0, 0, 4); now.Before(end); now = now.Add(time.Hour) {
				st.Releases = []AutoRelease{autoRel("v0.13.0", "2026-01-01 10:00")}
				st.Ready(set, "v0.12.0", now)
				if p := PlanAuto(set, st, "v0.12.0", autoHave, []string{"linux"}, now); p.Now {
					times++
					st.Slot = set.When.Last(now).Unix()
				}
			}
			if times != 4 {
				t.Errorf("%s from %s: due %d times in 4 days", when, start, times)
			}
		}
	}
}

func TestAutoStateFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "auto-update.json")
	if st := readAutoState(p); st.Asked != 0 || st.Format != config.StateFormat {
		t.Errorf("missing: %+v", st)
	}
	for _, bad := range []string{"{", `{"format":99,"asked":5}`, `{"asked":5}`} {
		os.WriteFile(p, []byte(bad), 0o644)
		if st := readAutoState(p); st.Asked != 0 {
			t.Errorf("%s was taken", bad)
		}
	}
}

func TestAutoAvailable(t *testing.T) {
	ok := autoWhere{version: "v0.13.0", os: "linux", by: config.ByInstaller, init: "systemd"}
	if why := ok.why(); why != "" {
		t.Error(why)
	}
	if why := (autoWhere{version: "v0.13.0", os: "windows", by: config.ByMSI}).why(); why != "" {
		t.Error(why)
	}
	for want, w := range map[string]autoWhere{
		"docker compose pull":         {docker: true, version: "v0.13.0", os: "linux", by: config.ByInstaller, init: "systemd"},
		"flatpak update":              {flatpak: true, user: true, version: "v0.13.0", os: "linux"},
		"runs as you":                 {user: true, version: "v0.13.0", os: "linux"},
		"development build":           {version: "dev", os: "linux", by: config.ByInstaller, init: "systemd"},
		"nothing says how":            {version: "v0.13.0", os: "linux", init: "systemd"},
		"cron job":                    {version: "v0.13.0", os: "linux", by: config.ByInstaller, init: "openrc"},
		"the MSI":                     {version: "v0.13.0", os: "windows", by: config.ByExe},
		"installed with chocolatey":   {version: "v0.13.0", os: "windows", by: "chocolatey"},
		"installed with msi, which":   {version: "v0.13.0", os: "linux", by: config.ByMSI, init: "systemd"},
		"Linux and Windows only":      {version: "v0.13.0", os: "darwin", by: config.ByInstaller},
		"installed with install, whi": {version: "v0.13.0", os: "windows", by: config.ByInstaller},
	} {
		if why := w.why(); !strings.Contains(why, want) {
			t.Errorf("%+v: %q doesn't say %q", w, why, want)
		}
	}
}

// A release's age is the later of GitHub's word and the signed date, so
// neither alone makes a release look old enough.
func TestReleased(t *testing.T) {
	r := autoRel("v0.13.0", "2027-01-05 10:00")
	r.Published = autoAt("2026-01-01 00:00").Unix()
	if got := r.released().UTC().Format("2006-01-02"); got != "2027-01-04" {
		t.Errorf("GitHub's date alone made it %s", got)
	}
}
