// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// CHANGELOG.md is each release's notes: release.yml publishes a tag's section
// (.github/release-notes.sh) and refuses a tag without one. Its sections are
// "## Unreleased" first, then "## vX.Y.Z - YYYY-MM-DD", newest first, none
// empty, so a slip shows here rather than on release day. A withdrawn
// release's heading ends " (withdrawn)".
func TestChangelog(t *testing.T) {
	raw, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	heading := regexp.MustCompile(`^## (v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?) - ([0-9]{4}-[0-9]{2}-[0-9]{2})( \(withdrawn\))?$`)
	type section struct{ title, date, body string }
	var secs []section
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "## ") {
			secs = append(secs, section{title: line})
			continue
		}
		if len(secs) > 0 {
			secs[len(secs)-1].body += strings.TrimSpace(line)
		}
	}
	if len(secs) < 2 || secs[0].title != "## Unreleased" {
		t.Fatalf("CHANGELOG.md should start with a \"## Unreleased\" section, then each release's")
	}
	seen := map[string]bool{}
	for i, s := range secs[1:] {
		m := heading.FindStringSubmatch(s.title)
		if m == nil {
			t.Errorf("%q isn't a release heading like \"## v0.5.1-beta - 2026-12-13\"", s.title)
			continue
		}
		secs[i+1].date = m[6]
		if seen[m[1]] {
			t.Errorf("%s has two sections", m[1])
		}
		seen[m[1]] = true
		if s.body == "" {
			t.Errorf("%s's section is empty", m[1])
		}
		if prev := secs[i].date; prev != "" && m[6] > prev {
			t.Errorf("%q is below %q, an older release: newest first", s.title, secs[i].title)
		}
	}
}
