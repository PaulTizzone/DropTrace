// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

const (
	// ConfigVersion is the format of the config files this build writes.
	ConfigVersion = 1
	VersionKey    = "CONFIG_VERSION"
	// StateFormat is the format of the JSON files beside the logs.
	StateFormat = 1
	// LogFormat is the format of the raw log (docs/log-format.md).
	LogFormat = 3
	// LayoutVersion is how the install is laid out (service account, groups,
	// permissions), in <config root>/layout; see system.CheckLayout.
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

// hasKeyLine says whether a config file's text sets key.
func hasKeyLine(text, key string) bool {
	for _, l := range strings.Split(text, "\n") {
		if k, _, ok := parseConfigLine(l); ok && k == key {
			return true
		}
	}
	return false
}

// FormatError says why a config file in another format isn't read: before
// v1.0 formats change freely, with no upgrades (dev-docs/design/releases.md).
func FormatError(name string, n int) error {
	switch {
	case n < 0:
		return fmt.Errorf("%s: %s isn't a number", name, VersionKey)
	case n == 0:
		return fmt.Errorf("%s has no %s line (it was written by hand, or by the first test release), and this version reads config format %d only: add the line %s=\"%d\" if its settings are current, or start again from `droptrace default-config`", name, VersionKey, ConfigVersion, VersionKey, ConfigVersion)
	}
	return fmt.Errorf("%s is in config format %d, from another DropTrace version, and this version reads config format %d only: use the version that wrote it, or start again from `droptrace default-config`", name, n, ConfigVersion)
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

// StateFormatError says why a state file beside the logs in another format
// isn't used.
func StateFormatError(path string, format int) error {
	if format != StateFormat {
		return fmt.Errorf("%s is in format %d, from another DropTrace version, and this version reads format %d only: it isn't used", path, format, StateFormat)
	}
	return nil
}
