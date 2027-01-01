// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Automatic updates (#148): which release to install, and when. Nothing here
// installs anything: the updater (`droptrace update --auto`, run as root or
// SYSTEM by its own timer) asks PlanAuto what to do, and keeps what it knows
// in a file of its own that the dashboard and `status` read.

// AutoAskEvery is how often the updater asks GitHub, at most.
const AutoAskEvery = 6 * time.Hour

// maxAutoReleases is how many of the newest releases are looked at. The
// newest release's release.json lists every security fix before it, so an
// install further behind than this still gets them all.
const maxAutoReleases = 12

// AutoRelease is a release newer than this version, as the updater keeps it.
type AutoRelease struct {
	Version   string       `json:"version"`
	URL       string       `json:"url"`
	Published int64        `json:"published,omitempty"` // when GitHub says it came out
	File      *ReleaseFile `json:"file,omitempty"`      // its release.json, checked
	Bad       string       `json:"bad,omitempty"`       // why its release.json can't be used
}

// AutoResult is how an automatic update ended.
type AutoResult struct {
	At      int64  `json:"at"`
	From    string `json:"from"`
	Version string `json:"version"`
	Failed  string `json:"failed,omitempty"` // a key of the engine's UpdateFailReasons; "" when it was installed
}

// AutoState is the updater's file (AutoStateFile): written only by the
// updater, as root or SYSTEM, and readable by everyone. It holds no secrets.
type AutoState struct {
	Format   int               `json:"format"`             // config.StateFormat
	Asked    int64             `json:"asked,omitempty"`    // when GitHub last answered
	AskErr   string            `json:"ask_err,omitempty"`  // why it hasn't since
	Releases []AutoRelease     `json:"releases,omitempty"` // newer than this version, newest first
	When     string            `json:"when,omitempty"`     // the UPDATE_WHEN that Slot goes with
	Slot     int64             `json:"slot,omitempty"`     // the latest scheduled time already dealt with
	Failed   map[string]string `json:"failed,omitempty"`   // releases that failed, and why: never tried again
	Misses   int               `json:"misses,omitempty"`   // downloads in a row that failed
	Held     string            `json:"held,omitempty"`     // the newest release alerted as held back
	Waiting  string            `json:"waiting,omitempty"`  // what an update that's due waits for
	Pending  *AutoResult       `json:"pending,omitempty"`  // being installed
	Last     *AutoResult       `json:"last,omitempty"`     // the last one that ended
}

// AutoStateFile is the updater's file, beside the service's requests folder:
// "" where there are no automatic updates.
func AutoStateFile() string {
	if config.RequestsDir() == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(config.RequestsDir()), "auto-update.json")
}

// ReadAutoState is the updater's file. One that's missing, damaged or in
// another format counts as a new one.
func ReadAutoState() *AutoState { return readAutoState(AutoStateFile()) }

func readAutoState(path string) *AutoState {
	var st AutoState
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &st) != nil || st.Format != config.StateFormat {
		return &AutoState{Format: config.StateFormat}
	}
	return &st
}

// Save writes the updater's file.
func (st *AutoState) Save() error {
	st.Format = config.StateFormat
	b, _ := json.MarshalIndent(st, "", "  ")
	return platform.WriteNewThenReplace(AutoStateFile(), append(b, '\n'), 0o644)
}

// AskDue says whether it's time to ask GitHub again.
func (st *AutoState) AskDue(now time.Time) bool {
	asked := time.Unix(st.Asked, 0)
	return st.Asked == 0 || asked.After(now) || now.Sub(asked) >= AutoAskEvery
}

// Ready brings the file up to date with the settings and the running
// version, before a plan. A schedule that's new or has changed starts at its
// next time, not with the one that has just gone by.
func (st *AutoState) Ready(set config.AutoUpdate, running string, now time.Time) {
	last := set.When.Last(now).Unix()
	if when := set.When.String(); st.When != when || st.Slot > last {
		st.When, st.Slot = when, last
	}
	keep := st.Releases[:0]
	for _, r := range st.Releases {
		if NewerVersion(r.Version, running) {
			keep = append(keep, r)
		}
	}
	st.Releases = keep
	for v := range st.Failed {
		if !NewerVersion(v, running) {
			delete(st.Failed, v)
		}
	}
}

