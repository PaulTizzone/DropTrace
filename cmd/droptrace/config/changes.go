// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

// Change notes (#48). What saves settings or installs DropTrace as root or an
// administrator (apply-config, `set`, the installers, the Windows app's
// Install update) leaves a note beside droptrace.conf: how, by whom, and which
// settings, never a value. The monitor reads them when it next starts, to say
// in the system log how the changes it finds were made (engine/changes.go).
// The notes stay in the config folder, which those commands already own, so
// nothing elevated writes into a log folder the service's user owns (#30).

// ChangesFile is the change notes, beside droptrace.conf.
const ChangesFile = ".changes.json"

// maxChangeNotes is how many notes are kept, newest last.
const maxChangeNotes = 20

// How a change was made: the note's How.
const (
	ChangeSettings = "settings" // the desktop app's Settings page
	ChangeCommand  = "command"  // `droptrace set` or `droptrace web-password`
	ChangeInstall  = "install"  // the install script, `droptrace install` or the MSI
	ChangeUpdate   = "update"   // the desktop app's Install update or `droptrace update`
	ChangeWeb      = "web"      // the web page's Settings, saved by the root helper (#80)
)

// Where an update ran: a ChangeUpdate note's From.
const (
	UpdateFromApp     = "app"     // the desktop app's Install update
	UpdateFromCommand = "command" // `droptrace update`
	UpdateFromAuto    = "auto"    // automatic updates (#148)
)

// ChangeNote is one save or install.
type ChangeNote struct {
	At      int64    `json:"at"`             // when (Unix)
	How     string   `json:"how"`            // ChangeSettings, ChangeCommand, ChangeInstall, ChangeUpdate or ChangeWeb
	By      string   `json:"by,omitempty"`   // the account that did it, when known
	Keys    []string `json:"keys,omitempty"` // the settings saved (names only)
	Version string   `json:"version"`        // the DropTrace version that wrote the note

	// A save that moved the log folder (LOG_DIR): the folder before, where
	// the last run's settings were kept, so the monitor can still tell what
	// changed, and say so in both folders' system logs (engine/changes.go).
	LogDirWas string `json:"log_dir_was,omitempty"`

	// An update's own note, left just before the installer runs:
	From     string `json:"from,omitempty"`     // UpdateFromApp, UpdateFromCommand or UpdateFromAuto
	To       string `json:"to,omitempty"`       // the version being installed
	Reported bool   `json:"reported,omitempty"` // its failure is already in the system log
	Failed   string `json:"failed,omitempty"`   // an automatic update that failed with nothing running to log it: a key of the engine's UpdateFailReasons
}

type changesState struct {
	Format int          `json:"format"` // StateFormat
	Notes  []ChangeNote `json:"notes"`
}

// ReadChangeNotes is the notes beside cfgPath, oldest first. Notes in another
// format are refused (none, with the reason).
func ReadChangeNotes(cfgPath string) ([]ChangeNote, error) {
	p := filepath.Join(filepath.Dir(cfgPath), ChangesFile)
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var st changesState
	if json.Unmarshal(b, &st) != nil {
		return nil, nil // damaged: the next note replaces it
	}
	if err := StateFormatError(p, st.Format); err != nil {
		return nil, err
	}
	return st.Notes, nil
}

// NoteChange adds a note beside cfgPath, keeping the newest maxChangeNotes.
// It's best-effort: a save that worked isn't undone because the note failed.
func NoteChange(cfgPath string, n ChangeNote) error {
	notes, err := ReadChangeNotes(cfgPath)
	if err != nil {
		notes = nil // another format: start again
	}
	keys := append([]string(nil), n.Keys...)
	sort.Strings(keys)
	n.Keys = keys
	notes = append(notes, n)
	if len(notes) > maxChangeNotes {
		notes = notes[len(notes)-maxChangeNotes:]
	}
	b, _ := json.MarshalIndent(changesState{Format: StateFormat, Notes: notes}, "", "  ")
	return writeConfigFile(filepath.Join(filepath.Dir(cfgPath), ChangesFile), string(b)+"\n")
}

// NoteInstall notes an install or update of the program, with the settings
// it saved (names only).
func NoteInstall(cfgPath, how string, changes map[string]string, by string) {
	var keys []string
	for k := range changes {
		keys = append(keys, k)
	}
	NoteChange(cfgPath, ChangeNote{At: time.Now().Unix(), How: how, By: by, Keys: keys, Version: about.Version})
}

// NoteUpdate notes an update about to install version to, from the desktop
// app or the command line, so the monitor can say at its next start whether
// it was installed. It returns the note's time, for MarkUpdateReported.
func NoteUpdate(cfgPath, from, to, by string) int64 {
	at := time.Now().Unix()
	NoteChange(cfgPath, ChangeNote{At: at, How: ChangeUpdate, By: by, Version: about.Version, From: from, To: to})
	return at
}

// MarkUpdateReported marks the update noted at at as already logged as
// failed, so the next start doesn't say so again.
func MarkUpdateReported(cfgPath string, at int64) error {
	return markUpdate(cfgPath, at, func(n *ChangeNote) { n.Reported = true })
}

// MarkUpdateFailed marks the update noted at at as failed, for the next
// start to log: the service wasn't running to be told.
func MarkUpdateFailed(cfgPath string, at int64, reason string) error {
	return markUpdate(cfgPath, at, func(n *ChangeNote) { n.Failed = reason })
}

func markUpdate(cfgPath string, at int64, mark func(*ChangeNote)) error {
	notes, err := ReadChangeNotes(cfgPath)
	if err != nil {
		return err
	}
	for i := range notes {
		if notes[i].At == at && notes[i].How == ChangeUpdate && notes[i].To != "" {
			mark(&notes[i])
		}
	}
	b, _ := json.MarshalIndent(changesState{Format: StateFormat, Notes: notes}, "", "  ")
	return writeConfigFile(filepath.Join(filepath.Dir(cfgPath), ChangesFile), string(b)+"\n")
}
