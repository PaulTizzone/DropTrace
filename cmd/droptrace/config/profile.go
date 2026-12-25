// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The files a profile keeps beside its logs, besides the logs themselves.
const (
	BaselineFile = "baseline.json"   // the measured baseline (analyser/baseline.go)
	SpeedFile    = "speedtests.json" // saved speed tests
	// DiagnosticsFile is the Diagnostics tab's entries (analyser/diagnostics.go).
	DiagnosticsFile = "diagnostics.json"
	// DiagPhotosDir is the folder of the entries' photos, each named by its
	// SHA-256 (analyser/diagphotos.go).
	DiagPhotosDir = "diagnostics"
	// DiagStatus is the service's answers to Diagnostics requests (engine/diagnostics.go).
	DiagStatus = ".diagnostics-requests.json"
	// ImportedFile is a Viewer export's manifest, kept beside an imported
	// profile's logs (analyser/import.go).
	ImportedFile   = "imported.json"
	NetworksFile   = "networks.json"   // the networks this profile is used on (engine/network.go)
	StatusFileName = ".status.json"    // the running monitor's live status (engine/status.go)
	SpeedStatus    = ".speedtest.json" // the service's speed test, as it runs (engine/speedservice.go)
	// SettingsRecordFile is the last run's settings and version, to tell
	// what changed at the next start (engine/changes.go).
	SettingsRecordFile = ".settings.json"
)

// MaxNetworks is how many networks a profile remembers. None is forgotten to
// make room: a full profile refuses another.
const MaxNetworks = 32

// Profiles: separate settings and logs for each network a device is used on
// (a laptop at home, at work, on a hotspot). Exactly one profile is active at a
// time, and the service monitors that one. Each profile is a config folder and
// a log folder, so its baseline, report details, speed tests and exports are
// its own:
//
//	          config                                        logs
//	Linux     /etc/droptrace/profiles/<name>/               /var/log/droptrace/<name>/
//	Windows   C:\ProgramData\DropTrace\profiles\<name>\     C:\ProgramData\DropTrace\logs\<name>\
//	macOS     /Library/Application Support/DropTrace/profiles/<name>/   /Library/Logs/DropTrace/<name>/
//	user mode ~/.config/droptrace/profiles/<name>/          ~/.local/state/droptrace/<name>/
//	Docker    /config/profiles/<name>/                      /data/<name>/
//
// The active profile's name is in a one-line file called "profile" in the
// config folder. "default" always exists and is used when that file is
// missing, empty or names a profile that doesn't exist. --config bypasses
// profiles altogether.
//
// Docker is different in one way: each container runs the profile DT_PROFILE
// names ("default" without it), and the "profile" file isn't used, so two
// containers can share /config and /data. A Docker profile needn't have a
// config folder (DT_ variables are the usual way to set things there), and
// /config is read-only, so profiles aren't made, switched or renamed from
// inside a container.

const (
	DefaultProfile    = "default"
	profilesDirName   = "profiles"
	ActiveProfileFile = "profile"
	MaxProfileName    = 32
)

// The Docker image's roots (tests point them elsewhere).
var (
	DockerConfigRoot = "/config"
	DockerLogRoot    = "/data"
)

// ConfigRoot is the folder that holds the profiles and the active-profile file.
func ConfigRoot() string {
	if platform.Docker() {
		return DockerConfigRoot
	}
	if platform.UserMode() {
		return platform.UserConfigDir()
	}
	return SystemConfigRoot()
}

// SystemConfigRoot is a system install's config folder, even in user mode
// (the desktop app checks whether a system service is running).
func SystemConfigRoot() string {
	switch runtime.GOOS {
	case "windows":
		return DataDir()
	case "darwin":
		return "/Library/Application Support/DropTrace"
	}
	return "/etc/droptrace"
}

// LogRoot is the folder that holds each profile's log folder.
func LogRoot() string {
	if platform.Docker() {
		return DockerLogRoot
	}
	if platform.UserMode() {
		return platform.UserStateDir()
	}
	return SystemLogDir()
}

func ProfilesRoot(root string) string { return filepath.Join(root, profilesDirName) }

func ProfileConfigPath(name string) string {
	return filepath.Join(ProfilesRoot(ConfigRoot()), name, FileCore)
}

