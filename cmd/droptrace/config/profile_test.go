// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// profileEnv points the config and log folders at temporary ones (user mode).
func profileEnv(t *testing.T) (cfgRoot, logs string) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("DT_LOG_DIR", "")
	os.Unsetenv("DT_LOG_DIR")
	return ConfigRoot(), LogRoot()
}

// dockerEnv makes this the Docker image's build, with its roots in temporary
// folders.
func dockerEnv(t *testing.T) (cfgRoot, logs string) {
	t.Helper()
	base := t.TempDir()
	oldPkg, oldCfg, oldLogs := platform.Packaging, DockerConfigRoot, DockerLogRoot
	t.Cleanup(func() { platform.Packaging, DockerConfigRoot, DockerLogRoot = oldPkg, oldCfg, oldLogs })
	platform.Packaging = "docker"
	DockerConfigRoot, DockerLogRoot = filepath.Join(base, "config"), filepath.Join(base, "data")
	t.Setenv("DT_USER_MODE", "")
	t.Setenv("DT_LOG_DIR", "")
	t.Setenv("DT_PROFILE", "")
	os.Unsetenv("DT_LOG_DIR")
	os.Unsetenv("DT_PROFILE")
	return ConfigRoot(), LogRoot()
}

func TestProfileNames(t *testing.T) {
	good := []string{"Home", "work-laptop", "phone_hotspot", "a", "Cafe2", "_x", strings.Repeat("a", 32)}
	bad := []string{"", "-home", "my home", "home/x", `home\x`, "..", ".", "café", "a.b", "a:b", "CON", "lpt1", "com9", "nul", strings.Repeat("a", 33), "a*", "a?", "a\"", "<a>", "a|b"}
	for _, n := range good {
		if err := ValidProfileName(n); err != nil {
			t.Errorf("%q should be allowed: %v", n, err)
		}
	}
	for _, n := range bad {
		if ValidProfileName(n) == nil {
			t.Errorf("%q should be refused", n)
		}
	}
}

func TestProfileOfOutsideConfig(t *testing.T) {
	profileEnv(t)
	if p := ProfileOf(filepath.Join(t.TempDir(), "droptrace.conf")); p != "" {
		t.Errorf("a config outside the profiles has no profile, got %q", p)
	}
	t.Setenv("DT_CONFIG", "/config/droptrace.conf")
	if DefaultConfigPath() != ProfileConfigPath(DefaultProfile) {
		t.Errorf("DT_CONFIG isn't read any more (--config is): got %s", DefaultConfigPath())
	}
}

