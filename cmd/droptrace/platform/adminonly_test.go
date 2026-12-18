// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !js

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A program only administrators can change passes, with its real path; one
// a user put somewhere of their own doesn't (#54).
func TestCheckAdminOnly(t *testing.T) {
	system := "/bin/sh"
	if runtime.GOOS == "windows" {
		system = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	}
	real, err := CheckAdminOnly(system)
	if err != nil {
		t.Errorf("%s: %v", system, err)
	} else if !filepath.IsAbs(real) {
		t.Errorf("%s: real path %q", system, real)
	}

	// The user's own: their temporary folder.
	dir := t.TempDir()
	mine := filepath.Join(dir, "speedtest")
	if runtime.GOOS == "windows" {
		mine += ".exe"
	}
	if err := os.WriteFile(mine, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	var na *NotAdminOnlyError
	if _, err := CheckAdminOnly(mine); !errors.As(err, &na) {
		t.Errorf("%s: %v, want it refused", mine, err)
	} else {
		t.Logf("refused: %v", err)
	}

	// A link from a system place to it doesn't help: the link is followed.
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "speedtest")
		if os.Symlink(mine, link) == nil {
			if _, err := CheckAdminOnly(link); !errors.As(err, &na) {
				t.Errorf("a link to %s: %v", mine, err)
			}
		}
	}

	if _, err := CheckAdminOnly(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing program passed")
	}
}
