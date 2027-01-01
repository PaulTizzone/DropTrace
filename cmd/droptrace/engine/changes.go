// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	releases "github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// Settings and version changes (#48). Each time the monitor starts it
// compares the settings and version it runs with to the last run's, kept in
// .settings.json beside the logs, and writes what changed to the system log:
//
//	SETTINGS CHANGED since the last start (saved from the desktop app's Settings page by paul at 2026-12-11 14:04):
//	  KEEP_DAYS: 30 → 60
//	  WEBHOOK_URL: changed (a secret: not shown)
//	UPDATED DropTrace v0.5.0-beta → v0.5.1-beta (from the desktop app's Install update by paul at 2026-12-11 09:58)
//
// An update leaves a note of the version it's installing just before its
// installer runs (config.NoteUpdate), so the next start also tells a
// reinstall (REINSTALLED) and an update that didn't install (UPDATE FAILED:
// DropTrace started again on the old version). The steps before that are
// logged as they happen (UpdateStepped).
//
// So every way settings change is caught: the desktop app, `set`, the files
// edited by hand or replaced from the Configurator, and Docker's environment.
// How and by whom come from the change notes the elevated commands leave
// beside droptrace.conf (config/changes.go); a change with no note says so.
// A secret's value is never written, here or in .settings.json: only whether
// it's set, and whether secrets.conf changed.

// settingsRecord is .settings.json: the last run's settings and version.
type settingsRecord struct {
	Format      int               `json:"format"` // config.StateFormat
	Version     string            `json:"version"`
	Started     int64             `json:"started"`                // when that run started (Unix)
	Settings    map[string]string `json:"settings"`               // every setting but the secrets, as it ran
	Secrets     map[string]bool   `json:"secrets"`                // each secret: set or not
	SecretsFile *fileStamp        `json:"secrets_file,omitempty"` // secrets.conf's size and time, to tell it changed
}

type fileStamp struct {
	Size int64 `json:"size"`
	Mod  int64 `json:"mod"` // Unix nanoseconds
}

// recordSettings is what this run's .settings.json says.
func recordSettings(cfg *config.Config, now time.Time) settingsRecord {
	r := settingsRecord{Format: config.StateFormat, Version: about.Version, Started: now.Unix(), Settings: map[string]string{}, Secrets: map[string]bool{}}
	for k, v := range cfg.Raw {
		if config.IsSecretKey(k) {
			r.Secrets[k] = strings.TrimSpace(v) != ""
		} else {
			r.Settings[k] = v
		}
	}
	if cfg.Path != "" {
		if p := config.ConfigPaths(cfg.Path)[config.FileSecrets]; p != "" {
			if fi, err := os.Stat(p); err == nil {
				r.SecretsFile = &fileStamp{Size: fi.Size(), Mod: fi.ModTime().UnixNano()}
			}
		}
	}
	return r
}

func readSettingsRecord(logDir string) (*settingsRecord, error) {
	p := filepath.Join(logDir, config.SettingsRecordFile)
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var r settingsRecord
	if json.Unmarshal(b, &r) != nil {
		return nil, fmt.Errorf("%s can't be read", p)
	}
	if err := config.StateFormatError(p, r.Format); err != nil {
		return nil, err
	}
	return &r, nil
}

