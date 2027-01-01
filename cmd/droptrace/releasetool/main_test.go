// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

const changelog = `# Changelog

## Unreleased

## v0.13.0-beta - 2027-02-01

**Security update:** no

### Added

- Something.

## v0.12.0-beta - 2027-01-05

**Security update:** yes: Web page sign-ins could be replayed.

### Security

- Long story.

## v0.11.0-beta - 2026-12-31

**Security update:** yes (Windows, Docker): Files could be read by other users.

## v0.10.0-beta - 2026-12-01

### Added

- No line at all.
`

func TestReleaseFile(t *testing.T) {
	secs, err := sections(changelog)
	if err != nil {
		t.Fatal(err)
	}
	f, err := releaseFile("v0.13.0-beta", secs, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := []update.SecurityFix{
		{Version: "v0.12.0-beta", Date: "2027-01-05", Text: "Web page sign-ins could be replayed."},
		{Version: "v0.11.0-beta", Date: "2026-12-31", Platforms: []string{"windows", "docker"}, Text: "Files could be read by other users."},
	}
	if !reflect.DeepEqual(f.Security, want) || f.Date != "2027-02-01" || f.Version != "v0.13.0-beta" {
		t.Errorf("got %+v", f)
	}
	for _, k := range []string{"config", "state", "log", "layout"} {
		if r := f.Formats[k]; r.Writes < 1 || r.Reads < 1 || r.Reads > r.Writes {
			t.Errorf("formats[%s] = %+v", k, r)
		}
	}
	// An earlier release's file doesn't know of later fixes.
	if f, err := releaseFile("v0.11.0-beta", secs, time.Time{}); err != nil || len(f.Security) != 1 {
		t.Errorf("v0.11.0-beta: %+v, %v", f, err)
	}
	if _, err := releaseFile("v0.14.0", secs, time.Time{}); err == nil {
		t.Error("a release with no section was accepted")
	}
	if f, err := releaseFile(rehearsal, secs, time.Unix(1800000000, 0).UTC()); err != nil || f.Date != "2027-01-15" || len(f.Security) != 2 {
		t.Errorf("rehearsal: %+v, %v", f, err)
	}
}

func TestSecurityLines(t *testing.T) {
	for line, ok := range map[string]bool{
		"**Security update:** no":                            true,
		"**Security update:** yes: One sentence.":            true,
		"**Security update:** yes (Linux): One sentence.":    true,
		"**Security update:** yes":                           false,
		"**Security update:** yes: ":                         false,
		"**Security update:** maybe":                         false,
		"**Security update:** yes (Macs): One sentence.":     false,
		"**Security update:** yes: See [this](https://x).":   false,
		"**security update:** yes: Wrong case.":              false,
		"- **Security update:** no":                          false,
		"**Security update:** no\n\n**Security update:** no": false,
		"": false, // "### Security" alone
	} {
		_, err := sections("## Unreleased\n\n## v1.0.0 - 2027-01-01\n\n" + line + "\n\n### Security\n\n- x\n")
		if (err == nil) != ok {
			t.Errorf("%q: %v", line, err)
		}
	}
}

// The repository's own changelog makes a release.json for its newest
// release, which the program reads.
func TestThisChangelog(t *testing.T) {
	const path = "../../../CHANGELOG.md"
	if err := run("--check", path, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	secs, _ := sections(string(b))
	out, err := os.Create(filepath.Join(t.TempDir(), update.ReleaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := run(secs[1].version, path, out); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(out.Name())
	f, err := update.ParseReleaseFile(b)
	if err != nil || f.Version != secs[1].version {
		t.Fatalf("%v: %s", err, b)
	}
	// The field names installed versions read: they can't change.
	var raw map[string]any
	json.Unmarshal(b, &raw)
	for _, k := range []string{"format", "version", "date", "security", "formats"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("release.json has no %q:\n%s", k, b)
		}
	}
	if !strings.Contains(string(b), `"reads_from"`) || !strings.Contains(string(b), `"writes"`) {
		t.Errorf("the formats' fields changed:\n%s", b)
	}
}