// ProfileLogDir is where a profile's logs go when its LOG_DIR is empty.
func ProfileLogDir(name string) string { return filepath.Join(LogRoot(), name) }

// ValidProfileName allows letters, digits, dashes and underscores only, so a
// name is safe as a folder name on every system. Names are compared ignoring
// case (Windows and macOS folders do), and "default" is taken.
func ValidProfileName(name string) error {
	if name == "" {
		return errors.New("a profile needs a name")
	}
	if len(name) > MaxProfileName {
		return fmt.Errorf("profile names can be at most %d characters", MaxProfileName)
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return fmt.Errorf("%q can't be used in a profile name: use letters, numbers, - and _ only", string(r))
		}
	}
	if name[0] == '-' {
		return errors.New("profile names can't start with -")
	}
	switch u := strings.ToUpper(name); {
	case u == "CON" || u == "PRN" || u == "AUX" || u == "NUL",
		len(u) == 4 && (strings.HasPrefix(u, "COM") || strings.HasPrefix(u, "LPT")) && u[3] >= '0' && u[3] <= '9':
		return fmt.Errorf("%q is reserved by Windows: pick another name", name)
	}
	return nil
}

// ReadProfileName reads the active-profile file under root. A missing, empty
// or bad file, or a profile whose folder is gone, means "default".
func ReadProfileName(root string) string {
	b, err := os.ReadFile(filepath.Join(root, ActiveProfileFile))
	if err != nil {
		return DefaultProfile
	}
	name := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if ValidProfileName(name) != nil {
		return DefaultProfile
	}
	if found := FindProfile(root, name); found != "" {
		return found
	}
	return DefaultProfile
}

// ActiveProfile is the profile the service monitors.
func ActiveProfile() string {
	if platform.Docker() {
		if p := FindProfile(ConfigRoot(), dockerProfileName()); p != "" {
			return p
		}
		return DefaultProfile
	}
	return ReadProfileName(ConfigRoot())
}

// dockerProfileName is DT_PROFILE, or "" when it's unset or not a name
// (CheckDockerProfile stops the program for that).
func dockerProfileName() string {
	name := strings.TrimSpace(os.Getenv(platform.EnvPrefix + "PROFILE"))
	if ValidProfileName(name) != nil {
		return ""
	}
	return name
}

// CheckDockerProfile says what's wrong with DT_PROFILE, if anything. Outside
// the Docker image it isn't read.
func CheckDockerProfile() error {
	name := strings.TrimSpace(os.Getenv(platform.EnvPrefix + "PROFILE"))
	if !platform.Docker() || name == "" {
		return nil
	}
	if err := ValidProfileName(name); err != nil {
		return fmt.Errorf("DT_PROFILE: %v", err)
	}
	return nil
}

// FindProfile returns the existing profile matching name (ignoring case),
// spelled as its folder is, or "" if there's none. "default" always exists.
func FindProfile(root, name string) string {
	if strings.EqualFold(name, DefaultProfile) {
		return DefaultProfile
	}
	for _, p := range listProfilesIn(root) {
		if strings.EqualFold(p, name) {
			return p
		}
	}
	return ""
}

// ListProfiles gives every profile, "default" first, then by name.
func ListProfiles() []string { return listProfilesIn(ConfigRoot()) }

func listProfilesIn(root string) []string {
	out := []string{DefaultProfile}
	var names []string
	seen := map[string]bool{strings.ToLower(DefaultProfile): true}
	add := func(n string) {
		if ValidProfileName(n) == nil && !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			names = append(names, n)
		}
	}
	dirs := func(dir string) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() {
				add(e.Name())
			}
		}
	}
	dirs(ProfilesRoot(root))
	if platform.Docker() && root == DockerConfigRoot {
		// A Docker profile is any with a config folder, a log folder, or
		// this container's DT_PROFILE.
		dirs(DockerLogRoot)
		add(dockerProfileName())
	}
	sort.Slice(names, func(a, b int) bool { return strings.ToLower(names[a]) < strings.ToLower(names[b]) })
	return append(out, names...)
}