// logChanges writes what changed since the last run to the system log, then
// keeps this run's settings for the next. The first run has nothing to
// compare with, and says nothing.
func (m *Monitor) logChanges(now time.Time) {
	cur := recordSettings(m.Cfg, now)
	prev, recErr := readSettingsRecord(m.Cfg.LogDir)
	if recErr != nil {
		m.Systemf(now, "WARNING settings and version changes since the last start can't be told: %v", recErr)
	}
	var all, notes []config.ChangeNote
	if m.Cfg.Path != "" {
		var err error
		if all, err = config.ReadChangeNotes(m.Cfg.Path); err != nil {
			m.Systemf(now, "WARNING how the settings were changed can't be told: %v", err)
		}
	}
	movedFrom := ""
	if prev == nil && recErr == nil {
		prev, movedFrom = movedRecord(all, m.Cfg.LogDir)
	}
	if prev != nil {
		for _, n := range all {
			if n.At >= prev.Started { // since the last run started
				notes = append(notes, n)
			}
		}
		lines := changeLines(prev, &cur, notes)
		for _, line := range lines {
			m.Systemf(now, "%s", line)
		}
		if cond, text := autoUpdateEnded(prev.Version, cur.Version, lastUpdate(notes)); cond != "" {
			m.signal(now, config.WatchSystem, cond, false, true, text)
		}
		if movedFrom != "" {
			// The folder the logs moved from says where they went, and its
			// record goes: it's this folder's now.
			old := &logstore.Store{Dir: movedFrom}
			for _, line := range lines {
				old.System(now, line)
			}
			old.Close()
			os.Remove(filepath.Join(movedFrom, config.SettingsRecordFile))
		}
	}
	b, _ := json.MarshalIndent(cur, "", "  ")
	if err := platform.WriteNewThenReplace(filepath.Join(m.Cfg.LogDir, config.SettingsRecordFile), append(b, '\n'), 0o640); err != nil {
		m.Systemf(now, "WARNING couldn't keep this run's settings to compare with the next: %v", err)
	}
}

// movedRecord finds the last run's settings when this log folder has none
// because LOG_DIR moved (#88): in the folder a save moved it from, newest
// first (it may have moved more than once before this start). It returns the
// record and its folder, or nil.
func movedRecord(notes []config.ChangeNote, logDir string) (*settingsRecord, string) {
	for i := len(notes) - 1; i >= 0; i-- {
		was := notes[i].LogDirWas
		if was == "" || filepath.Clean(was) == filepath.Clean(logDir) {
			continue
		}
		if r, err := readSettingsRecord(was); err == nil && r != nil && r.Started <= notes[i].At {
			return r, was
		}
	}
	return nil, ""
}

// changeLines are the system log's lines for what changed between two runs.
func changeLines(prev, cur *settingsRecord, notes []config.ChangeNote) []string {
	var out []string
	if diffs, keys := settingsDiff(prev, cur, notes); len(diffs) > 0 {
		out = append(out, "SETTINGS CHANGED since the last start ("+howSaved(notes, keys, prev, cur)+"):\n"+human.Indent(strings.Join(diffs, "\n")))
	}
	// Automatic updates that failed with no service left running to be told:
	// more than one, when the next release failed too.
	for _, n := range notes {
		if n.How == config.ChangeUpdate && n.Failed != "" && !n.Reported {
			out = append(out, fmt.Sprintf("UPDATE FAILED DropTrace %s → %s (%s): %s", n.Version, n.To, describeNote(n, updateHow(n)), UpdateFailReasons[n.Failed]))
		}
	}
	up := lastUpdate(notes)
	switch {
	case prev.Version == "":
	case prev.Version != cur.Version:
		line := fmt.Sprintf("UPDATED DropTrace %s → %s", prev.Version, cur.Version)
		if releases.NewerVersion(prev.Version, cur.Version) {
			line += ", an earlier version"
		}
		if how := howInstalled(notes); how != "" {
			line += " (" + how + ")"
		}
		out = append(out, line)
	case up == nil:
	case up.To == cur.Version:
		out = append(out, fmt.Sprintf("REINSTALLED DropTrace %s (%s)", cur.Version, describeNote(*up, updateHow(*up))))
	case !up.Reported && up.Failed == "":
		out = append(out, fmt.Sprintf("UPDATE FAILED DropTrace %s → %s (%s): DropTrace started again on %s", up.Version, up.To, describeNote(*up, updateHow(*up)), cur.Version))
	}
	return out
}

