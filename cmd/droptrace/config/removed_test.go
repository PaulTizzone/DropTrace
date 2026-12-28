// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every setting a release ever had is a setting now or in removedKeys, so
// Settings can take it out instead of calling it unknown (#134). A setting
// that's removed stays in the list; a new one is added to it.
func TestReleasedSettingsAreKnown(t *testing.T) {
	b, err := os.ReadFile("testdata/released-settings.txt")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, k := range strings.Fields(string(b)) {
		listed[k] = true
		if !IsKnownKey(k) && !IsRemovedKey(k) {
			t.Errorf("%s was in a release, and is neither a setting nor in removedKeys", k)
		}
		if IsKnownKey(k) && IsRemovedKey(k) {
			t.Errorf("%s is a setting and in removedKeys", k)
		}
	}
	for _, d := range SettingDefs {
		if !listed[d.Key] {
			t.Errorf("add %s to testdata/released-settings.txt, so it's looked after if it's ever removed", d.Key)
		}
	}
}

// v0.7.0-beta's own files after a cleanup: no notes, nothing left of the
// removed settings, and everything else as it was (#134).
func TestClearRemovedV070(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "droptrace.conf")
		for _, f := range ConfigFileNames {
			b, err := os.ReadFile("testdata/v0.7.0-" + f)
			if err != nil {
				t.Fatal(err)
			}
			s := strings.ReplaceAll(string(b), "\r\n", "\n")
			if f == FileReport {
				s = strings.Replace(s, `CUSTOMER_NAME=""`, `CUSTOMER_NAME="Sam Lee"`, 1)
				s = strings.Replace(s, `STEP_WIRED=""`, "# mine: with the blue cable\nSTEP_WIRED=\"2026-12-01\"", 1)
				s = strings.Replace(s, `STEPS_OTHER=""`, `STEPS_OTHER="moved the router"`, 1)
				s += "NOT_A_SETTING=\"x\"\n"
			}
			if err := os.WriteFile(filepath.Join(dir, f), []byte(strings.ReplaceAll(s, "\n", nl)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		before, err := ReadConfigSet(path)
		if err != nil {
			t.Fatal(err)
		}
		notes := before.RemovedNotes()
		if len(notes) != 2 || notes[0].Value != "2026-12-01" || notes[1].Value != "moved the router" {
			t.Fatalf("RemovedNotes = %+v", notes)
		}
		if err := SaveConfigSet(path, map[string]string{ClearRemovedKey: "1"}, false); err != nil {
			t.Fatal(err)
		}
		after, err := ReadConfigSet(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(after.Warnings) != 1 || !strings.Contains(after.Warnings[0], "NOT_A_SETTING") {
			t.Errorf("notes after the cleanup: %q", after.Warnings)
		}
		if len(after.RemovedNotes()) != 0 {
			t.Error("notes still listed")
		}
		for k, v := range before.All {
			if after.All[k] != v {
				t.Errorf("%s was %q and is now %q", k, v, after.All[k])
			}
		}
		if len(after.All) != len(before.All) {
			t.Errorf("%d settings before, %d after", len(before.All), len(after.All))
		}
		for _, f := range ConfigFileNames {
			text := after.Text[f]
			for k, help := range removedHelp {
				if strings.Contains(strings.ReplaceAll(text, "\r\n", "\n"), "# "+strings.Split(help, "\n")[0]) {
					t.Errorf("%s: %s's help is still there", f, k)
				}
			}
			if nl == "\r\n" && strings.Count(text, "\n") != strings.Count(text, "\r\n") {
				t.Errorf("%s: line endings changed", f)
			}
		}
		if !strings.Contains(after.Text[FileReport], "# mine: with the blue cable") {
			t.Error("the person's own comment went too")
		}
	}
}

// With nothing of the person's own under it, the section goes whole, and the
// file is what v0.7.0-beta would have written without it.
func TestDropRemovedHelpWholeSection(t *testing.T) {
	b, err := os.ReadFile("testdata/v0.7.0-report.conf")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	drop := map[string]string{}
	for _, k := range removedIn(text) {
		drop[k] = dropKey
	}
	want, _, _ := strings.Cut(text, "\n"+sectionLine("Steps already taken"))
	if got := dropRemovedHelp(updateConfigText(text, drop)); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

// A heading stays while a setting is left under it.
func TestDropRemovedHelpKeepsHeading(t *testing.T) {
	in := sectionLine("Alerts") + "\n\n# " + removedHelp["WEBHOOK_FORMAT"] + "\n\n# About this.\nKEEP=\"1\"\n"
	want := sectionLine("Alerts") + "\n\n# About this.\nKEEP=\"1\"\n"
	if got := dropRemovedHelp(in); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if in := "# " + removedHelp["WEBHOOK_FORMAT"] + "\nWEBHOOK_FORMAT=\"json\"\n"; dropRemovedHelp(in) != in {
		t.Error("the help went while its setting is there")
	}
}
