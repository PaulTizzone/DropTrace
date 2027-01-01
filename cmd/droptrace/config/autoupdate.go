// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Automatic updates (#148): the settings. What may be installed, and when,
// is decided in the update package (auto.go); the updater is apart from the
// service, which has no right to install anything.

// UPDATE_AUTO's values.
const (
	AutoOff      = "off"
	AutoSecurity = "security" // releases that fix a security issue
	AutoAll      = "all"
)

// maxUpdateDelay is UPDATE_DELAY's most.
const maxUpdateDelay = 30

// AutoUpdate is the UPDATE_ settings, read.
type AutoUpdate struct {
	Mode        string // AutoOff, AutoSecurity or AutoAll
	When        UpdateWhen
	SecurityNow bool          // security updates don't wait for When
	Delay       time.Duration // how long a release must have been out (never for security updates)
}

// On says updates are to be installed by themselves.
func (a AutoUpdate) On() bool { return a.Mode == AutoSecurity || a.Mode == AutoAll }

// UpdateWhen is UPDATE_WHEN: as soon as there's a release, or daily or
// weekly at a time, in the logs' time zone.
type UpdateWhen struct {
	Now bool
	at  AlertSend
}

// ParseUpdateWhen reads now, daily 03:00 or weekly sun 03:00.
func ParseUpdateWhen(s string) (UpdateWhen, error) {
	f := strings.Fields(strings.ToLower(s))
	if len(f) == 1 && f[0] == "now" {
		return UpdateWhen{Now: true}, nil
	}
	if len(f) > 0 && (f[0] == "daily" || f[0] == "weekly") {
		at, err := ParseAlertSend(s)
		return UpdateWhen{at: at}, err
	}
	return UpdateWhen{}, fmt.Errorf("must be now, daily 03:00 or weekly sun 03:00 (got %q)", s)
}

func (w UpdateWhen) String() string {
	if w.Now {
		return "now"
	}
	return w.at.String()
}

// Next is the first scheduled time after t, in t's time zone; t itself for
// now.
func (w UpdateWhen) Next(t time.Time) time.Time {
	if w.Now {
		return t
	}
	return w.at.Next(t)
}

// Last is the latest scheduled time at or before t, in t's time zone; t
// itself for now.
func (w UpdateWhen) Last(t time.Time) time.Time {
	if w.Now {
		return t
	}
	days := 2
	if w.at.Week {
		days = 9
	}
	at := w.at.Next(t.AddDate(0, 0, -days))
	for {
		next := w.at.Next(at)
		if next.After(t) {
			return at
		}
		at = next
	}
}

// ParseUpdateDelay reads 0, or days as 3d, up to 30d.
func ParseUpdateDelay(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
	if err != nil || n < 0 || n > maxUpdateDelay || (n != 0 && !strings.HasSuffix(s, "d")) {
		return 0, fmt.Errorf("must be 0 or a number of days up to %dd, like 3d (got %q)", maxUpdateDelay, s)
	}
	return time.Duration(n) * 24 * time.Hour, nil
}

// updateAutoKeys are the settings of automatic updates. They're about the
// whole install, so a new profile always takes them from the monitored one,
// and the web page never changes them.
var updateAutoKeys = []string{"UPDATE_AUTO", "UPDATE_WHEN", "UPDATE_SECURITY_NOW", "UPDATE_DELAY"}

// AutoUpdateValues are a droptrace.conf's settings of automatic updates, the
// defaults included.
func AutoUpdateValues(path string) map[string]string {
	out := map[string]string{}
	vals, _, _ := FileValues(path)
	for _, k := range updateAutoKeys {
		if v, ok := vals[k]; ok {
			out[k] = v
		} else {
			out[k] = SettingDefault(k)
		}
	}
	return out
}

// AutoUpdateOn says whether a droptrace.conf has automatic updates on.
func AutoUpdateOn(path string) bool {
	vals, _, _ := FileValues(path)
	m := strings.ToLower(strings.TrimSpace(vals["UPDATE_AUTO"]))
	return m == AutoSecurity || m == AutoAll
}

// autoUpdateSettings reads the UPDATE_ settings. bad is told what's wrong.
func autoUpdateSettings(raw map[string]string, onOff func(string) bool, bad func(key, msg string)) AutoUpdate {
	a := AutoUpdate{Mode: strings.ToLower(strings.TrimSpace(raw["UPDATE_AUTO"])), SecurityNow: onOff("UPDATE_SECURITY_NOW")}
	switch a.Mode {
	case "", "no", "false", "0":
		a.Mode = AutoOff
	case AutoOff, AutoSecurity, AutoAll:
	default:
		bad("UPDATE_AUTO", fmt.Sprintf("must be off, security or all (got %q)", raw["UPDATE_AUTO"]))
		a.Mode = AutoOff
	}
	var err error
	if a.When, err = ParseUpdateWhen(raw["UPDATE_WHEN"]); err != nil {
		bad("UPDATE_WHEN", err.Error())
	}
	if a.Delay, err = ParseUpdateDelay(raw["UPDATE_DELAY"]); err != nil {
		bad("UPDATE_DELAY", err.Error())
	}
	return a
}

// What installed DropTrace ----------------------------------------------------

// What `installed-by` can say. Package managers add their own names (#23,
// #52): a name this version doesn't know means something else does the
// updating, never that DropTrace may.
const (
	ByInstaller = "install" // Linux: install.sh or droptrace install
	ByMSI       = "msi"     // Windows: the MSI, install.ps1 included
	ByExe       = "exe"     // Windows: droptrace install, from the bare program or the ZIP
)

// InstalledByName is the file's name in the config root.
const InstalledByName = "installed-by"

// installedByName is what the file may hold, so its text is fit to show.
var installedByName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,19}$`)

// InstalledByFile says what installed DropTrace, and so what updates it:
// beside the layout file in the config folder, which only root or
// administrators can change. "" where there's no system config folder.
func InstalledByFile() string {
	if SystemConfigRoot() == "" {
		return ""
	}
	return filepath.Join(SystemConfigRoot(), InstalledByName)
}

// InstalledBy is what installed DropTrace, "" when nothing says so.
func InstalledBy() string {
	p := InstalledByFile()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if !installedByName.MatchString(s) {
		return ""
	}
	return s
}

// WriteInstalledBy records what installed DropTrace.
func WriteInstalledBy(by string) error {
	p := InstalledByFile()
	if p == "" {
		return nil
	}
	if !installedByName.MatchString(by) {
		return fmt.Errorf("%q isn't a name for what installed DropTrace", by)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(by+"\n"), 0o644)
}

// KeepInstalledBy records by when nothing is recorded yet: an update keeps
// what the install was, and gives one made before the file existed its own.
func KeepInstalledBy(by string) error {
	if InstalledBy() != "" {
		return nil
	}
	return WriteInstalledBy(by)
}