// autoUpdateEnded is the event for an automatic update (#148) that ended
// with this start: installed, or failed with the service started again on
// the old version. "" for none, and for one that's been told already.
func autoUpdateEnded(was, is string, up *config.ChangeNote) (cond, text string) {
	switch {
	case up == nil || up.From != config.UpdateFromAuto || up.Reported || up.Failed != "":
	case was != is && up.To == is:
		return config.CondUpdateInstalled, "DropTrace was updated from " + was + " to " + is + " by itself (UPDATE_AUTO)"
	case was == is && up.To != is:
		return config.CondUpdateFailed, UpdateFailedText(up.Version, up.To, "installer")
	}
	return "", ""
}

// lastUpdate is the newest note an update left before its installer ran
// (one naming the version it installs), or nil.
func lastUpdate(notes []config.ChangeNote) *config.ChangeNote {
	for i := len(notes) - 1; i >= 0; i-- {
		if notes[i].How == config.ChangeUpdate && notes[i].To != "" {
			return &notes[i]
		}
	}
	return nil
}

// updateHow words where an update ran.
func updateHow(n config.ChangeNote) string {
	switch n.From {
	case config.UpdateFromApp:
		return "from the desktop app's Install update"
	case config.UpdateFromCommand:
		return "from the command line (droptrace update)"
	case config.UpdateFromAuto:
		return "automatically"
	}
	return changeHow[config.ChangeUpdate]
}

// settingsDiff lists each setting that changed, and the keys it covers.
func settingsDiff(prev, cur *settingsRecord, notes []config.ChangeNote) (diffs, keys []string) {
	all := map[string]bool{}
	for k := range prev.Settings {
		all[k] = true
	}
	for k := range cur.Settings {
		all[k] = true
	}
	for _, k := range human.SortedKeys(all) {
		was, hadIt := prev.Settings[k]
		now, hasIt := cur.Settings[k]
		switch {
		case !hadIt && cameOrWent(k, prev, cur):
			diffs = append(diffs, fmt.Sprintf("%s: %s (new in this version)", k, showValue(now)))
		case !hadIt:
			diffs = append(diffs, fmt.Sprintf("%s: set to %s", k, showValue(now)))
		case !hasIt && cameOrWent(k, prev, cur):
			diffs = append(diffs, fmt.Sprintf("%s: was %s (no longer a setting)", k, showValue(was)))
		case !hasIt:
			diffs = append(diffs, fmt.Sprintf("%s: removed (was %s)", k, showValue(was)))
		case was != now:
			diffs = append(diffs, fmt.Sprintf("%s: %s → %s", k, showValue(was), showValue(now)))
		default:
			continue
		}
		keys = append(keys, k)
	}
	noted := map[string]bool{}
	for _, n := range notes {
		for _, k := range n.Keys {
			noted[k] = true
		}
	}
	fileChanged := prev.SecretsFile != nil && cur.SecretsFile != nil && *prev.SecretsFile != *cur.SecretsFile
	secretsUnnamed := false
	secrets := map[string]bool{}
	for k := range prev.Secrets {
		secrets[k] = true
	}
	for k := range cur.Secrets {
		secrets[k] = true
	}
	for _, k := range human.SortedKeys(secrets) {
		was, now := prev.Secrets[k], cur.Secrets[k]
		switch {
		case !was && now:
			diffs = append(diffs, k+": set (a secret: not shown)")
		case was && !now:
			diffs = append(diffs, k+": cleared")
		case was && now && fileChanged && noted[k]:
			diffs = append(diffs, k+": changed (a secret: not shown)")
		case was && now && fileChanged:
			secretsUnnamed = true
			continue
		default:
			continue
		}
		keys = append(keys, k)
	}
	// A removed setting's line taken out (#107) changes nothing that runs, so
	// only the save's note says so.
	for _, k := range human.SortedKeys(noted) {
		if _, still := cur.Settings[k]; config.IsRemovedKey(k) && !still {
			diffs = append(diffs, k+": its line was taken out (no longer a setting)")
			keys = append(keys, k)
		}
	}
	if secretsUnnamed && !anyNoted(noted, cur.Secrets) {
		diffs = append(diffs, config.FileSecrets+" changed (its values aren't shown)")
		keys = append(keys, config.FileSecrets)
	}
	return diffs, keys
}

