// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// FileValues reads the config files' settings (not the environment): all
// three files together.
func FileValues(path string) (vals map[string]string, exists bool, warnings []string) {
	set, err := ReadConfigSet(path)
	if err != nil {
		return map[string]string{}, false, []string{err.Error()}
	}
	return set.All, set.Exists(FileCore), set.Warnings
}

// SettingsChanges lists the keys whose new value differs from what's in
// effect now (the file's value, or the default when the file doesn't say).
// The page sends a secret only when one is typed in (or "" to remove it);
// when secrets.conf can't be read here (hidden), any secret sent is a change.
func SettingsChanges(file, values map[string]string, hidden bool) map[string]string {
	ch := map[string]string{}
	for k, v := range values {
		if !IsKnownKey(k) {
			continue
		}
		v = oneLine(v)
		cur, inFile := file[k]
		if !inFile {
			cur = SettingDefault(k)
		}
		if v != cur || (hidden && IsSecretKey(k)) {
			ch[k] = v
		}
	}
	return ch
}

// PendingSettings is what saving the page's values would change, and the
// values to check them with. When secrets.conf can't be read (the desktop app
// as a normal user), a password is assumed to be there while WEB_USER is set;
// the elevated save checks again with the real values.
func PendingSettings(path string, values map[string]string) (changes, check map[string]string) {
	set, err := ReadConfigSet(path)
	cur := map[string]string{}
	hidden := false
	if err == nil {
		cur, hidden = set.All, set.SecretsHidden
	}
	changes = SettingsChanges(cur, values, hidden)
	if values[ClearRemovedKey] == "1" && err == nil && len(set.Removed()) > 0 {
		changes[ClearRemovedKey] = "1"
	}
	check = MergeValues(cur, changes)
	delete(check, ClearRemovedKey)
	if _, given := changes["WEB_PASSWORD_HASH"]; hidden && !given && strings.TrimSpace(check["WEB_USER"]) != "" {
		check["WEB_PASSWORD_HASH"] = hiddenValue
	}
	return changes, check
}

func MergeValues(file, changes map[string]string) map[string]string {
	m := map[string]string{}
	for k, v := range file {
		m[k] = v
	}
	for k, v := range changes {
		m[k] = v
	}
	return m
}

// ErrorsByKey turns "KEY: message" lines into a map for the form.
func ErrorsByKey(err error) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(err.Error(), "\n") {
		k, msg, ok := strings.Cut(line, ": ")
		if !ok || !IsKnownKey(k) {
			out["_"] = strings.TrimSpace(out["_"] + " " + line)
			continue
		}
		if out[k] != "" {
			out[k] += "; " + msg
		} else {
			out[k] = msg
		}
	}
	return out
}

// ApplySettings is what the elevated helper (and `set`) does: check the
// changes, write them into the config files (keeping everything else), and
// create a missing events.conf or report.conf only if a change goes there.
func ApplySettings(path string, changes map[string]string) error {
	return SaveConfigSet(path, changes, false)
}

// ApplySettingsNoted is ApplySettings, then a change note (changes.go) saying
// how and by whom, which the monitor reads when it next starts.
func ApplySettingsNoted(path string, changes map[string]string, how string) error {
	return ApplySettingsNotedBy(path, changes, how, platform.ChangedBy())
}

// ApplySettingsNotedBy is ApplySettingsNoted, naming who in by: the web
// page's sign-in and address (#80), which the helper can't see for itself.
func ApplySettingsNotedBy(path string, changes map[string]string, how, by string) error {
	logDirWas := ""
	if _, ok := changes["LOG_DIR"]; ok {
		if cfg, _, err := LoadConfig(path); err == nil && cfg != nil {
			logDirWas = cfg.LogDir
		}
	}
	var removedWas []string
	if _, ok := changes[ClearRemovedKey]; ok {
		removedWas = RemovedSettings(path)
	}
	if err := ApplySettings(path, changes); err != nil {
		return err
	}
	if logDirWas != "" {
		if cfg, _, err := LoadConfig(path); err != nil || cfg == nil || filepath.Clean(cfg.LogDir) == filepath.Clean(logDirWas) {
			logDirWas = "" // it didn't move
		}
	}
	NoteChange(path, ChangeNote{At: time.Now().Unix(), How: how, By: by, Keys: ChangeNames(changes, removedWas), Version: about.Version, LogDirWas: logDirWas})
	return nil
}