// ProfileOf names the profile a droptrace.conf belongs to, or "" if it isn't
// in the profiles folder (a config chosen with --config).
func ProfileOf(cfgPath string) string {
	if cfgPath == "" {
		return ""
	}
	dir := filepath.Dir(filepath.Clean(cfgPath))
	parent := filepath.Dir(dir)
	want := ProfilesRoot(ConfigRoot())
	same := parent == want
	if runtime.GOOS != "linux" {
		same = strings.EqualFold(parent, want)
	}
	if !same {
		return ""
	}
	name := filepath.Base(dir)
	if ValidProfileName(name) != nil {
		return ""
	}
	return name
}

// IsActiveConfig says whether cfgPath is what the service runs with: the
// active profile, or a config outside the profiles (which is always "active",
// as nothing else could be running it).
func IsActiveConfig(cfgPath string) bool {
	p := ProfileOf(cfgPath)
	return p == "" || strings.EqualFold(p, ActiveProfile())
}

// SetActiveProfile writes the active-profile file. The service reads it when
// it starts, so a restart is needed to switch.
func SetActiveProfile(name string) error {
	if platform.Docker() {
		return ErrDockerProfiles
	}
	if err := os.MkdirAll(ConfigRoot(), 0o755); err != nil {
		return err
	}
	return platform.WriteFileAtomic(filepath.Join(ConfigRoot(), ActiveProfileFile), []byte(name+"\n"), 0o644)
}

// CreateProfile makes a new profile's config folder: a copy of another
// profile's three files, or the defaults when from is "". A copied LOG_DIR is
// dropped, so the new profile gets its own logs.
func CreateProfile(name, from string) (string, error) { return createProfile(name, from, "") }

// createProfile is CreateProfile, leaving the file skip (if any) at its
// defaults.
func createProfile(name, from, skip string) (string, error) {
	if platform.Docker() {
		return "", ErrDockerProfiles
	}
	if err := ValidProfileName(name); err != nil {
		return "", err
	}
	if strings.EqualFold(name, DefaultProfile) {
		return "", errors.New(`"default" is always there: pick another name`)
	}
	if p := FindProfile(ConfigRoot(), name); p != "" {
		return "", fmt.Errorf("there's already a profile called %s", p)
	}
	dst := ProfileConfigPath(name)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		os.RemoveAll(filepath.Dir(dst))
		return "", err
	}
	if from != "" {
		src := FindProfile(ConfigRoot(), from)
		if src == "" {
			return fail(fmt.Errorf("there's no profile called %s", from))
		}
		for file, p := range ConfigPaths(ProfileConfigPath(src)) {
			if file == skip {
				continue
			}
			b, err := os.ReadFile(p)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return fail(err)
			}
			out := filepath.Join(filepath.Dir(dst), file)
			if file == FileSecrets {
				os.Remove(out)
				if err := platform.WriteSecretFile(out, b); err != nil {
					return fail(err)
				}
				continue
			}
			if err := os.WriteFile(out, b, 0o644); err != nil {
				return fail(err)
			}
		}
		if vals, _, _ := FileValues(dst); strings.TrimSpace(vals["LOG_DIR"]) != "" {
			if err := SaveConfigSet(dst, map[string]string{"LOG_DIR": ""}, true); err != nil {
				return fail(err)
			}
		}
	}
	if err := SaveConfigSet(dst, nil, true); err != nil { // fills in any file that's missing
		return fail(err)
	}
	return dst, nil
}

// RenameProfile renames a profile's config and log folders. "default" can't
// be renamed. The caller restarts the service if it was the active one. An
// automatic profile becomes an ordinary one, and may keep its name.
func RenameProfile(oldName, newName string) error {
	if platform.Docker() {
		return ErrDockerProfiles
	}
	src := FindProfile(ConfigRoot(), oldName)
	switch {
	case src == "":
		return fmt.Errorf("there's no profile called %s", oldName)
	case src == DefaultProfile:
		return errors.New(`"default" can't be renamed`)
	}
	if err := ValidProfileName(newName); err != nil {
		return err
	}
	if strings.EqualFold(newName, DefaultProfile) {
		return errors.New(`"default" is taken`)
	}
	if p := FindProfile(ConfigRoot(), newName); p != "" && p != src {
		return fmt.Errorf("there's already a profile called %s", p)
	}
	if newName == src {
		return KeepProfile(src)
	}
	wasActive := ActiveProfile() == src
	root := ProfilesRoot(ConfigRoot())
	if err := renameFolder(filepath.Join(root, src), filepath.Join(root, newName)); err != nil {
		return err
	}
	if logs := ProfileLogDir(src); platform.DirExists(logs) {
		if err := renameFolder(logs, ProfileLogDir(newName)); err != nil {
			renameFolder(filepath.Join(root, newName), filepath.Join(root, src))
			return fmt.Errorf("renaming the logs: %v", err)
		}
	}
	if wasActive {
		if err := SetActiveProfile(newName); err != nil {
			return err
		}
	}
	return KeepProfile(newName)
}

