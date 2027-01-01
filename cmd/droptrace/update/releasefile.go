// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// release.json (#147) says what a program can't tell from a release's files:
// which releases so far fixed a security issue, and which formats this one
// uses. release.yml makes it from CHANGELOG.md (cmd/droptrace/releasetool)
// before the checksums, so the signed SHA256SUMS covers it.
//
// Installed versions read the files of releases made long after them, so
// its format has to last, before v1.0 too: fields may be added, never
// removed or given another meaning, and "format" stays 1.

// ReleaseFileName is the file's name in a release.
const ReleaseFileName = "release.json"

// ReleaseFileFormat is the file's format.
const ReleaseFileFormat = 1

// maxReleaseJSON is the most of it that's read: one line for each security
// release is a few KB.
const maxReleaseJSON = 256 << 10

// ReleaseFile is release.json.
type ReleaseFile struct {
	Format   int                    `json:"format"`
	Version  string                 `json:"version"` // the release it's in
	Date     string                 `json:"date"`    // YYYY-MM-DD, from its changelog heading
	Security []SecurityFix          `json:"security"`
	Formats  map[string]FormatRange `json:"formats"` // config, state, log and layout
}

// SecurityFix is one release that fixed a security issue: this one or any
// before it, so going from v0.11 to v0.13 still tells of v0.12's.
type SecurityFix struct {
	Version   string   `json:"version"`
	Date      string   `json:"date"`
	Platforms []string `json:"platforms,omitempty"` // windows, linux, docker, flatpak; none means all of them
	Text      string   `json:"text"`                // one sentence
}

// FormatRange is the format a release writes, and the oldest it can still
// read or upgrade.
type FormatRange struct {
	Writes int `json:"writes"`
	Reads  int `json:"reads_from"`
}

// Formats are the formats this version uses, as release.json gives them.
// Before v1.0 no release reads an earlier format; from v1.0 reads_from stays
// at the oldest one.
func Formats() map[string]FormatRange {
	return map[string]FormatRange{
		"config": {config.ConfigVersion, config.ConfigVersion},
		"state":  {config.StateFormat, config.StateFormat},
		"log":    {config.LogFormat, config.LogFormat},
		"layout": {config.LayoutVersion, config.LayoutVersion},
	}
}

// ReleasePlatforms are the platforms a fix can be for.
var ReleasePlatforms = []string{"windows", "linux", "docker", "flatpak"}

var releaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})(-[0-9A-Za-z.-]{1,40})?$`)

// ParseReleaseFile reads release.json. Fields it doesn't know are ignored
// (a later release's); one it can't rely on is refused whole.
func ParseReleaseFile(b []byte) (*ReleaseFile, error) {
	if len(b) > maxReleaseJSON {
		return nil, errors.New("release.json is bigger than expected")
	}
	var f ReleaseFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("release.json can't be read: %w", err)
	}
	if f.Format != ReleaseFileFormat {
		return nil, fmt.Errorf("release.json is in format %d, and this version reads format %d", f.Format, ReleaseFileFormat)
	}
	if !releaseTag.MatchString(f.Version) {
		return nil, errors.New("release.json names no version")
	}
	for i := range f.Security {
		s := &f.Security[i]
		if !releaseTag.MatchString(s.Version) {
			return nil, errors.New("release.json has a security fix with no version")
		}
		s.Text = oneLine(s.Text, 400)
	}
	return &f, nil
}

// oneLine keeps a sentence fit for a log line, a notification or the page:
// no control characters, and no more than max of them.
func oneLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max])) + "…"
	}
	return s
}

// ThisPlatform is what this install answers to in a fix's platforms. The
// Docker image and the Flatpak run the Linux program, so its fixes are
// theirs too.
func ThisPlatform() []string {
	switch {
	case platform.Docker():
		return []string{"linux", "docker"}
	case platform.Flatpak():
		return []string{"linux", "flatpak"}
	}
	return []string{runtime.GOOS}
}

// FixesSince are the security fixes newer than running, up to and including
// this release, that are for any of platforms: newest first.
func (f *ReleaseFile) FixesSince(running string, platforms []string) []SecurityFix {
	var out []SecurityFix
	if f == nil {
		return nil
	}
	for _, s := range f.Security {
		if !NewerVersion(s.Version, running) || NewerVersion(s.Version, f.Version) || !fixFor(s, platforms) {
			continue
		}
		at := len(out)
		for at > 0 && NewerVersion(s.Version, out[at-1].Version) {
			at--
		}
		out = append(out[:at], append([]SecurityFix{s}, out[at:]...)...)
	}
	return out
}

func fixFor(s SecurityFix, platforms []string) bool {
	if len(s.Platforms) == 0 {
		return true
	}
	for _, p := range s.Platforms {
		for _, mine := range platforms {
			if strings.EqualFold(p, mine) {
				return true
			}
		}
	}
	return false
}

// known keeps the last release.json that passed its checks: a release can't
// be changed once it's published, so it's downloaded once.
var known struct {
	sync.Mutex
	file *ReleaseFile
}

// LoadFixes gets a newer release's release.json and says in info which
// security fixes it has for this install. When the file can't be had or
// fails a check, FixesUnknown says why, and the release counts as an
// ordinary update: never as one without security fixes.
func LoadFixes(info *ReleaseInfo) {
	if info == nil || !NewerVersion(info.Version, about.Version) {
		return
	}
	info.File, info.FixesUnknown = nil, nil
	known.Lock()
	f := known.file
	known.Unlock()
	if f == nil || f.Version != info.Version {
		var err error
		if f, err = FetchReleaseFile(info); err != nil {
			info.FixesUnknown = err
			return
		}
		known.Lock()
		known.file = f
		known.Unlock()
	}
	info.File = f
	info.Fixes = f.FixesSince(about.Version, ThisPlatform())
}

// FetchReleaseFile downloads a release's release.json and checks it: against
// the signed SHA256SUMS, and that it's that release's own. Nothing is
// written to disk.
func FetchReleaseFile(info *ReleaseInfo) (*ReleaseFile, error) {
	url := info.Assets[ReleaseFileName]
	if url == "" {
		return nil, notInRelease("the release has no " + ReleaseFileName)
	}
	if info.Sums == "" || info.SumsSig == "" {
		return nil, errors.New("the release has no signed checksums")
	}
	sums, err := fetchSmall(info.Sums, 1<<20)
	if err != nil {
		return nil, err
	}
	sig, err := fetchSmall(info.SumsSig, 4<<10)
	if err != nil {
		return nil, err
	}
	b, err := fetchSmall(url, maxReleaseJSON)
	if err != nil {
		return nil, err
	}
	return CheckReleaseFile(b, sums, sig, info.Version)
}

// CheckReleaseFile checks a release.json with its release's SHA256SUMS and
// their signature, then reads it. version is the release it must be from, so
// another release's (signed too) can't stand in for it.
func CheckReleaseFile(b, sums, sig []byte, version string) (*ReleaseFile, error) {
	keys, err := ParseReleaseKeys(ReleaseKeyPEM)
	if err != nil {
		return nil, err
	}
	if err := verifySums(keys, sums, sig); err != nil {
		return nil, err
	}
	if err := checkSum(b, ReleaseFileName, string(sums)); err != nil {
		return nil, err
	}
	f, err := ParseReleaseFile(b)
	if err != nil {
		return nil, err
	}
	if f.Version != version {
		return nil, fmt.Errorf("the release's %s is for %s", ReleaseFileName, f.Version)
	}
	return f, nil
}

// fetchSmall downloads a small file into memory, refusing more than max.
func fetchSmall(url string, max int64) ([]byte, error) {
	name := path.Base(url)
	if !strings.HasPrefix(url, "https://") {
		return nil, &DownloadError{fmt.Errorf("refusing to download %s: not https://", name)}
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, &DownloadError{err}
	}
	req.Header.Set("User-Agent", about.Name+"/"+about.Version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, &DownloadError{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, &DownloadError{fmt.Errorf("downloading %s: %s", name, resp.Status)}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, &DownloadError{err}
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is bigger than expected", name)
	}
	return b, nil
}

// releaseTagPage is a release's page on GitHub.
const releaseTagPage = "https://github.com/PaulTizzone/droptrace/releases/tag/"

// SecurityText says what a release's security fixes are, for the alert, the
// banner and `update --check`: what was fixed, never how bad it is or what
// might have happened. "" when it has none for this install.
func (r *ReleaseInfo) SecurityText() string {
	if r == nil || len(r.Fixes) == 0 {
		return ""
	}
	var parts []string
	for _, f := range r.Fixes {
		t := strings.TrimSuffix(f.Text, ".")
		if t == "" {
			t = "see its release notes"
		}
		if f.Version != r.Version {
			t = f.Version + ": " + t
		}
		parts = append(parts, t)
	}
	const most = 3
	if n := len(parts); n > most {
		parts = append(parts[:most], fmt.Sprintf("and %d more", n-most))
	}
	return strings.Join(parts, "; ") + "."
}

// SecurityAlert is the alert's detail (EVENT_SECURITY_UPDATE).
func (r *ReleaseInfo) SecurityAlert() string {
	s := "DropTrace " + r.Version + " is available (running " + about.Version + ") and fixes a security issue"
	if len(r.Fixes) > 1 {
		s = "DropTrace " + r.Version + " is available (running " + about.Version + "), with security fixes"
	}
	s += ": " + r.SecurityText()
	if n := PackageNote(); n != "" {
		s += " " + n
	}
	return s + " " + releaseTagPage + r.Version
}

// PackageNote says, where something other than DropTrace does the updating
// from a package of its own, that the package can come later.
func PackageNote() string {
	if platform.Flatpak() {
		return "The Flatpak may arrive later than the release."
	}
	return ""
}

// newestFix is the version of the newest security fix for this install: what
// an alert is remembered by, so a later release without one alerts no more.
func (r *ReleaseInfo) newestFix() string {
	if r == nil || len(r.Fixes) == 0 {
		return ""
	}
	return r.Fixes[0].Version
}

// AlertState is what's been alerted, kept beside the logs (UpdatesFile).
type AlertState struct {
	Format   int    `json:"format"` // config.StateFormat
	Security string `json:"security,omitempty"`
	At       int64  `json:"at,omitempty"`
}

// NeedsAlert says whether a release has a security fix no alert has been
// raised for, and notes it as raised at t.
func (s *AlertState) NeedsAlert(r *ReleaseInfo, t time.Time) bool {
	fix := r.newestFix()
	if fix == "" || (s.Security != "" && !NewerVersion(fix, s.Security)) {
		return false
	}
	s.Format, s.Security, s.At = config.StateFormat, fix, t.Unix()
	return true
}
