// SPDX-License-Identifier: GPL-3.0-or-later

// Command releasetool makes release.json for a release (#147), from
// CHANGELOG.md and the program's own format numbers. Only the release
// workflow runs it; it isn't part of DropTrace.
//
//	go run ./cmd/droptrace/releasetool v0.13.0-beta CHANGELOG.md > release.json
//	go run ./cmd/droptrace/releasetool --check CHANGELOG.md
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: releasetool TAG|--check CHANGELOG.md")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "releasetool:", err)
		os.Exit(1)
	}
}

func run(tag, path string, out *os.File) error {
	text, err := os.ReadFile(path) // #nosec G304 -- the changelog named on the command line
	if err != nil {
		return err
	}
	secs, err := sections(string(text))
	if err != nil {
		return err
	}
	if tag == "--check" {
		return nil
	}
	f, err := releaseFile(tag, secs, time.Now().UTC())
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	// The reader every installed version has must take it.
	if _, err := update.ParseReleaseFile(b); err != nil {
		return err
	}
	_, err = out.Write(append(b, '\n'))
	return err
}

// section is one release's part of CHANGELOG.md, as far as security goes.
type section struct {
	version, date string // "" for Unreleased
	fix           *update.SecurityFix
}

var (
	heading      = regexp.MustCompile(`^## (v\S+) - (\d{4}-\d{2}-\d{2})( \(withdrawn\))?$`)
	securityLine = regexp.MustCompile(`^\*\*Security update:\*\* (?:(no)|yes(?: \(([A-Za-z, ]+)\))?: (\S.*))$`)
)

// sections reads every release's security line:
//
//	**Security update:** no
//	**Security update:** yes: one sentence saying what was fixed.
//	**Security update:** yes (Windows): one sentence.
//
// A release with a "### Security" heading has to have one, so a fix is never
// released without its flag by mistake.
func sections(text string) ([]section, error) {
	var out []section
	needs, has, name := false, false, ""
	end := func() error {
		if needs && !has {
			return fmt.Errorf("%s has a \"### Security\" heading and no \"**Security update:** yes: one sentence\" or \"**Security update:** no\" line (docs/building.md, Releasing)", name)
		}
		return nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			if err := end(); err != nil {
				return nil, err
			}
			needs, has, name = false, false, strings.TrimPrefix(line, "## ")
			s := section{}
			if m := heading.FindStringSubmatch(line); m != nil {
				s.version, s.date = m[1], m[2]
			} else if name != "Unreleased" {
				return nil, fmt.Errorf("%q isn't a release's heading", line)
			}
			out = append(out, s)
		case strings.TrimSpace(line) == "### Security":
			needs = true
		case strings.Contains(strings.ToLower(line), "**security update:**"):
			m := securityLine.FindStringSubmatch(line)
			if m == nil || len(out) == 0 {
				return nil, fmt.Errorf("%s: %q should be \"**Security update:** no\", \"**Security update:** yes: one sentence\" or \"**Security update:** yes (Windows): one sentence\"", name, line)
			}
			if has {
				return nil, fmt.Errorf("%s has two \"**Security update:**\" lines", name)
			}
			has = true
			if m[1] == "no" {
				continue
			}
			s := &out[len(out)-1]
			s.fix = &update.SecurityFix{Version: s.version, Date: s.date, Text: strings.TrimSpace(m[3])}
			for _, p := range strings.Split(m[2], ",") {
				if p = strings.ToLower(strings.TrimSpace(p)); p == "" {
					continue
				}
				if !slices.Contains(update.ReleasePlatforms, p) {
					return nil, fmt.Errorf("%s: %q isn't a platform (%s)", name, p, strings.Join(update.ReleasePlatforms, ", "))
				}
				s.fix.Platforms = append(s.fix.Platforms, p)
			}
			if strings.ContainsAny(s.fix.Text, "*`[]") {
				return nil, fmt.Errorf("%s: the security line's sentence is shown as plain text, so it can't have Markdown in it", name)
			}
		}
	}
	return out, end()
}

// rehearsal is the version a rehearsal builds (release.yml). It has no
// section, so it stands for Unreleased.
const rehearsal = "v0.0.0-rehearsal"

// releaseFile is tag's release.json: every security release up to it.
func releaseFile(tag string, secs []section, now time.Time) (*update.ReleaseFile, error) {
	f := &update.ReleaseFile{Format: update.ReleaseFileFormat, Version: tag, Security: []update.SecurityFix{}, Formats: update.Formats()}
	if tag == rehearsal {
		f.Date = now.Format("2006-01-02")
	}
	for _, s := range secs {
		if s.version == tag {
			f.Date = s.date
		}
		if s.fix == nil || s.version == "" || (tag != rehearsal && update.NewerVersion(s.version, tag)) {
			continue
		}
		f.Security = append(f.Security, *s.fix)
	}
	if f.Date == "" {
		return nil, errors.New("CHANGELOG.md has no section for " + tag)
	}
	return f, nil
}