// ChangeNames are the names a save changes, sorted: the password as its
// hash, and ClearRemovedKey as the removed settings whose lines it takes out
// (removed: RemovedSettings before the save).
func ChangeNames(changes map[string]string, removed []string) []string {
	var keys []string
	for k := range changes {
		switch k {
		case PlainPasswordKey:
			k = "WEB_PASSWORD_HASH" // saved as its hash
		case ClearRemovedKey:
			keys = append(keys, removed...) // the lines taken out
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// SaveConfigSet writes changes into droptrace.conf and the files beside it.
// With create, missing files are written from the defaults even with nothing
// to change in them (install). With changes, the whole result is checked
// first, and nothing is written if it has problems.
func SaveConfigSet(main string, changes map[string]string, create bool) error {
	// A file in another format is refused, never written (formats.go).
	set, err := ReadConfigSet(main)
	if err != nil {
		return err
	}
	// A secret found in a file anyone can read moves to secrets.conf with
	// any save (or install).
	for k := range changes {
		if !validKeyName(k) {
			return settingsError{fmt.Errorf("%q isn't a setting name (letters, numbers and _ only)", k)}
		}
	}
	changes = MergeValues(nil, changes)
	for _, name := range ConfigFileNames {
		for k, v := range set.Vals[name] {
			if _, given := changes[k]; name != FileSecrets && IsSecretKey(k) && !given {
				changes[k] = v
			}
		}
	}
	// A password given in the clear is saved as its hash (password.go).
	_, clearRemoved := changes[ClearRemovedKey]
	delete(changes, ClearRemovedKey)
	pw, dropPlain := changes[PlainPasswordKey]
	if dropPlain {
		delete(changes, PlainPasswordKey)
		if strings.TrimSpace(pw) == "" {
			changes["WEB_PASSWORD_HASH"] = ""
		} else {
			h, err := HashPassword(pw)
			if err != nil {
				return err
			}
			changes["WEB_PASSWORD_HASH"] = h
		}
	}
	all := MergeValues(set.All, changes)
	for k, v := range all {
		if removable(k, v) {
			delete(all, k)
		}
	}
	if len(changes) > 0 {
		_, err := BuildConfig(all, false)
		if err != nil {
			return settingsError{err}
		}
	}
	// Which file each change goes to.
	// A key is changed in every file it's in (so whichever one wins when
	// reading has the new value), or else added to its home file.
	per := map[string]map[string]string{}
	add := func(f, k, v string) {
		if per[f] == nil {
			per[f] = map[string]string{}
		}
		per[f][k] = v
	}
	for k, v := range changes {
		if IsSecretKey(k) {
			// Secrets always go to secrets.conf, and leave any other file.
			add(FileSecrets, k, v)
			for _, name := range ConfigFileNames {
				if _, ok := set.Vals[name][k]; ok && name != FileSecrets {
					add(name, k, dropKey)
				}
			}
			continue
		}
		found := false
		for _, name := range ConfigFileNames {
			if _, ok := set.Vals[name][k]; ok {
				add(name, k, v)
				found = true
			}
		}
		if !found {
			add(KeyFile(k), k, v)
		}
	}
	if dropPlain { // and any old line with it in the clear goes
		for _, name := range ConfigFileNames {
			if hasKeyLine(set.Text[name], PlainPasswordKey) {
				add(name, PlainPasswordKey, dropKey)
			}
		}
	}
	if clearRemoved { // the removed settings' lines go (#107)
		for _, name := range ConfigFileNames {
			for _, k := range removedIn(set.Text[name]) {
				add(name, k, dropKey)
			}
		}
	}
	type write struct{ path, text string }
	var writes []write
	if set.SecretsHidden {
		return fmt.Errorf("can't read %s: saving needs an administrator", set.Paths[FileSecrets])
	}
	for _, f := range ConfigFileNames {
		ch := per[f]
		text, exists := set.Text[f]
		if !exists && !create && len(ch) == 0 {
			continue
		}
		if exists && len(ch) == 0 {
			continue
		}
		if !exists {
			text = DefaultConfigText(f, nil)
		}
		text = updateConfigText(text, ch)
		if clearRemoved {
			text = dropRemovedHelp(text)
		}
		writes = append(writes, write{set.Paths[f], text})
	}
	for _, w := range writes {
		if err := writeConfigFile(w.path, w.text); err != nil {
			return err
		}
	}
	return nil
}

// settingsError is a save refused because the settings have problems (not
// because writing failed): apply-config's exit code tells the two apart.
type settingsError struct{ error }

func (e settingsError) Unwrap() error { return e.error }

func IsInvalidSettings(err error) bool {
	var e settingsError
	return errors.As(err, &e)
}

// validKeyName is a name a setting can have in a file: a letter, then
// letters, numbers and _. Anything else (a space, a newline, "=") could
// write a second setting into the file without it being checked.
func validKeyName(k string) bool {
	if k == "" || !(k[0] >= 'A' && k[0] <= 'Z' || k[0] >= 'a' && k[0] <= 'z') {
		return false
	}
	for _, c := range k {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// SetArgs turns `set`'s arguments into changes. "--stdin" (or "-") also reads
// KEY=value lines from standard input (blank lines and # comments skipped), so
// secrets like WEB_PASSWORD needn't go on a command line, which other programs
// and EDR process logs can see. A secret given on the command line still
// works, with a warning on stderr.
func SetArgs(opts []string, stdin io.Reader, stderr io.Writer) (map[string]string, error) {
	changes := map[string]string{}
	add := func(o string, fromCmdLine bool) error {
		k, v, ok := strings.Cut(o, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !ok || !IsKnownKey(k) {
			return fmt.Errorf("%q isn't KEY=value with a known setting (see default-config)", strings.TrimSpace(strings.SplitN(o, "=", 2)[0])+"=…")
		}
		if fromCmdLine && IsSecretKey(k) && strings.TrimSpace(v) != "" {
			fmt.Fprintf(stderr, "Note: %s on the command line can be seen by other programs and process logs; next time pipe it in with `set --stdin`.\n", k)
		}
		changes[k] = strings.TrimSpace(v)
		return nil
	}
	for _, o := range opts {
		if o == "--clear-removed" {
			changes[ClearRemovedKey] = "1"
			continue
		}
		if o == "--stdin" || o == "-" {
			b, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
			if err != nil {
				return nil, fmt.Errorf("reading standard input: %v", err)
			}
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				if err := add(line, false); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := add(o, true); err != nil {
			return nil, err
		}
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("usage: set KEY=value [KEY=value ...] [--stdin]")
	}
	return changes, nil
}