// Fail notes that a release failed, so it's never tried again by itself.
func (st *AutoState) Fail(version, reason string) {
	if st.Failed == nil {
		st.Failed = map[string]string{}
	}
	st.Failed[version] = reason
}

// released is when a release came out: the later of what GitHub says and the
// date in its signed release.json (as that day first starts, anywhere), so
// neither alone makes it look older.
func (r *AutoRelease) released() time.Time {
	t := time.Unix(r.Published, 0)
	if r.File != nil {
		if d, err := time.Parse("2006-01-02", r.File.Date); err == nil && d.Add(-14*time.Hour).After(t) {
			t = d.Add(-14 * time.Hour)
		}
	}
	return t
}

// AutoPlan is what PlanAuto decided.
type AutoPlan struct {
	Pick     *AutoRelease // the release to install; nil for none
	Security bool         // it has a security fix this install is missing
	Now      bool         // it's due now
	Due      time.Time    // when it will be, when that isn't now

	Held    *AutoRelease // the newest release that won't be installed by itself
	HeldWhy string
}

// PlanAuto decides what to install, and when, from what the updater knows:
// the releases newer than running (st, after Ready) and the settings. now is
// in the logs' time zone.
//
// A release that changes a format it can't upgrade from is held back, and so
// is one whose release.json is missing or failed its checks. A release that
// failed isn't tried again. A security update is the release that has every
// fix this install can be given; UPDATE_DELAY never holds it back. Any other
// update is the newest release that has been out for UPDATE_DELAY.
func PlanAuto(set config.AutoUpdate, st *AutoState, running string, have map[string]FormatRange, platforms []string, now time.Time) AutoPlan {
	var p AutoPlan
	if !set.On() {
		return p
	}
	var ok []*AutoRelease // newest first
	for i := range st.Releases {
		r := &st.Releases[i]
		if !NewerVersion(r.Version, running) || (preRelease(running) == "" && preRelease(r.Version) != "") {
			continue
		}
		if _, failed := st.Failed[r.Version]; failed {
			continue
		}
		why := r.Bad
		if r.File != nil {
			why = formatsWhy(have, r.File.Formats)
		}
		if why != "" {
			wanted := r.File == nil || set.Mode == config.AutoAll || len(r.File.FixesSince(running, platforms)) > 0
			if p.Held == nil && wanted {
				p.Held, p.HeldWhy = r, why
			}
			continue
		}
		if r.File != nil {
			ok = append(ok, r)
		}
	}
	sort.SliceStable(ok, func(i, j int) bool { return NewerVersion(ok[i].Version, ok[j].Version) })
	aged := func(r *AutoRelease) bool { return !r.released().Add(set.Delay).After(now) }

	// The newest fix any of them has, then the release to get it from: the
	// newest old enough that UPDATE_AUTO allows, or else the first with it.
	fix := ""
	for _, r := range ok {
		if f := r.File.FixesSince(running, platforms); len(f) > 0 && (fix == "" || NewerVersion(f[0].Version, fix)) {
			fix = f[0].Version
		}
	}
	if fix != "" {
		for _, r := range ok {
			if NewerVersion(fix, r.Version) {
				break
			}
			p.Pick = r
			if set.Mode == config.AutoAll && aged(r) {
				break
			}
		}
		p.Security = true
		if set.SecurityNow {
			p.Now = true
			return p
		}
		p.schedule(set, st, now, now)
		return p
	}
	if set.Mode != config.AutoAll {
		return p
	}
	for _, r := range ok {
		if aged(r) {
			p.Pick = r
			p.schedule(set, st, now, now)
			return p
		}
	}
	if len(ok) > 0 { // the first to be old enough
		first := ok[0]
		for _, r := range ok {
			if r.released().Before(first.released()) {
				first = r
			}
		}
		p.Pick = first
		p.schedule(set, st, first.released().Add(set.Delay), now)
	}
	return p
}