// ErrDockerProfiles is why a container doesn't change profiles itself.
var ErrDockerProfiles = errors.New("in Docker, each container's profile is set with DT_PROFILE, and a profile's settings files go on the host in ./config/profiles/NAME/ (docs/docker.md#profiles)")

// OldDockerFiles names the files a Docker install kept before profiles, at
// the top of /config and /data, which this version doesn't read: they belong
// in the profile's folders now. Nothing moves them (before v1.0, releases.md).
func OldDockerFiles() []string {
	if !platform.Docker() {
		return nil
	}
	var out []string
	for _, f := range []string{FileCore, FileEvents, FileReport, FileSecrets} {
		if p := filepath.Join(DockerConfigRoot, f); human.FileExists(p) {
			out = append(out, p)
		}
	}
	if logs, _ := filepath.Glob(filepath.Join(DockerLogRoot, "droptrace-*")); len(logs) > 0 {
		out = append(out, filepath.Join(DockerLogRoot, "droptrace-*"))
	}
	return out
}

// renameFolder renames a folder, going through a temporary name when only the
// case changes (Windows and macOS see those as the same folder).
func renameFolder(from, to string) error {
	if strings.EqualFold(from, to) && from != to {
		tmp := to + ".renaming"
		if err := os.Rename(from, tmp); err != nil {
			return err
		}
		from = tmp
	}
	return os.Rename(from, to)
}

// AllLogDirs is every profile's log folder (or just cfgPath's, outside the
// profiles), for uninstall --purge.
func AllLogDirs(cfgPath string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(path string) {
		if cfg, _, _ := LoadConfig(path); cfg != nil && cfg.LogDir != "" && !seen[cfg.LogDir] {
			seen[cfg.LogDir] = true
			out = append(out, cfg.LogDir)
		}
	}
	if CfgExplicit {
		add(cfgPath)
		return out
	}
	for _, p := range ListProfiles() {
		add(ProfileConfigPath(p))
	}
	return out
}

// RemoveConfigs deletes every profile's config files (or just cfgPath's,
// outside the profiles), then the folders if nothing else is in them.
func RemoveConfigs(cfgPath string) {
	paths := []string{cfgPath}
	if !CfgExplicit {
		paths = nil
		for _, p := range ListProfiles() {
			paths = append(paths, ProfileConfigPath(p))
		}
	}
	for _, path := range paths {
		for _, f := range ConfigPaths(path) {
			os.Remove(f)
		}
		os.Remove(filepath.Join(filepath.Dir(path), ChangesFile))
		os.Remove(filepath.Join(filepath.Dir(path), AutomaticFile))
		os.Remove(filepath.Dir(path)) // only if it's now empty
	}
	if !CfgExplicit {
		os.Remove(filepath.Join(ConfigRoot(), ActiveProfileFile))
		os.Remove(filepath.Join(ConfigRoot(), AutoSwitchFile))
		os.Remove(filepath.Join(ConfigRoot(), LayoutFileName)) // the service account it describes is gone too
		os.Remove(filepath.Join(ConfigRoot(), CertFileName))   // the web page's self-signed certificate
		os.Remove(filepath.Join(ConfigRoot(), KeyFileName))
		os.Remove(ProfilesRoot(ConfigRoot()))
		os.Remove(ConfigRoot())
	}
}

// The web page's self-signed certificate and key, one per machine, in the
// config root (system/certs.go).
const (
	CertFileName = "web-cert.pem"
	KeyFileName  = "web-key.pem"
	CertYears    = 10
)
