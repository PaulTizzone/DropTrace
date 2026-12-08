package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

const (
	// ConfigVersion is the format of the config files this build writes.
	ConfigVersion = 1
	VersionKey    = "CONFIG_VERSION"
	// StateFormat is the format of the JSON files beside the logs.
	StateFormat = 1
	// LogFormat is the format of the log files (docs/log-format.md); days
	// without "log format N" in their MONITOR STARTED line are format 1.
	LogFormat = 3
	// LayoutVersion is how the install is laid out (service account, groups,
	// permissions); see upgradeLayout.
	LayoutVersion  = 1
	LayoutFileName = "layout"
)

// VersionComment goes above the CONFIG_VERSION line.
const VersionComment = "# The format of this file, so a newer DropTrace can upgrade it. DropTrace\n# keeps it up to date: don't change it."

// FileFormat is a config file's CONFIG_VERSION: 0 when there's none (before
// formats were numbered), -1 when it isn't a number.
func FileFormat(text string) int {
	for _, l := range strings.Split(text, "\n") {
		k, v, ok := parseConfigLine(l)
		if ok && k == VersionKey {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return -1
			}
			return n
		}
	}
	return 0
}

// WithFormat sets a config file's CONFIG_VERSION, adding the line (and its
// comment) after the file's opening comments when it isn't there.
func WithFormat(text string, n int) string {
	if hasVersionLine(text) {
		return updateConfigText(text, map[string]string{VersionKey: strconv.Itoa(n)})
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
	add := strings.Split(VersionComment, "\n")
	add = append(add, VersionKey+"=\""+strconv.Itoa(n)+"\"")
	if at > 0 {
		add = append([]string{""}, add...) // a blank line after the header
	}
	if at < len(lines) && strings.TrimSpace(lines[at]) != "" {
		add = append(add, "")
	}
	out := append(append(append([]string{}, lines[:at]...), add...), lines[at:]...)
	return strings.ReplaceAll(strings.Join(out, "\n"), "\n", nl)
}

func hasVersionLine(text string) bool { return hasKeyLine(text, VersionKey) }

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
	return fmt.Errorf("%s was written by a newer DropTrace (config format %d; this version knows up to %d), so it isn't changed. Install that version again, or the newer settings could be lost", path, n, ConfigVersion)
}

// CheckConfigFormats finds config files this version mustn't write.
func CheckConfigFormats(set *configSet) error {
	for _, f := range ConfigFileNames {
		text, ok := set.Text[f]
		if !ok {
			continue
		}
		switch n := FileFormat(text); {
		case n < 0:
			return fmt.Errorf("%s: %s isn't a number", set.Paths[f], VersionKey)
		case n > ConfigVersion:
			return newerConfigError(set.Paths[f], n)
		}
	}
	return nil
}

// UpgradeConfigSet brings one profile's config files (droptrace.conf and the
// files beside it) to the current format. Each old file is kept as
// <file>.v<N>.bak first, except secrets.conf, whose old copy may hold a
// password in the clear. It returns what it did, for the person upgrading.
func UpgradeConfigSet(main string) ([]string, error) {
	set, err := ReadConfigSet(main)
	if err != nil {
		return nil, err
	}
	if err := CheckConfigFormats(set); err != nil {
		return nil, err
	}
	var notes []string
	// 0 -> 1: the web page's password was kept in the clear (WEB_PASSWORD,
	// in any file); now only its hash is, in secrets.conf.
	plain, hasHash := "", set.All["WEB_PASSWORD_HASH"] != ""
	for _, f := range ConfigFileNames {
		if text, ok := set.Text[f]; ok && FileFormat(text) == 0 {
			if v, ok := set.Vals[f][PlainPasswordKey]; ok {
				plain = v
			}
		}
	}
	newHash := ""
	if plain != "" && !hasHash && !set.SecretsHidden {
		h, err := HashPassword(plain)
		if err != nil {
			return nil, err
		}
		newHash = h
		notes = append(notes, "The web page's password is now kept as a hash (WEB_PASSWORD_HASH in "+set.Paths[FileSecrets]+"); it hasn't changed.")
		if text, ok := set.Text[FileSecrets]; !ok || FileFormat(text) >= ConfigVersion {
			// secrets.conf isn't upgraded below, so the hash is written here.
			if !ok {
				text = DefaultConfigText(FileSecrets, nil)
			}
			if err := writeConfigFile(set.Paths[FileSecrets], updateConfigText(text, map[string]string{"WEB_PASSWORD_HASH": newHash})); err != nil {
				return notes, err
			}
		}
	}
	for _, f := range ConfigFileNames {
		text, ok := set.Text[f]
		if !ok {
			continue
		}
		from := FileFormat(text)
		if from >= ConfigVersion {
			continue
		}
		if f == FileSecrets && set.SecretsHidden {
			continue
		}
		path := set.Paths[f]
		switch {
		case from == 0 && f == FileSecrets:
			// Only DropTrace writes secrets.conf: it's written afresh, with
			// the current help text, keeping the webhook and the password's hash.
			keep := map[string]string{}
			for k, v := range set.Vals[f] {
				if k != PlainPasswordKey && IsSecretKey(k) {
					keep[k] = v
				}
			}
			if newHash != "" {
				keep["WEB_PASSWORD_HASH"] = newHash
			}
			text = DefaultConfigText(FileSecrets, keep)
		case from == 0:
			if _, ok := set.Vals[f][PlainPasswordKey]; ok {
				text = updateConfigText(text, map[string]string{PlainPasswordKey: dropKey})
			}
		}
		for n := from; n < ConfigVersion; n++ {
			var more []string
			text, more, err = configSteps[n](f, text)
			if err != nil {
				return notes, fmt.Errorf("upgrading %s: %v", path, err)
			}
			notes = append(notes, more...)
		}
		text = WithFormat(text, ConfigVersion)
		if f != FileSecrets && human.FileExists(path) {
			bak := path + ".v" + strconv.Itoa(from) + ".bak"
			if !human.FileExists(bak) {
				if raw, err := os.ReadFile(path); err == nil {
					// The old file as it was, but never a password in the clear.
					old := decodeText(raw)
					if _, ok := set.Vals[f][PlainPasswordKey]; ok {
						old = updateConfigText(old, map[string]string{PlainPasswordKey: dropKey})
					}
					os.WriteFile(bak, []byte(old), 0o644)
				}
			}
		}
		if err := writeConfigFile(path, text); err != nil {
			return notes, err
		}
		notes = append(notes, fmt.Sprintf("Upgraded %s to config format %d", path, ConfigVersion))
	}
	return notes, nil
}

// writeConfigFile replaces one config file, keeping secrets.conf locked down
// from the moment it exists.
func writeConfigFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".new"
	if filepath.Base(path) == FileSecrets {
		os.Remove(tmp)
		if err := platform.WriteSecretFile(tmp, []byte(text)); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("protecting %s: %v", path, err)
		}
	} else if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return platform.ReplaceFile(tmp, path)
}

// StateTooNew says a state file beside the logs came from a newer DropTrace.
func StateTooNew(path string, format int) error {
	if format > StateFormat {
		return fmt.Errorf("%s was written by a newer DropTrace (format %d; this version knows up to %d)", path, format, StateFormat)
	}
	return nil
}
