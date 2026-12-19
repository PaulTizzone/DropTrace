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
	err := diagFlags(&c, []string{"--when", "2026-12-01 10:00", "--step", "restarted", "--step=wired", "--condition", "rain",
		"--affected", "wifi", "--isp-reported", "--isp-ref", "R1", "--line-test", "--lights", "red", "--notes", "a note"}, false)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Entry
	if c.WhenAt != "2026-12-01 10:00" || strings.Join(e.Steps, ",") != "restarted,wired" || e.Affected != "wifi" || !e.ISPReported || !e.LineTest || e.Notes != "a note" {
		t.Errorf("add: %+v %+v", c, e)
	}
	edit := analyser.DiagChange{Op: "edit", ID: 1, Entry: &analyser.DiagEntry{When: 1764543600, Steps: []string{"restarted"}, Conditions: []string{"rain"}, Notes: "keep"}}
	if err := diagFlags(&edit, []string{"--step", "wired", "--condition", "none", "--lights", "green"}, true); err != nil {
		t.Fatal(err)
	}
	if e := edit.Entry; strings.Join(e.Steps, ",") != "wired" || len(e.Conditions) != 0 || e.Notes != "keep" || e.Lights != "green" {
		t.Errorf("edit: %+v", e)
	}
	for _, bad := range [][]string{{"--step", "hacked"}, {"--notes"}, {"--colour", "red"}, {}} {
		c := analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}}
		if err := diagFlags(&c, bad, false); err == nil {
			t.Errorf("%q should be refused", bad)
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