// schedule says when a release that may be installed from ready is due: at
// the scheduled time that hasn't been dealt with, or the next after ready.
func (p *AutoPlan) schedule(set config.AutoUpdate, st *AutoState, ready, now time.Time) {
	switch {
	case !ready.After(now) && (set.When.Now || set.When.Last(now).Unix() > st.Slot):
		p.Now = true
	case set.When.Now:
		p.Due = ready.In(now.Location())
	default:
		p.Due = set.When.Next(ready.In(now.Location()).Add(-time.Second))
		if !p.Due.After(now) {
			p.Due = set.When.Next(now)
		}
	}
}

// formatsWhy says which format a release changes that it can't upgrade this
// install's files from: "" when there's none.
func formatsWhy(have, its map[string]FormatRange) string {
	var bad []string
	for _, name := range human.SortedKeys(have) {
		r, ok := its[name]
		mine := have[name].Writes
		switch {
		case !ok:
			bad = append(bad, "it doesn't say which "+name+" format it uses")
		case r.Writes < mine || r.Reads > mine:
			bad = append(bad, fmt.Sprintf("it changes the %s format (%d to %d) with no upgrade from this version's", name, mine, r.Writes))
		}
	}
	return strings.Join(bad, "; ")
}

// FetchNewer asks GitHub for the releases newer than running, newest first,
// with each one's release.json. Those st has already read aren't downloaded
// again. The ReleaseInfo of each comes back too, to install from.
func FetchNewer(st *AutoState, running string) ([]AutoRelease, map[string]*ReleaseInfo, error) {
	list, err := fetchReleases()
	if err != nil {
		return nil, nil, err
	}
	sort.SliceStable(list, func(i, j int) bool { return NewerVersion(list[i].Tag, list[j].Tag) })
	had := map[string]AutoRelease{}
	for _, r := range st.Releases {
		had[r.Version] = r
	}
	var out []AutoRelease
	infos := map[string]*ReleaseInfo{}
	for _, rel := range list {
		if rel.Draft || !releaseTag.MatchString(rel.Tag) || !NewerVersion(rel.Tag, running) || infos[rel.Tag] != nil {
			continue
		}
		if len(out) == maxAutoReleases {
			break
		}
		info := releaseInfo(rel, msiArch())
		infos[rel.Tag] = info
		r := AutoRelease{Version: rel.Tag, URL: releaseTagPage + rel.Tag}
		if !rel.Published.IsZero() {
			r.Published = rel.Published.Unix()
		}
		if old, ok := had[rel.Tag]; ok && old.File != nil {
			r.File = old.File
		} else if f, err := FetchReleaseFile(info); err == nil {
			r.File = f
		} else if down := (*DownloadError)(nil); errors.As(err, &down) {
			return nil, nil, err // the network: nothing is known, so ask again at the next wake
		} else {
			r.Bad = "its release.json is missing or failed its check"
		}
		out = append(out, r)
	}
	return out, infos, nil
}

// Where automatic updates work ------------------------------------------------

const autoGuide = " See docs/automatic-updates.md."

// autoWhere is what AutoAvailable looks at, so the tests can say.
type autoWhere struct {
	docker, flatpak, user bool
	version, os, by, init string
}

// AutoAvailable says whether this install can update itself, and when it
// can't, why, and what does the updating instead: text to show, never a hint
// hidden behind something.
func AutoAvailable() (bool, string) {
	why := autoWhere{docker: platform.Docker(), flatpak: platform.Flatpak(), user: platform.UserMode(),
		version: about.Version, os: runtime.GOOS, by: config.InstalledBy(), init: initSystem()}.why()
	if why != "" {
		return false, "Automatic updates aren't available: " + why + autoGuide
	}
	return true, ""
}

