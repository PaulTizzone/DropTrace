// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A purge deletes the runner's own Welcome Wizard marker, and a link in
// their folders isn't followed (#68).
func TestRemoveWelcomeIn(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "droptrace")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, ".welcomed"), []byte("x\n"), 0o644)
	removeWelcomeIn(home)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the marker's folder should be gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config")); err != nil {
		t.Errorf(".config itself stays: %v", err)
	}

	// A folder with other files keeps them.
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, ".welcomed"), []byte("x\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "other"), []byte("x\n"), 0o644)
	removeWelcomeIn(home)
	if _, err := os.Stat(filepath.Join(dir, ".welcomed")); !os.IsNotExist(err) {
		t.Error("the marker should be gone")
	}
	if _, err := os.Stat(filepath.Join(dir, "other")); err != nil {
		t.Error("other files stay")
	}

	// .config as a link elsewhere: nothing there is touched.
	home2, elsewhere := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(elsewhere, "droptrace"), 0o755)
	victim := filepath.Join(elsewhere, "droptrace", ".welcomed")
	os.WriteFile(victim, []byte("x\n"), 0o644)
	os.Symlink(elsewhere, filepath.Join(home2, ".config"))
	removeWelcomeIn(home2)
	if _, err := os.Stat(victim); err != nil {
		t.Error("a linked .config was followed")
	}
}
