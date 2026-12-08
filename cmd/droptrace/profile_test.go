package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// profileEnv points the config and log folders at temporary ones (user mode).
func profileEnv(t *testing.T) (cfgRoot, logs string) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("DT_CONFIG", "")
	t.Setenv("DT_LOG_DIR", "")
	os.Unsetenv("DT_CONFIG")
	os.Unsetenv("DT_LOG_DIR")
	return configRoot(), logRoot()
}

func TestProfileNames(t *testing.T) {
	good := []string{"Home", "work-laptop", "phone_hotspot", "a", "Cafe2", "_x", strings.Repeat("a", 32)}
	bad := []string{"", "-home", "my home", "home/x", `home\x`, "..", ".", "café", "a.b", "a:b", "CON", "lpt1", "com9", "nul", strings.Repeat("a", 33), "a*", "a?", "a\"", "<a>", "a|b"}
	for _, n := range good {
		if err := validProfileName(n); err != nil {
			t.Errorf("%q should be allowed: %v", n, err)
		}
	}
	for _, n := range bad {
		if validProfileName(n) == nil {
			t.Errorf("%q should be refused", n)
		}
	}
}

func TestProfileLayout(t *testing.T) {
	root, logs := profileEnv(t)
	if activeProfile() != defaultProfile {
		t.Fatalf("no profile file should mean default, got %q", activeProfile())
	}
	want := filepath.Join(root, "profiles", "default", fileCore)
	if p := defaultConfigPath(); p != want {
		t.Fatalf("default config path %q, want %q", p, want)
	}
	cfg, _, err := LoadConfig(defaultConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "default" || cfg.LogDir != filepath.Join(logs, "default") {
		t.Errorf("default profile: got profile %q, logs %q", cfg.Profile, cfg.LogDir)
	}

	// A new profile copies another's settings, but not its LOG_DIR.
	if err := saveConfigSet(defaultConfigPath(), map[string]string{"KEEP_DAYS": "30", "LOG_DIR": filepath.Join(t.TempDir(), "elsewhere"), "ISP_NAME": "Aussie"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := createProfile("Work", "default"); err != nil {
		t.Fatal(err)
	}
	wcfg, _, err := LoadConfig(profileConfigPath("Work"))
	if err != nil {
		t.Fatal(err)
	}
	if wcfg.KeepDays != 30 || wcfg.Service.ISP != "Aussie" {
		t.Errorf("settings weren't copied: keep %d, isp %q", wcfg.KeepDays, wcfg.Service.ISP)
	}
	if wcfg.LogDir != filepath.Join(logs, "Work") {
		t.Errorf("a copied profile must get its own logs, got %q", wcfg.LogDir)
	}
	// Names are unique ignoring case, and default is taken.
	for _, n := range []string{"work", "WORK", "default", "Default"} {
		if _, err := createProfile(n, ""); err == nil {
			t.Errorf("%q should clash", n)
		}
	}
	if got := listProfiles(); len(got) != 2 || got[0] != "default" || got[1] != "Work" {
		t.Errorf("profiles: %v", got)
	}

	// Switching.
	if err := setActiveProfile("Work"); err != nil {
		t.Fatal(err)
	}
	if activeProfile() != "Work" || defaultConfigPath() != profileConfigPath("Work") {
		t.Errorf("active %q, path %q", activeProfile(), defaultConfigPath())
	}
	if !isActiveConfig(profileConfigPath("Work")) || isActiveConfig(profileConfigPath("default")) {
		t.Error("isActiveConfig is wrong")
	}
	if isActiveConfig("/elsewhere/droptrace.conf") != true {
		t.Error("a config outside the profiles is always the active one")
	}
	// A bad or stale profile file falls back to default.
	os.WriteFile(filepath.Join(root, activeProfileFile), []byte("../../etc\n"), 0o644)
	if activeProfile() != "default" {
		t.Errorf("a bad name must mean default, got %q", activeProfile())
	}
	os.WriteFile(filepath.Join(root, activeProfileFile), []byte("Gone\n"), 0o644)
	if activeProfile() != "default" {
		t.Errorf("a missing profile must mean default, got %q", activeProfile())
	}
	os.WriteFile(filepath.Join(root, activeProfileFile), []byte("\ufeffwork\r\n"), 0o644)
	if activeProfile() != "Work" {
		t.Errorf("the file's name should match ignoring case and a BOM, got %q", activeProfile())
	}

	// Renaming the active profile moves its logs and the active-profile file.
	os.MkdirAll(filepath.Join(logs, "Work"), 0o755)
	os.WriteFile(filepath.Join(logs, "Work", "droptrace-2026-01-01.log"), []byte("x"), 0o644)
	if err := renameProfile("Work", "Office"); err != nil {
		t.Fatal(err)
	}
	if activeProfile() != "Office" {
		t.Errorf("rename should follow the active profile, got %q", activeProfile())
	}
	if _, err := os.Stat(filepath.Join(logs, "Office", "droptrace-2026-01-01.log")); err != nil {
		t.Error("the logs weren't renamed with the profile")
	}
	if err := renameProfile("Office", "office"); err != nil {
		t.Fatalf("changing only the case should work: %v", err)
	}
	if renameProfile("default", "x") == nil {
		t.Error("default can't be renamed")
	}

	// Deleting: never default or the active one; logs only when asked.
	if deleteProfile("default", false) == nil || deleteProfile("office", false) == nil {
		t.Error("default and the active profile can't be deleted")
	}
	setActiveProfile("default")
	if err := deleteProfile("office", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(logs, "office", "droptrace-2026-01-01.log")); err != nil {
		t.Error("deleting a profile without --logs must keep its logs")
	}
	if findProfile(root, "office") != "" {
		t.Error("the profile is still listed")
	}
}

func TestProfileOfOutsideConfig(t *testing.T) {
	profileEnv(t)
	if p := profileOf(filepath.Join(t.TempDir(), "droptrace.conf")); p != "" {
		t.Errorf("a config outside the profiles has no profile, got %q", p)
	}
	t.Setenv("DT_CONFIG", "/config/droptrace.conf")
	if defaultConfigPath() != "/config/droptrace.conf" {
		t.Error("DT_CONFIG must win over profiles (Docker)")
	}
}

func TestCleanupAcrossProfiles(t *testing.T) {
	_, logs := profileEnv(t)
	if _, err := createProfile("Old", ""); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	write := func(profile string, daysAgo int) {
		dir := filepath.Join(logs, profile)
		os.MkdirAll(dir, 0o755)
		day := now.AddDate(0, 0, -daysAgo).Format(dayFormat)
		os.WriteFile(filepath.Join(dir, filePrefix+day+".log"), bytes.Repeat([]byte("x"), 1000), 0o644)
	}
	for _, d := range []int{0, 1, 2} {
		write("default", d)
	}
	for _, d := range []int{3, 4, 5} {
		write("Old", d)
	}
	cfg, _, err := LoadConfig(profileConfigPath("default"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.KeepDays, cfg.DiskMinFree, cfg.MaxLogSize = 0, SizeOrPct{}, 3500
	store, _ := NewStore(cfg.LogDir)
	defer store.Close()
	r := runCleanupPass(cfg, store, now)
	// 6000 bytes over 3500: the three oldest days go, and they're all Old's.
	if len(r.Other) != 3 || len(r.Deleted) != 0 {
		t.Fatalf("expected Old's three days to go first, got own %v, other %v", r.Deleted, r.Other)
	}
	if !strings.Contains(r.Other[0], "from the profile Old") {
		t.Errorf("other profiles' deletions should name them: %q", r.Other[0])
	}
	if len(listDays(filepath.Join(logs, "Old"))) != 0 || len(store.Days()) != 3 {
		t.Error("the wrong days were deleted")
	}
	// Each profile keeps to its own KEEP_DAYS.
	if err := saveConfigSet(profileConfigPath("Old"), map[string]string{"KEEP_DAYS": "1"}, true); err != nil {
		t.Fatal(err)
	}
	write("Old", 3)
	cfg.MaxLogSize = 0
	r = runCleanupPass(cfg, store, now)
	if len(r.Other) != 1 || len(r.Deleted) != 0 {
		t.Errorf("Old's KEEP_DAYS should delete its old day only: own %v, other %v", r.Deleted, r.Other)
	}
}

// uninstall --purge leaves no config folder behind: the upgrade backups and
// the layout file go with the config (#27).
func TestRemoveConfigsLeavesNothing(t *testing.T) {
	root, _ := profileEnv(t)
	if err := saveConfigSet(defaultConfigPath(), map[string]string{"KEEP_DAYS": "30"}, true); err != nil {
		t.Fatal(err)
	}
	work, err := createProfile("work", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{defaultConfigPath(), work} {
		for _, f := range configPaths(p) {
			os.WriteFile(f+".v0.bak", []byte("old\n"), 0o600)
		}
	}
	for _, f := range []string{layoutFileName, certFileName, keyFileName} {
		os.WriteFile(filepath.Join(root, f), []byte("x\n"), 0o600)
	}
	if err := setActiveProfile("work"); err != nil {
		t.Fatal(err)
	}
	removeConfigs(defaultConfigPath())
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		var left []string
		filepath.Walk(root, func(p string, _ os.FileInfo, _ error) error { left = append(left, p); return nil })
		t.Errorf("purge left %v", left)
	}
}