func (w autoWhere) why() string {
	switch {
	case w.docker:
		return "this is the Docker image, which is updated from the host, not from inside it. Use a timer on the host that runs docker compose pull && docker compose up -d."
	case w.flatpak:
		return "this is the Flatpak, and Flatpak does the updating. Run flatpak update " + platform.AppID + ", or turn on your software centre's automatic updates."
	case w.user:
		return "this copy runs as you, not as an installed service."
	case w.version == "" || w.version == "dev":
		return "this is a development build."
	case w.os != "linux" && w.os != "windows":
		return "they work on Linux and Windows only."
	case w.by == "":
		return "nothing says how this DropTrace was installed. Install it with the installer, or run droptrace update once if that's how it was installed."
	case w.os == "windows" && w.by == config.ByExe:
		return "DropTrace was installed from the bare program or the portable ZIP. Install the Windows installer (the MSI) over it."
	case w.os == "windows" && w.by == config.ByMSI:
		return ""
	case w.os == "linux" && w.by == config.ByInstaller:
		if w.init == "systemd" {
			return ""
		}
		return "they need systemd, and this computer doesn't use it. Use a cron job that runs droptrace update --yes."
	}
	return "DropTrace was installed with " + w.by + ", which has to do the updating."
}

// What's shown ------------------------------------------------------------------

// AutoText says in a line or two what automatic updates are doing, for
// Settings and `status`: what's next, what they wait for, and how the last
// one ended. now is in the logs' time zone.
func AutoText(set config.AutoUpdate, st *AutoState, running string, now time.Time) string {
	if !set.On() {
		return "Automatic updates are off."
	}
	at := func(t time.Time) string { return t.In(now.Location()).Format("Mon 2 Jan 15:04") }
	s := *st
	s.Releases, s.Failed = append([]AutoRelease(nil), st.Releases...), map[string]string{}
	for v, why := range st.Failed {
		s.Failed[v] = why
	}
	s.Ready(set, running, now)
	p := PlanAuto(set, &s, running, Formats(), ThisPlatform(), now)
	var out []string
	kind := "update"
	if p.Security {
		kind = "security update"
	}
	switch {
	case st.Pending != nil:
		out = append(out, "Installing DropTrace "+st.Pending.Version+".")
	case p.Pick != nil && p.Now && st.Waiting != "":
		out = append(out, fmt.Sprintf("The %s to %s is waiting: %s.", kind, p.Pick.Version, st.Waiting))
	case p.Pick != nil && p.Now:
		out = append(out, fmt.Sprintf("The %s to %s is installed within the hour.", kind, p.Pick.Version))
	case p.Pick != nil:
		out = append(out, fmt.Sprintf("The %s to %s is installed on %s or soon after.", kind, p.Pick.Version, at(p.Due)))
	case st.Asked == 0 && st.AskErr == "":
		out = append(out, "The first check for a release is within the hour.")
	default:
		out = append(out, "There's no update to install.")
	}
	if p.Held != nil {
		out = append(out, fmt.Sprintf("%s is held back: %s.", p.Held.Version, p.HeldWhy))
	}
	if st.AskErr != "" {
		out = append(out, "The last check didn't work: "+st.AskErr+".")
	} else if st.Asked > 0 {
		next := time.Unix(st.Asked, 0).Add(AutoAskEvery)
		if next.Before(now) {
			next = now
		}
		out = append(out, "Last check "+at(time.Unix(st.Asked, 0))+"; the next is after "+at(next)+".")
	}
	if l := st.Last; l != nil {
		if l.Failed == "" {
			out = append(out, fmt.Sprintf("%s was installed on %s.", l.Version, at(time.Unix(l.At, 0))))
		} else {
			out = append(out, fmt.Sprintf("%s failed to install on %s; it isn't tried again by itself.", l.Version, at(time.Unix(l.At, 0))))
		}
	}
	return strings.Join(out, " ")
}
