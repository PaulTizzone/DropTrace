package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if DefaultConfigPath() != "/config/droptrace.conf" {
		t.Error("DT_CONFIG must win over profiles (Docker)")
	}
}

// uninstall --purge leaves no config folder behind: the upgrade backups and
// the layout file go with the config (#27).
func TestRemoveConfigsLeavesNothing(t *testing.T) {
	root, _ := profileEnv(t)
	if err := SaveConfigSet(DefaultConfigPath(), map[string]string{"KEEP_DAYS": "30"}, true); err != nil {
		t.Fatal(err)
	}
	work, err := CreateProfile("work", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{DefaultConfigPath(), work} {
		for _, f := range ConfigPaths(p) {
			os.WriteFile(f+".v0.bak", []byte("old\n"), 0o600)
		}
	}
	for _, f := range []string{LayoutFileName, CertFileName, KeyFileName} {
		os.WriteFile(filepath.Join(root, f), []byte("x\n"), 0o600)
	}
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
