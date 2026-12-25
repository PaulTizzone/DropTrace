// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Switching profiles automatically when the network changes (#118,
// engine/autoswitch.go). It's one switch for the whole computer, off unless
// turned on: the file AutoSwitchFile in the config root says "on". Only an
// administrator can write there, so the service (and anything that gets into
// it) can't turn it on.
//
// A profile the service made for a network no profile knew is "automatic":
// an empty file AutomaticFile in its config folder says so, until someone
// gives it a name (or keeps the one it has).
const (
	AutoSwitchFile = "auto-switch"
	AutomaticFile  = "automatic"

	// MaxAutomatic is how many automatic profiles there may be, so that
	// networks that are never the same twice can't fill the disk with them.
	MaxAutomatic = 100
)

// AutoSwitch says whether switching automatically is turned on.
func AutoSwitch() bool {
	b, err := os.ReadFile(filepath.Join(ConfigRoot(), AutoSwitchFile))
	return err == nil && strings.TrimSpace(string(b)) == "on"
}

// SetAutoSwitch turns it on or off. The running monitor notices by itself.
func SetAutoSwitch(on bool) error {
	if platform.Docker() {
		return ErrDockerProfiles
	}
	p := filepath.Join(ConfigRoot(), AutoSwitchFile)
	if !on {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(ConfigRoot(), 0o755); err != nil {
		return err
	}
	return platform.WriteFileAtomic(p, []byte("on\n"), 0o644)
}

func automaticPath(name string) string {
	return filepath.Join(ProfilesRoot(ConfigRoot()), name, AutomaticFile)
}

// IsAutomatic says whether a profile was made by switching automatically and
// never named since.
func IsAutomatic(name string) bool {
	if ValidProfileName(name) != nil {
		return false
	}
	fi, err := os.Lstat(automaticPath(name))
	return err == nil && fi.Mode().IsRegular()
}

// AutomaticProfiles lists them.
func AutomaticProfiles() []string {
	var out []string
	for _, p := range ListProfiles() {
		if IsAutomatic(p) {
			out = append(out, p)
		}
	}
	return out
}

// CreateAutomatic makes an automatic profile: from's settings, without the
// service details in report.conf (the ISP and account belong to the other
// network) or its LOG_DIR.
func CreateAutomatic(name, from string) (string, error) {
	if len(AutomaticProfiles()) >= MaxAutomatic {
		return "", fmt.Errorf("there are already %d automatic profiles, the most there can be: delete some first", MaxAutomatic)
	}
	path, err := createProfile(name, from, FileReport)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(automaticPath(name), nil, 0o644); err != nil {
		return "", errors.Join(err, os.RemoveAll(filepath.Dir(path)))
	}
	return path, nil
}

// KeepProfile makes an automatic profile an ordinary one, with its name.
func KeepProfile(name string) error {
	p := FindProfile(ConfigRoot(), name)
	if p == "" {
		return fmt.Errorf("there's no profile called %s", name)
	}
	if err := os.Remove(automaticPath(p)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// AutoProfileName is the name for a new automatic profile: the Wi-Fi's name,
// with what a profile name can't hold swapped for "-", or without one
// Network-YYYY-MM-DD. A name that's taken gets a number.
func AutoProfileName(wifi string, t time.Time) string {
	base := strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, wifi), "-")
	for strings.Contains(base, "--") {
		base = strings.ReplaceAll(base, "--", "-")
	}
	if len(base) > MaxProfileName {
		base = strings.TrimRight(base[:MaxProfileName], "-")
	}
	if ValidProfileName(base) != nil {
		base = "Network-" + t.Format("2006-01-02")
	}
	name := base
	for n := 2; FindProfile(ConfigRoot(), name) != "" || platform.DirExists(ProfileLogDir(name)); n++ {
		end := fmt.Sprintf("-%d", n)
		name = strings.TrimRight(base[:min(len(base), MaxProfileName-len(end))], "-") + end
	}
	return name
}