// Docker uses the same layout under /config and /data, with DT_PROFILE
// picking each container's profile (#31, step 6).
func TestDockerProfiles(t *testing.T) {
	root, logs := dockerEnv(t)
	if want := filepath.Join(root, "profiles", "default", FileCore); DefaultConfigPath() != want {
		t.Fatalf("Docker's default config is %s, want %s", DefaultConfigPath(), want)
	}
	cfg, _, err := LoadConfig(DefaultConfigPath()) // no files: the defaults and DT_ variables
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != DefaultProfile || cfg.LogDir != filepath.Join(logs, DefaultProfile) {
		t.Errorf("profile %q logging to %s, want default in %s", cfg.Profile, cfg.LogDir, filepath.Join(logs, DefaultProfile))
	}

	// The "profile" file isn't used: two containers share /config.
	if err := os.MkdirAll(filepath.Join(root, "profiles", "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, ActiveProfileFile), []byte("work\n"), 0o644)
	if p := ActiveProfile(); p != DefaultProfile {
		t.Errorf("without DT_PROFILE the profile is default, got %s", p)
	}
	t.Setenv("DT_PROFILE", "WORK")
	if p := ActiveProfile(); p != "work" {
		t.Errorf("DT_PROFILE=WORK is the work folder's profile, got %s", p)
	}
	// A profile needn't have a config folder; one with only logs is listed.
	os.MkdirAll(filepath.Join(logs, "cafe"), 0o755)
	t.Setenv("DT_PROFILE", "office")
	if p := ActiveProfile(); p != "office" {
		t.Errorf("DT_PROFILE=office without a folder, got %s", p)
	}
	if got := strings.Join(ListProfiles(), " "); got != "default cafe office work" {
		t.Errorf("profiles: %s", got)
	}
	if cfg, _, _ := LoadConfig(DefaultConfigPath()); cfg == nil || cfg.LogDir != filepath.Join(logs, "office") {
		t.Errorf("office's logs should be in %s", filepath.Join(logs, "office"))
	}

	t.Setenv("DT_PROFILE", "my home")
	if CheckDockerProfile() == nil {
		t.Error("a DT_PROFILE that isn't a name must stop the program")
	}
	if p := ActiveProfile(); p != DefaultProfile {
		t.Errorf("a bad DT_PROFILE isn't used, got %s", p)
	}

	// Profiles aren't changed from inside a container (/config is read-only).
	if _, err := CreateProfile("home", ""); err != ErrDockerProfiles {
		t.Errorf("CreateProfile: %v", err)
	}
	if err := SetActiveProfile("work"); err != ErrDockerProfiles {
		t.Errorf("SetActiveProfile: %v", err)
	}
	if err := RenameProfile("work", "job"); err != ErrDockerProfiles {
		t.Errorf("RenameProfile: %v", err)
	}
}

// Files from before Docker had profiles are named, not moved.
func TestOldDockerFiles(t *testing.T) {
	root, logs := dockerEnv(t)
	if old := OldDockerFiles(); len(old) != 0 {
		t.Fatalf("nothing old yet, got %v", old)
	}
	os.MkdirAll(root, 0o755)
	os.MkdirAll(logs, 0o755)
	os.WriteFile(filepath.Join(root, FileCore), []byte("KEEP_DAYS=30\n"), 0o644)
	os.WriteFile(filepath.Join(logs, "droptrace-2026-12-01.log.gz"), nil, 0o644)
	old := OldDockerFiles()
	if len(old) != 2 || old[0] != filepath.Join(root, FileCore) || old[1] != filepath.Join(logs, "droptrace-*") {
		t.Errorf("old files: %v", old)
	}
	platform.Packaging = ""
	if OldDockerFiles() != nil {
		t.Error("only the Docker image looks for them")
	}
}

// DT_PROFILE is the Docker image's alone.
func TestDTProfileOutsideDocker(t *testing.T) {
	profileEnv(t)
	t.Setenv("DT_PROFILE", "my home")
	if err := CheckDockerProfile(); err != nil {
		t.Errorf("DT_PROFILE isn't read outside Docker: %v", err)
	}
	if p := ActiveProfile(); p != DefaultProfile {
		t.Errorf("got %s", p)
	}
}

// uninstall --purge leaves no config folder behind: the layout file and the
// certificate go with the config (#27).
func TestRemoveConfigsLeavesNothing(t *testing.T) {
	root, _ := profileEnv(t)
	if err := SaveConfigSet(DefaultConfigPath(), map[string]string{"KEEP_DAYS": "30"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateProfile("work", ""); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{LayoutFileName, CertFileName, KeyFileName} {
		os.WriteFile(filepath.Join(root, f), []byte("x\n"), 0o600)
	}
	// The change notes beside each profile's config (#68).
	NoteInstall(ProfileConfigPath(DefaultProfile), "install", map[string]string{"KEEP_DAYS": "30"}, "test")
	NoteInstall(ProfileConfigPath("work"), "install", nil, "test")
	if err := SetActiveProfile("work"); err != nil {
		t.Fatal(err)
	}
	RemoveConfigs(DefaultConfigPath())
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		var left []string
		filepath.Walk(root, func(p string, _ os.FileInfo, _ error) error { left = append(left, p); return nil })
		t.Errorf("purge left %v", left)
	}
}
