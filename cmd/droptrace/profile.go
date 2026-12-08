package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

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
//
// The active profile's name is in a one-line file called "profile" in the
// config folder. "default" always exists and is used when that file is
// missing, empty or names a profile that doesn't exist. --config (or
// DT_CONFIG) bypasses profiles altogether: that's what Docker does.

const (
	defaultProfile    = "default"
	profilesDirName   = "profiles"
	activeProfileFile = "profile"
	maxProfileName    = 32
)

// configRoot is the folder that holds the profiles and the active-profile file.
func configRoot() string {
	if userMode() {
		return userConfigDir()
	}
	return systemConfigRoot()
}

// systemConfigRoot is a system install's config folder, even in user mode
// (the desktop app checks whether a system service is running).
func systemConfigRoot() string {
	switch runtime.GOOS {
	case "windows":
		return dataDir()
	case "darwin":
		return "/Library/Application Support/DropTrace"
	}
	return "/etc/droptrace"
}

// logRoot is the folder that holds each profile's log folder.
func logRoot() string {
	if userMode() {
		return userStateDir()
	}
	return systemLogDir()
}

func profilesRoot(root string) string { return filepath.Join(root, profilesDirName) }

func profileConfigPath(name string) string {
	return filepath.Join(profilesRoot(configRoot()), name, fileCore)
}

// profileLogDir is where a profile's logs go when its LOG_DIR is empty.
func profileLogDir(name string) string { return filepath.Join(logRoot(), name) }

// validProfileName allows letters, digits, dashes and underscores only, so a
// name is safe as a folder name on every system. Names are compared ignoring
// case (Windows and macOS folders do), and "default" is taken.
func validProfileName(name string) error {
	if name == "" {
		return errors.New("a profile needs a name")
	}
	if len(name) > maxProfileName {
		return fmt.Errorf("profile names can be at most %d characters", maxProfileName)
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

// readProfileName reads the active-profile file under root. A missing, empty
// or bad file, or a profile whose folder is gone, means "default".
func readProfileName(root string) string {
	b, err := os.ReadFile(filepath.Join(root, activeProfileFile))
	if err != nil {
		return defaultProfile
	}
	name := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if validProfileName(name) != nil {
		return defaultProfile
	}
	if found := findProfile(root, name); found != "" {
		return found
	}
	return defaultProfile
}

// activeProfile is the profile the service monitors.
func activeProfile() string { return readProfileName(configRoot()) }

// findProfile returns the existing profile matching name (ignoring case),
// spelled as its folder is, or "" if there's none. "default" always exists.
func findProfile(root, name string) string {
	if strings.EqualFold(name, defaultProfile) {
		return defaultProfile
	}
	for _, p := range listProfilesIn(root) {
		if strings.EqualFold(p, name) {
			return p
		}
	}
	return ""
}

// listProfiles gives every profile, "default" first, then by name.
func listProfiles() []string { return listProfilesIn(configRoot()) }

func listProfilesIn(root string) []string {
	out := []string{defaultProfile}
	entries, _ := os.ReadDir(profilesRoot(root))
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() && validProfileName(n) == nil && !strings.EqualFold(n, defaultProfile) {
			names = append(names, n)
		}
	}
	sort.Slice(names, func(a, b int) bool { return strings.ToLower(names[a]) < strings.ToLower(names[b]) })
	return append(out, names...)
}

// profileOf names the profile a droptrace.conf belongs to, or "" if it isn't
// in the profiles folder (a config chosen with --config / DT_CONFIG).
func profileOf(cfgPath string) string {
	if cfgPath == "" {
		return ""
	}
	dir := filepath.Dir(filepath.Clean(cfgPath))
	parent := filepath.Dir(dir)
	want := profilesRoot(configRoot())
	same := parent == want
	if runtime.GOOS != "linux" {
		same = strings.EqualFold(parent, want)
	}
	if !same {
		return ""
	}
	name := filepath.Base(dir)
	if validProfileName(name) != nil {
		return ""
	}
	return name
}

// isActiveConfig says whether cfgPath is what the service runs with: the
// active profile, or a config outside the profiles (which is always "active",
// as nothing else could be running it).
func isActiveConfig(cfgPath string) bool {
	p := profileOf(cfgPath)
	return p == "" || strings.EqualFold(p, activeProfile())
}

// setActiveProfile writes the active-profile file. The service reads it when
// it starts, so a restart is needed to switch.
func setActiveProfile(name string) error {
	if err := os.MkdirAll(configRoot(), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(configRoot(), activeProfileFile), []byte(name+"\n"), 0o644)
}

// createProfile makes a new profile's config folder: a copy of another
// profile's three files, or the defaults when from is "". A copied LOG_DIR is
// dropped, so the new profile gets its own logs.
func createProfile(name, from string) (string, error) {
	if err := validProfileName(name); err != nil {
		return "", err
	}
	if strings.EqualFold(name, defaultProfile) {
		return "", errors.New(`"default" is always there: pick another name`)
	}
	if p := findProfile(configRoot(), name); p != "" {
		return "", fmt.Errorf("there's already a profile called %s", p)
	}
	dst := profileConfigPath(name)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		os.RemoveAll(filepath.Dir(dst))
		return "", err
	}
	if from != "" {
		src := findProfile(configRoot(), from)
		if src == "" {
			return fail(fmt.Errorf("there's no profile called %s", from))
		}
		for file, p := range configPaths(profileConfigPath(src)) {
			b, err := os.ReadFile(p)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return fail(err)
			}
			out := filepath.Join(filepath.Dir(dst), file)
			if file == fileSecrets {
				os.Remove(out)
				if err := writeSecretFile(out, b); err != nil {
					return fail(err)
				}
				continue
			}
			if err := os.WriteFile(out, b, 0o644); err != nil {
				return fail(err)
			}
		}
		if vals, _, _ := fileValues(dst); strings.TrimSpace(vals["LOG_DIR"]) != "" {
			if err := saveConfigSet(dst, map[string]string{"LOG_DIR": ""}, true); err != nil {
				return fail(err)
			}
		}
	}
	if err := saveConfigSet(dst, nil, true); err != nil { // fills in any file that's missing
		return fail(err)
	}
	return dst, nil
}