// cameOrWent says whether a setting only one of the two runs has came or
// went with DropTrace's version, rather than being set or removed (#190):
// alert channels' settings and event rules of the user's own are only
// recorded while they're set.
func cameOrWent(k string, prev, cur *settingsRecord) bool {
	if prev.Version == "" || prev.Version == cur.Version {
		return false
	}
	_, had := prev.Settings[k]
	_, has := cur.Settings[k]
	switch {
	case has && !had:
		return config.AlwaysHasValue(k)
	case had && !has:
		return !config.IsKnownKey(k)
	}
	return false
}

func anyNoted(noted map[string]bool, secrets map[string]bool) bool {
	for k := range secrets {
		if noted[k] {
			return true
		}
	}
	return false
}

// showValue writes a setting's value: as it is, in quotes when it has
// spaces, and "(empty)" when it's empty.
func showValue(v string) string {
	switch {
	case v == "":
		return "(empty)"
	case strings.ContainsAny(v, " \t,"):
		return `"` + v + `"`
	}
	return v
}

// changeHow words a note's How.
var changeHow = map[string]string{
	config.ChangeSettings: "saved from the desktop app's Settings page",
	config.ChangeCommand:  "saved from the command line",
	config.ChangeInstall:  "saved by the installer",
	config.ChangeUpdate:   "installed by DropTrace's updater",
	config.ChangeWeb:      "saved from the web page",
}

func describeNote(n config.ChangeNote, how string) string {
	s := how
	if n.By != "" {
		s += " by " + n.By
	}
	return s + " at " + time.Unix(n.At, 0).Format("2006-01-02 15:04")
}

// howSaved says how the changed keys were saved: each note that names one,
// the version change for settings new in this version or no longer settings,
// and whether some changed with no note (by hand, the Configurator's files or
// the environment).
func howSaved(notes []config.ChangeNote, keys []string, prev, cur *settingsRecord) string {
	covered := map[string]bool{}
	var parts []string
	byVersion := false
	for _, k := range keys {
		if cameOrWent(k, prev, cur) {
			covered[k], byVersion = true, true
		}
	}
	if byVersion {
		parts = append(parts, "DropTrace's version changed: "+prev.Version+" → "+cur.Version)
	}
	for _, n := range notes {
		if n.How == config.ChangeUpdate {
			continue
		}
		hit := false
		for _, k := range n.Keys {
			for _, c := range keys {
				if k == c || (c == config.FileSecrets && config.IsSecretKey(k)) {
					covered[c], hit = true, true
				}
			}
		}
		if hit {
			parts = append(parts, describeNote(n, changeHow[n.How]))
		}
	}
	unnoted := false
	for _, k := range keys {
		if !covered[k] {
			unnoted = true
		}
	}
	if unnoted {
		parts = append(parts, "not saved through DropTrace: the config files were edited or replaced (the Configurator's files), or the environment changed")
	}
	return strings.Join(parts, "; ")
}

// howInstalled says how the new version was installed: the update's own
// note (the desktop app's Install update or `droptrace update`), else any
// other note an update left, or else the installer, from the latest note.
func howInstalled(notes []config.ChangeNote) string {
	if up := lastUpdate(notes); up != nil {
		return describeNote(*up, updateHow(*up))
	}
	var last *config.ChangeNote
	for i := range notes {
		n := &notes[i]
		if n.How == config.ChangeUpdate {
			return describeNote(*n, changeHow[n.How])
		}
		if n.How == config.ChangeInstall {
			last = n
		}
	}
	if last != nil {
		return describeNote(*last, "installed by the installer")
	}
	return ""
}
