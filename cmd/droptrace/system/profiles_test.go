// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

func TestProfileLayout(t *testing.T) {
	root, logs := profileEnv(t)
	if config.ActiveProfile() != config.DefaultProfile {
		t.Fatalf("no profile file should mean default, got %q", config.ActiveProfile())
	}
	want := filepath.Join(root, "profiles", "default", config.FileCore)
	if p := config.DefaultConfigPath(); p != want {
		t.Fatalf("default config path %q, want %q", p, want)
	}
	cfg, _, err := config.LoadConfig(config.DefaultConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "default" || cfg.LogDir != filepath.Join(logs, "default") {
		t.Errorf("default profile: got profile %q, logs %q", cfg.Profile, cfg.LogDir)
	}

	// A new profile copies another's settings, but not its LOG_DIR.
	if err := config.SaveConfigSet(config.DefaultConfigPath(), map[string]string{"KEEP_DAYS": "30", "LOG_DIR": filepath.Join(t.TempDir(), "elsewhere"), "ISP_NAME": "Aussie"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := config.CreateProfile("Work", "default"); err != nil {
		t.Fatal(err)
	}
	wcfg, _, err := config.LoadConfig(config.ProfileConfigPath("Work"))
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
		if _, err := config.CreateProfile(n, ""); err == nil {
			t.Errorf("%q should clash", n)
		}
	}
	if got := config.ListProfiles(); len(got) != 2 || got[0] != "default" || got[1] != "Work" {
		t.Errorf("profiles: %v", got)
	}

	// Switching.
	if err := config.SetActiveProfile("Work"); err != nil {
		t.Fatal(err)
	}
	if config.ActiveProfile() != "Work" || config.DefaultConfigPath() != config.ProfileConfigPath("Work") {
		t.Errorf("active %q, path %q", config.ActiveProfile(), config.DefaultConfigPath())
	}
	if !config.IsActiveConfig(config.ProfileConfigPath("Work")) || config.IsActiveConfig(config.ProfileConfigPath("default")) {
		t.Error("isActiveConfig is wrong")
	}
	if config.IsActiveConfig("/elsewhere/droptrace.conf") != true {
		t.Error("a config outside the profiles is always the active one")
	}
	// A bad or stale profile file falls back to default.
	os.WriteFile(filepath.Join(root, config.ActiveProfileFile), []byte("../../etc\n"), 0o644)
	if config.ActiveProfile() != "default" {
		t.Errorf("a bad name must mean default, got %q", config.ActiveProfile())
	}
	os.WriteFile(filepath.Join(root, config.ActiveProfileFile), []byte("Gone\n"), 0o644)
	if config.ActiveProfile() != "default" {
		t.Errorf("a missing profile must mean default, got %q", config.ActiveProfile())
	}
	os.WriteFile(filepath.Join(root, config.ActiveProfileFile), []byte("\ufeffwork\r\n"), 0o644)
	if config.ActiveProfile() != "Work" {
		t.Errorf("the file's name should match ignoring case and a BOM, got %q", config.ActiveProfile())
	}

	// Renaming the active profile moves its logs and the active-profile file.
	os.MkdirAll(filepath.Join(logs, "Work"), 0o755)
	os.WriteFile(filepath.Join(logs, "Work", "droptrace-2026-01-01.log"), []byte("x"), 0o644)
	if err := config.RenameProfile("Work", "Office"); err != nil {
		t.Fatal(err)
	}
	if config.ActiveProfile() != "Office" {
		t.Errorf("rename should follow the active profile, got %q", config.ActiveProfile())
	}
	if _, err := os.Stat(filepath.Join(logs, "Office", "droptrace-2026-01-01.log")); err != nil {
		t.Error("the logs weren't renamed with the profile")
	}
	if err := config.RenameProfile("Office", "office"); err != nil {
		t.Fatalf("changing only the case should work: %v", err)
	}
	if config.RenameProfile("default", "x") == nil {
		t.Error("default can't be renamed")
	}

	// Deleting: never default or the active one; logs only when asked.
	if DeleteProfile("default", false) == nil || DeleteProfile("office", false) == nil {
		t.Error("default and the active profile can't be deleted")
	}
	config.SetActiveProfile("default")
	if err := DeleteProfile("office", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(logs, "office", "droptrace-2026-01-01.log")); err != nil {
		t.Error("deleting a profile without --logs must keep its logs")
	}
	if config.FindProfile(root, "office") != "" {
		t.Error("the profile is still listed")
	}
}

// Another computer's settings can't turn automatic updates on here (#148):
// an imported profile keeps this install's own.
func TestProfileImportKeepsAutomaticUpdates(t *testing.T) {
	profileEnv(t)
	if err := config.SaveConfigSet(config.DefaultConfigPath(), map[string]string{"UPDATE_AUTO": "off", "UPDATE_DELAY": "7d"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := ProfileImport("Theirs", func(cfgPath, _ string) error {
		return config.SaveConfigSet(cfgPath, map[string]string{"KEEP_DAYS": "30", "UPDATE_AUTO": "all", "UPDATE_WHEN": "now", "UPDATE_DELAY": "0"}, true)
	}); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.LoadConfig(config.ProfileConfigPath("Theirs"))
	if err != nil {
		t.Fatal(err)
	}
	if a := cfg.AutoUpdate; cfg.KeepDays != 30 || a.On() || a.When.Now || a.Delay != 7*24*time.Hour {
		t.Errorf("keep %d, automatic updates %+v", cfg.KeepDays, a)
	}
}
