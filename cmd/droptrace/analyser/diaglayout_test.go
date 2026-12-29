// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// oldDiagnostics is a log folder with testdata's format 1 file, as v0.9.0-beta
// wrote it, with every choice it had.
func oldDiagnostics(t *testing.T) (string, *DiagFile) {
	t.Helper()
	b, err := os.ReadFile("testdata/diagnostics-format1.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	os.WriteFile(DiagnosticsPath(dir), b, 0o640)
	f, err := ReadDiagnostics(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, f
}

func entry(f *DiagFile, id int) DiagEntry {
	for _, e := range f.Entries {
		if e.ID == id {
			return e
		}
	}
	return DiagEntry{}
}

// #131: an old file is read, and its entries are shown in their own words
// until they're upgraded.
func TestReadOldDiagnostics(t *testing.T) {
	_, f := oldDiagnostics(t)
	if len(f.Entries) != 5 || f.Next != 6 {
		t.Fatalf("%d entries, next %d", len(f.Entries), f.Next)
	}
	for _, e := range f.Entries {
		if !e.Old() || e.Layout != 1 {
			t.Errorf("entry %d: layout %d", e.ID, e.Layout)
		}
	}
	want := "Restarted the modem and router; Tried another cable; Plugged a computer straight into the router; Checked the lights on the NTD, NTU or modem; " +
		"Turned off the other devices on the network; Swapped the power board: no change; " +
		"Rain; Storm; Wind; Heat; A power cut; Work nearby; A technician's visit; Roadworks; Every device; " +
		"Reported it to the ISP (reference INC-123); The ISP ran a line test: Passed; The optical light was red; First line second line"
	if got := entry(f, 1).Summary(); got != want {
		t.Errorf("shown as\n%s\nwant\n%s", got, want)
	}
}

// Every row of the table agreed in #131.
func TestUpgradeDiag(t *testing.T) {
	_, f := oldDiagnostics(t)
	old := entry(f, 1)
	e := UpgradeDiag(old)
	want := []DiagTried{
		{Device: "ntd", Event: "restarted"}, {Device: "router", Event: "restarted"},
		{Device: "cable", Event: "replaced"},
		{Device: "computer", Event: "direct"},
		{Device: "ntd", Event: "indicators"},
		{Device: "others", Event: "turned_off"},
		{Device: "other", Event: "other", EventOther: "Swapped the power board: no change"},
		{Device: "all", Event: "lost"},
	}
	if !reflect.DeepEqual(e.Tried, want) {
		t.Errorf("steps:\n%+v\nwant\n%+v", e.Tried, want)
	}
	if e.Indicators != old.Lights || e.Layout != DiagLayout || e.Old() || e.hasLayout1() {
		t.Errorf("%+v", e)
	}
	// What the layouts share stays as it is.
	back := e
	if e.LineTestNotes != "Passed (run by the ISP)" {
		t.Errorf("the line test: %q", e.LineTestNotes)
	}
	back.Layout, back.Tried, back.Indicators, back.LineTestNotes = 1, nil, "", old.LineTestNotes
	back.Steps, back.StepsOther, back.Affected, back.Lights = old.Steps, old.StepsOther, old.Affected, old.Lights
	if !reflect.DeepEqual(back, old) {
		t.Errorf("something else changed:\n%+v\n%+v", back, old)
	}
	if want := "Rain"; !strings.Contains(e.Summary(), "NTD, NTU or modem: Restarted; Router or gateway: Restarted; ") || !strings.Contains(e.Summary(), "; Swapped the power board: no change; Every device: Lost connection; "+want) {
		t.Errorf("shown as %s", e.Summary())
	}
	for id, dev := range map[int]string{2: "wifi", 3: "cabled", 4: "one"} {
		if u := UpgradeDiag(entry(f, id)); len(u.Tried) != 1 || u.Tried[0] != (DiagTried{Device: dev, Event: "lost"}) {
			t.Errorf("entry %d: %+v", id, u.Tried)
		}
	}
	// Each can be saved as it comes, and a current one is left alone.
	for _, o := range f.Entries {
		u := UpgradeDiag(o)
		if _, err := CleanDiagEntry(u, time.Unix(o.Added, 0)); err != nil {
			t.Errorf("entry %d can't be saved: %v", o.ID, err)
		}
		if again := UpgradeDiag(u); !reflect.DeepEqual(again, u) {
			t.Errorf("entry %d changed again", o.ID)
		}
	}
	// Every step a layout has is upgraded, and every layout has its step.
	for _, s := range DiagSteps {
		if u := UpgradeDiag(DiagEntry{Layout: 1, Steps: []string{s.ID}}); len(u.Tried) == 0 {
			t.Errorf("%s is lost", s.ID)
		}
	}
	for l := 1; l < DiagLayout; l++ {
		if diagUpgrades[l] == nil {
			t.Errorf("nothing upgrades layout %d", l)
		}
	}
}

// A technician's visit (#131): the reports say who did the work, with a
// heading or without.
func TestTechnician(t *testing.T) {
	now := time.Unix(1798500000, 0)
	e, err := CleanDiagEntry(DiagEntry{By: DiagTechnician, LineTestNotes: "No latency or dropouts", Notes: "Being monitored for 7 days", Tried: []DiagTried{
		{Device: "connector", Event: "replaced"},
		{Device: "cable", Event: "replaced", Note: "fly cable"},
		{Device: "splitter", Event: "replaced", Note: "isolator at the MDU tap"},
		{Device: "ntd", Event: "tested_ok"},
	}}, now)
	if err != nil {
		t.Fatal(err)
	}
	work := "Connector: Replaced or swapped; Cable: Replaced or swapped (fly cable); Splitter, isolator, filter or surge board: Replaced or swapped (isolator at the MDU tap); NTD, NTU or modem: Tested: passed"
	want := [][2]string{{"Work done by a technician", work}, {"Support and tests", "Line test: No latency or dropouts"}, {"Notes", "Being monitored for 7 days"}}
	if got := e.DiagParts(); !reflect.DeepEqual(got, want) {
		t.Errorf("parts\n%v\nwant\n%v", got, want)
	}
	if got := e.Summary(); got != "Work done by a technician: "+work+"; Line test: No latency or dropouts; Being monitored for 7 days" {
		t.Errorf("in one line: %s", got)
	}
	// With no work listed, it still says whose visit it was.
	if e, err := CleanDiagEntry(DiagEntry{By: DiagTechnician, Notes: "x"}, now); err != nil || e.Summary() != "Done by: A technician; x" {
		t.Errorf("%q %v", e.Summary(), err)
	}
	// The person themselves is saved as nothing; who did it alone isn't an entry.
	if e, err := CleanDiagEntry(DiagEntry{By: "me", LineTest: true}, now); err != nil || e.By != "" || e.Summary() != "A line test was run" {
		t.Errorf("%+v %v", e, err)
	}
	for _, bad := range []DiagEntry{{By: DiagTechnician}, {By: "nbn", Notes: "x"}} {
		if _, err := CleanDiagEntry(bad, now); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}
}

// Stopping partway leaves a file with both layouts, which reads back the same.
func TestUpgradePartway(t *testing.T) {
	dir, f := oldDiagnostics(t)
	now := time.Unix(entry(f, 1).Added+3600, 0)
	u := UpgradeDiag(entry(f, 1))
	u.Tried = u.Tried[1:] // changed by hand first
	if _, err := ApplyDiagChange(f, DiagChange{Op: "edit", ID: 1, Entry: &u}, now); err == nil {
		t.Error("an old entry can't be edited, only upgraded")
	}
	if id, err := ApplyDiagChange(f, DiagChange{Op: "upgrade", ID: 1, Entry: &u}, now); err != nil || id != 1 {
		t.Fatal(id, err)
	}
	if _, err := ApplyDiagChange(f, DiagChange{Op: "upgrade", ID: 1, Entry: &u}, now); err == nil {
		t.Error("an entry is upgraded once")
	}
	// A new entry, and a photo on one that's still old.
	ApplyDiagChange(f, DiagChange{Op: "add", Entry: &DiagEntry{Notes: "new"}}, now)
	if _, err := ApplyDiagChange(f, DiagChange{Op: "photo", ID: 2, PhotoHash: strings.Repeat("a", 64)}, now); err != nil {
		t.Error(err)
	}
	if err := SaveDiagnostics(dir, f); err != nil {
		t.Fatal(err)
	}
	g, err := ReadDiagnostics(dir)
	if err != nil || g.Format != DiagFormat || len(g.Entries) != 6 {
		t.Fatalf("%+v %v", g, err)
	}
	if !reflect.DeepEqual(g.Entries, f.Entries) {
		t.Error("the file reads back differently")
	}
	e, was := entry(g, 1), UpgradeDiag(entry(f, 1))
	if e.Layout != 2 || len(e.Tried) != 7 || e.Edited != now.Unix() || e.Added != was.Added || len(e.Photos) != 1 || e.Photos[0].Caption != "The lights" {
		t.Errorf("upgraded: %+v", e)
	}
	if e := entry(g, 2); !e.Old() || e.Affected != "wifi" || len(e.Photos) != 1 {
		t.Errorf("still old: %+v", e)
	}
}

// A file from a newer DropTrace, or with an entry from one, isn't used.
func TestNewerDiagnostics(t *testing.T) {
	for body, want := range map[string]string{
		`{"format":3,"entries":[]}`: "newer DropTrace",
		`{"format":2,"next":3,"entries":[{"id":1,"layout":2,"when":1796873400,"notes":"x"},{"id":2,"layout":3,"when":1796873400,"notes":"y"}]}`: "entry 2 is in layout 3",
		`{"entries":[]}`: "format 0",
	} {
		dir := t.TempDir()
		os.WriteFile(DiagnosticsPath(dir), []byte(body), 0o640)
		if _, err := ReadDiagnostics(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", body, err)
		}
	}
	// None in a current file is the oldest layout.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "diagnostics.json"), []byte(`{"format":2,"next":2,"entries":[{"id":1,"when":1796873400,"lights":"red"}]}`), 0o640)
	if f, err := ReadDiagnostics(dir); err != nil || !f.Entries[0].Old() {
		t.Errorf("no layout: %+v %v", f, err)
	}
}

// Every event is known, offered by some device, and goes with Other.
func TestDiagDevices(t *testing.T) {
	offered := map[string]bool{}
	seen := map[string]bool{}
	for _, d := range DiagDevices {
		if seen[d.ID] || d.Label == "" {
			t.Errorf("device %q", d.ID)
		}
		seen[d.ID] = true
		es := DiagDeviceEvents(d.ID)
		if want := len(d.Events) + 1; d.ID != diagOther && len(es) != want {
			t.Errorf("%s offers %v, want its %d and Other", d.ID, es, want-1)
		}
		for _, e := range es {
			if d.ID != diagOther {
				offered[e] = true
			}
		}
	}
	for _, e := range DiagEvents {
		if !offered[e.ID] {
			t.Errorf("no device offers %s", e.ID)
		}
	}
	if DiagDeviceEvents("toaster") != nil {
		t.Error("an unknown device offers nothing")
	}
}
