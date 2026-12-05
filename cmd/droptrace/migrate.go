package main

// Upgrading what older versions left on disk (docs/updating.md).
//
// Three things carry a format number, so a newer DropTrace can tell what an
// older one wrote and bring it up to date:
//
//   - the config files: a CONFIG_VERSION line (none = 0, as ALPHA-v0.1.0
//     wrote them). Old files are always readable; they're rewritten in the
//     current format by install, the MSI, `set`, the Settings page and the
//     service's start when it may write them. A file from a newer version is
//     read, but never written.
//   - the state files beside the logs (baseline.json, speedtests.json,
//     .state.json): a "format" field.
//   - the install itself (service account, groups, folder permissions): a
//     number in <config root>/layout, brought up to date by install, the MSI
//     and desktop-install.
//
// Logs are never rewritten: they're the evidence. Their MONITOR STARTED line
// says which log format a day was written in instead (docs/log-format.md).
//
// Every change to any of these formats bumps the number, adds a step below
// with a test (migrate_test.go), and goes in docs/updating.md.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// configVersion is the format of the config files this build writes.
	configVersion = 1
	versionKey    = "CONFIG_VERSION"
	// stateFormat is the format of the JSON files beside the logs.
	stateFormat = 1
	// logFormat is the format of the log files (docs/log-format.md); days
	// without "log format N" in their MONITOR STARTED line are format 1.
	logFormat = 2
	// layoutVersion is how the install is laid out (service account, groups,
	// permissions); see upgradeLayout.
	layoutVersion  = 1
	layoutFileName = "layout"
)

// versionComment goes above the CONFIG_VERSION line.
const versionComment = "# The format of this file, so a newer DropTrace can upgrade it. DropTrace\n# keeps it up to date: don't change it."

// fileFormat is a config file's CONFIG_VERSION: 0 when there's none (before
// formats were numbered), -1 when it isn't a number.
func fileFormat(text string) int {
	for _, l := range strings.Split(text, "\n") {
		k, v, ok := parseConfigLine(l)
		if ok && k == versionKey {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return -1
			}
			return n
		}
	}
	return 0
}

// withFormat sets a config file's CONFIG_VERSION, adding the line (and its
// comment) after the file's opening comments when it isn't there.
func withFormat(text string, n int) string {
	if hasVersionLine(text) {
		return updateConfigText(text, map[string]string{versionKey: strconv.Itoa(n)})
	}
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	at := 0
	for at < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[at]), "#") {
		at++
	}
	add := strings.Split(versionComment, "\n")
	add = append(add, versionKey+"=\""+strconv.Itoa(n)+"\"")
	if at > 0 {
		add = append([]string{""}, add...) // a blank line after the header
	}
	if at < len(lines) && strings.TrimSpace(lines[at]) != "" {
		add = append(add, "")
	}
	out := append(append(append([]string{}, lines[:at]...), add...), lines[at:]...)
	return strings.ReplaceAll(strings.Join(out, "\n"), "\n", nl)
}

func hasVersionLine(text string) bool { return hasKeyLine(text, versionKey) }

// hasKeyLine says whether a config file's text sets key.
func hasKeyLine(text, key string) bool {
	for _, l := range strings.Split(text, "\n") {
		if k, _, ok := parseConfigLine(l); ok && k == key {
			return true
		}
	}
	return false
}

// configStep upgrades one config file's text from format n to n+1. It returns
// the new text and, for the person running the upgrade, what changed.
type configStep func(file, text string) (string, []string, error)

// configSteps[n] upgrades format n to n+1, file by file. (A change that moves
// settings between files is done in upgradeConfigSet, like 0 -> 1's password.)
var configSteps = []configStep{
	// 0 -> 1 (ALPHA-v0.1.0): the CONFIG_VERSION line; the password above.
	func(file, text string) (string, []string, error) { return text, nil, nil },
}

// newerConfigError says a config file was written by a newer DropTrace.
func newerConfigError(path string, n int) error {
	return fmt.Errorf("%s was written by a newer DropTrace (config format %d; this version knows up to %d), so it isn't changed. Install that version again, or the newer settings could be lost", path, n, configVersion)
}

// checkConfigFormats finds config files this version mustn't write.
func checkConfigFormats(set *configSet) error {
	for _, f := range configFileNames {
		text, ok := set.Text[f]
		if !ok {
			continue
		}
		switch n := fileFormat(text); {
		case n < 0:
			return fmt.Errorf("%s: %s isn't a number", set.Paths[f], versionKey)
		case n > configVersion:
			return newerConfigError(set.Paths[f], n)
		}
	}
	return nil
}

