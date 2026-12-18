// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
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