// renameProfile renames a profile's config and log folders. "default" can't
// be renamed. The caller restarts the service if it was the active one.
func renameProfile(oldName, newName string) error {
	src := findProfile(configRoot(), oldName)
	switch {
	case src == "":
		return fmt.Errorf("there's no profile called %s", oldName)
	case src == defaultProfile:
		return errors.New(`"default" can't be renamed`)
	}
	if err := validProfileName(newName); err != nil {
		return err
	}
	if strings.EqualFold(newName, defaultProfile) {
		return errors.New(`"default" is taken`)
	}
	if p := findProfile(configRoot(), newName); p != "" && p != src {
		return fmt.Errorf("there's already a profile called %s", p)
	}
	wasActive := activeProfile() == src
	root := profilesRoot(configRoot())
	if err := renameFolder(filepath.Join(root, src), filepath.Join(root, newName)); err != nil {
		return err
	}
	if logs := profileLogDir(src); dirExists(logs) {
		if err := renameFolder(logs, profileLogDir(newName)); err != nil {
			renameFolder(filepath.Join(root, newName), filepath.Join(root, src))
			return fmt.Errorf("renaming the logs: %v", err)
		}
	}
	if wasActive {
		return setActiveProfile(newName)
	}
	return nil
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

// deleteProfile removes a profile's config folder and, with logs, its log
// folder. "default" and the active profile can't be deleted.
func deleteProfile(name string, logs bool) error {
	p := findProfile(configRoot(), name)
	switch {
	case p == "":
		return fmt.Errorf("there's no profile called %s", name)
	case p == defaultProfile:
		return errors.New(`"default" can't be deleted`)
	case p == activeProfile():
		return fmt.Errorf("%s is the active profile: switch to another one first", p)
	}
	if logs {
		if cfg, _, _ := LoadConfig(profileConfigPath(p)); cfg != nil && cfg.LogDir != profileLogDir(p) {
			removeOwnLogFiles(cfg.LogDir) // a LOG_DIR of its own: only our files
		}
		if err := os.RemoveAll(profileLogDir(p)); err != nil {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(profilesRoot(configRoot()), p))
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// writeFileAtomic writes a file through a temporary one beside it, so a
// reader never sees half of it.
func writeFileAtomic(path string, b []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, perm); err != nil {
		return err
	}
	return replaceFile(tmp, path) // retries a moment if a reader has it open (Windows)
}

// allLogDirs is every profile's log folder (or just cfgPath's, outside the
// profiles), for uninstall --purge.
func allLogDirs(cfgPath string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(path string) {
		if cfg, _, _ := LoadConfig(path); cfg != nil && cfg.LogDir != "" && !seen[cfg.LogDir] {
			seen[cfg.LogDir] = true
			out = append(out, cfg.LogDir)
		}
	}
	if cfgExplicit {
		add(cfgPath)
		return out
	}
	for _, p := range listProfiles() {
		add(profileConfigPath(p))
	}
	return out
}

// removeConfigs deletes every profile's config files (or just cfgPath's,
// outside the profiles), then the folders if nothing else is in them.
func removeConfigs(cfgPath string) {
	paths := []string{cfgPath}
	if !cfgExplicit {
		paths = nil
		for _, p := range listProfiles() {
			paths = append(paths, profileConfigPath(p))
		}
	}
	for _, path := range paths {
		for _, f := range configPaths(path) {
			os.Remove(f)
			// The copies upgrades kept (<file>.v<N>.bak, migrate.go).
			if baks, err := filepath.Glob(f + ".v*.bak"); err == nil {
				for _, b := range baks {
					os.Remove(b)
				}
			}
		}
		os.Remove(filepath.Dir(path)) // only if it's now empty
	}
	if !cfgExplicit {
		os.Remove(filepath.Join(configRoot(), activeProfileFile))
		os.Remove(filepath.Join(configRoot(), layoutFileName)) // the service account it describes is gone too
		os.Remove(filepath.Join(configRoot(), certFileName))   // the web page's self-signed certificate
		os.Remove(filepath.Join(configRoot(), keyFileName))
		os.Remove(profilesRoot(configRoot()))
		os.Remove(configRoot())
	}
}

// removeLogDir deletes a log folder for uninstall --purge: the whole folder
// when it's one of DropTrace's own (under the standard log root), otherwise
// only the files DropTrace wrote there, since LOG_DIR may point at a folder
// that holds other things too.
func removeLogDir(dir string) {
	if rel, err := filepath.Rel(logRoot(), dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
		os.RemoveAll(dir)
		return
	}
	removeOwnLogFiles(dir)
}

// removeOwnLogFiles deletes only the files DropTrace writes in a log folder
// (the daily files and its own state files), then the folder if it's empty.
// ownLogFile is a file DropTrace keeps in a log folder.
func ownLogFile(name string) bool {
	switch name {
	case statusFileName, ".state.json", baselineFile, speedFile, networksFile, certFileName, keyFileName:
		return true
	}
	return strings.HasPrefix(name, filePrefix)
}

func removeOwnLogFiles(dir string) {
	for _, d := range listDays(dir) {
		for _, f := range d.Files {
			os.Remove(f)
		}
	}
	for _, f := range []string{statusFileName, ".state.json", baselineFile, speedFile, networksFile, certFileName, keyFileName} {
		os.Remove(filepath.Join(dir, f))
	}
	os.Remove(dir) // only if it's now empty
}