// upgradeConfigSet brings one profile's config files (droptrace.conf and the
// files beside it) to the current format. Each old file is kept as
// <file>.v<N>.bak first, except secrets.conf, whose old copy may hold a
// password in the clear. It returns what it did, for the person upgrading.
func upgradeConfigSet(main string) ([]string, error) {
	set, err := readConfigSet(main)
	if err != nil {
		return nil, err
	}
	if err := checkConfigFormats(set); err != nil {
		return nil, err
	}
	var notes []string
	// 0 -> 1: the web page's password was kept in the clear (WEB_PASSWORD,
	// in any file); now only its hash is, in secrets.conf.
	plain, hasHash := "", set.All["WEB_PASSWORD_HASH"] != ""
	for _, f := range configFileNames {
		if text, ok := set.Text[f]; ok && fileFormat(text) == 0 {
			if v, ok := set.Vals[f][plainPasswordKey]; ok {
				plain = v
			}
		}
	}
	newHash := ""
	if plain != "" && !hasHash && !set.SecretsHidden {
		h, err := hashPassword(plain)
		if err != nil {
			return nil, err
		}
		newHash = h
		notes = append(notes, "The web page's password is now kept as a hash (WEB_PASSWORD_HASH in "+set.Paths[fileSecrets]+"); it hasn't changed.")
		if text, ok := set.Text[fileSecrets]; !ok || fileFormat(text) >= configVersion {
			// secrets.conf isn't upgraded below, so the hash is written here.
			if !ok {
				text = defaultConfigText(fileSecrets, nil)
			}
			if err := writeConfigFile(set.Paths[fileSecrets], updateConfigText(text, map[string]string{"WEB_PASSWORD_HASH": newHash})); err != nil {
				return notes, err
			}
		}
	}
	for _, f := range configFileNames {
		text, ok := set.Text[f]
		if !ok {
			continue
		}
		from := fileFormat(text)
		if from >= configVersion {
			continue
		}
		if f == fileSecrets && set.SecretsHidden {
			continue
		}
		path := set.Paths[f]
		switch {
		case from == 0 && f == fileSecrets:
			// Only DropTrace writes secrets.conf: it's written afresh, with
			// the current help text, keeping the webhook and the password's hash.
			keep := map[string]string{}
			for k, v := range set.Vals[f] {
				if k != plainPasswordKey && isSecretKey(k) {
					keep[k] = v
				}
			}
			if newHash != "" {
				keep["WEB_PASSWORD_HASH"] = newHash
			}
			text = defaultConfigText(fileSecrets, keep)
		case from == 0:
			if _, ok := set.Vals[f][plainPasswordKey]; ok {
				text = updateConfigText(text, map[string]string{plainPasswordKey: dropKey})
			}
		}
		for n := from; n < configVersion; n++ {
			var more []string
			text, more, err = configSteps[n](f, text)
			if err != nil {
				return notes, fmt.Errorf("upgrading %s: %v", path, err)
			}
			notes = append(notes, more...)
		}
		text = withFormat(text, configVersion)
		if f != fileSecrets && fileExists(path) {
			bak := path + ".v" + strconv.Itoa(from) + ".bak"
			if !fileExists(bak) {
				if raw, err := os.ReadFile(path); err == nil {
					// The old file as it was, but never a password in the clear.
					old := decodeText(raw)
					if _, ok := set.Vals[f][plainPasswordKey]; ok {
						old = updateConfigText(old, map[string]string{plainPasswordKey: dropKey})
					}
					os.WriteFile(bak, []byte(old), 0o644)
				}
			}
		}
		if err := writeConfigFile(path, text); err != nil {
			return notes, err
		}
		notes = append(notes, fmt.Sprintf("Upgraded %s to config format %d", path, configVersion))
	}
	return notes, nil
}

// upgradeAllConfigs upgrades every profile's config files, or just cfgPath
// when it's outside the profiles (--config, DT_CONFIG, Docker).
func upgradeAllConfigs(cfgPath string) ([]string, error) {
	paths := []string{cfgPath}
	if !cfgExplicit && profileOf(cfgPath) != "" {
		paths = nil
		for _, p := range listProfiles() {
			paths = append(paths, profileConfigPath(p))
		}
	}
	var notes []string
	var firstErr error
	for _, p := range paths {
		n, err := upgradeConfigSet(p)
		notes = append(notes, n...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return notes, firstErr
}

// writeConfigFile replaces one config file, keeping secrets.conf locked down
// from the moment it exists.
func writeConfigFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".new"
	if filepath.Base(path) == fileSecrets {
		os.Remove(tmp)
		if err := writeSecretFile(tmp, []byte(text)); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("protecting %s: %v", path, err)
		}
	} else if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return replaceFile(tmp, path)
}

// ---- the install's layout ----

// readLayout is the install's layout number: 0 before layouts were numbered
// (ALPHA-v0.1.0).
func readLayout() int {
	b, err := os.ReadFile(filepath.Join(systemConfigRoot(), layoutFileName))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// upgradeLayout brings the install's service account, groups and folder
// permissions up to date (install, the MSI, desktop-install; as root or an
// administrator). Each step is safe to run again, so a failed upgrade is
// finished by the next one.
func upgradeLayout() []string {
	from := readLayout()
	if from > layoutVersion {
		return []string{fmt.Sprintf("warning: this install was set up by a newer DropTrace (layout %d; this version knows up to %d). Install that version again.", from, layoutVersion)}
	}
	var notes []string
	for n := from; n < layoutVersion; n++ {
		notes = append(notes, layoutStep(n)...)
	}
	if from < layoutVersion {
		root := systemConfigRoot()
		if err := os.MkdirAll(root, 0o755); err == nil {
			os.WriteFile(filepath.Join(root, layoutFileName), []byte(strconv.Itoa(layoutVersion)+"\n"), 0o644)
		}
	}
	return notes
}

// stateTooNew says a state file beside the logs came from a newer DropTrace.
func stateTooNew(path string, format int) error {
	if format > stateFormat {
		return fmt.Errorf("%s was written by a newer DropTrace (format %d; this version knows up to %d)", path, format, stateFormat)
	}
	return nil
}

// upgradeAtStart upgrades the config files when the monitor starts, where
// it may write them (Docker, a foreground run as root). Elsewhere install and
// the MSI have done it, and old files are readable anyway, so not being
// allowed to write is no problem; a file from a newer version is said once.
func upgradeAtStart(cfgPath string) {
	notes, err := upgradeConfigSet(cfgPath)
	for _, n := range notes {
		logInfo(n)
	}
	if err != nil && strings.Contains(err.Error(), "newer DropTrace") {
		logWarn(err.Error())
	}
}
