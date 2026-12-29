// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
)

// #100: add takes every field; edit replaces only what's given.
func TestDiagFlags(t *testing.T) {
	c := analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}}
	err := diagFlags(&c, []string{"--when", "2026-12-01 10:00", "--by", "technician", "--device", "router", "--event", "restarted", "--event-note", "at the wall",
		"--device-other=Smart TV", "--event=lost", "--event-other", "Swapped the power board", "--condition", "rain", "--isp-reported", "--isp-ref", "R1", "--line-test", "--indicators", "red", "--notes", "a note"}, false)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Entry
	if c.WhenAt != "2026-12-01 10:00" || triedText(e) != "Router or gateway: Restarted (at the wall)|Smart TV: Lost connection|Swapped the power board" || e.Indicators != "red" || !e.ISPReported || !e.LineTest || e.Notes != "a note" || e.By != analyser.DiagTechnician {
		t.Errorf("add: %+v %+v", c, e)
	}
	edit := analyser.DiagChange{Op: "edit", ID: 1, Entry: &analyser.DiagEntry{When: 1764543600, Tried: []analyser.DiagTried{{Device: "ntd", Event: "restarted"}}, Conditions: []string{"rain"}, Notes: "keep"}}
	if err := diagFlags(&edit, []string{"--device", "computer", "--event", "direct", "--condition", "none", "--indicators", "green"}, true); err != nil {
		t.Fatal(err)
	}
	if e := edit.Entry; triedText(e) != "Computer: Connected straight to the router" || len(e.Conditions) != 0 || e.Notes != "keep" || e.Indicators != "green" {
		t.Errorf("edit: %+v", e)
	}
	if err := diagFlags(&edit, []string{"--device", "none"}, true); err != nil || len(edit.Entry.Tried) != 0 {
		t.Errorf("--device none: %v %+v", err, edit.Entry)
	}
	for _, bad := range [][]string{{"--device", "hacked", "--event", "restarted"}, {"--device", "router"}, {"--event", "restarted"}, {"--event-note", "x", "--notes", "y"},
		{"--device", "cable", "--event", "firmware"}, {"--device", "router", "--event", "restarted", "--event", "moved"}, {"--notes"}, {"--colour", "red"}, {}} {
		c := analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}}
		if err := diagFlags(&c, bad, false); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func triedText(e *analyser.DiagEntry) string {
	var out []string
	for _, r := range e.Tried {
		out = append(out, r.Text())
	}
	return strings.Join(out, "|")
}

// The help lists every device and event the options take.
func TestDiagHelpLists(t *testing.T) {
	help := diagDeviceHelp()
	for _, d := range analyser.DiagDevices {
		if d.ID != "other" && !strings.Contains(help, "  "+d.ID+" ") {
			t.Errorf("the help lacks %s", d.ID)
		}
	}
	for _, l := range strings.Split(help, "\n") {
		if len(l) > 80 {
			t.Errorf("too long: %q", l)
		}
	}
}

// #106: add takes one photo; edit takes photos off and re-captions them.
func TestDiagPhotoFlags(t *testing.T) {
	dir := t.TempDir()
	photo := filepath.Join(dir, "lights.jpg")
	os.WriteFile(photo, []byte("\xff\xd8\xffphoto"), 0o600)
	c := analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}}
	if err := diagFlags(&c, []string{"--photo", photo, "--caption", "The lights"}, false); err != nil {
		t.Fatal(err) // only a photo: not empty
	}
	if string(c.Photo) != "\xff\xd8\xffphoto" || c.Caption != "The lights" {
		t.Errorf("add: %q %q", c.Photo, c.Caption)
	}
	h := func(b byte) string { return strings.Repeat(string(b), 64) }
	old := []analyser.DiagPhoto{{SHA256: h('a')}, {SHA256: h('b')}, {SHA256: h('c')}}
	edit := analyser.DiagChange{Op: "edit", ID: 1, Entry: &analyser.DiagEntry{When: 1764543600, Notes: "keep", Photos: append([]analyser.DiagPhoto(nil), old...)}}
	if err := diagFlags(&edit, []string{"--remove-photo", "2", "--photo-caption", "3", "The pit"}, true); err != nil {
		t.Fatal(err)
	}
	if p := edit.Entry.Photos; len(p) != 2 || p[0].SHA256 != h('a') || p[1].SHA256 != h('c') || p[1].Caption != "The pit" {
		t.Errorf("edit: %+v", p)
	}
	big := filepath.Join(dir, "big.jpg")
	os.WriteFile(big, make([]byte, analyser.DiagPhotoMaxUpload+1), 0o600)
	for _, bad := range []struct {
		opts []string
		edit bool
	}{
		{[]string{"--caption", "x", "--notes", "y"}, false},      // a caption with no photo
		{[]string{"--photo", photo, "--photo", photo}, false},    // one photo
		{[]string{"--photo", big}, false},                        // too big
		{[]string{"--photo", filepath.Join(dir, "none")}, false}, // missing
		{[]string{"--remove-photo", "1", "--notes", "y"}, false}, // edit only
		{[]string{"--remove-photo", "4"}, true},                  // no photo 4
		{[]string{"--photo-caption", "1"}, true},                 // no caption
		{[]string{"--photo", photo}, true},                       // edit adds none
	} {
		c := analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{Photos: append([]analyser.DiagPhoto(nil), old...)}}
		if !bad.edit {
			c.Entry.Photos = nil
		}
		if err := diagFlags(&c, bad.opts, bad.edit); err == nil {
			t.Errorf("%q should be refused", bad.opts)
		}
	}
}
