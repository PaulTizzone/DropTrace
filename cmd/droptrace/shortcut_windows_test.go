// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Shortcuts are made through IShellLink, with no PowerShell.
func TestMakeShortcut(t *testing.T) {
	target, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(t.TempDir(), "DropTrace test.lnk")
	if err := makeShortcut(lnk, target, "--background"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(lnk)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 4 || b[0] != 0x4C || b[1] != 0 || b[2] != 0 || b[3] != 0 { // a .lnk starts with its header size, 0x4C
		t.Fatalf("not a shortcut file: % x", b[:min(len(b), 8)])
	}
}
