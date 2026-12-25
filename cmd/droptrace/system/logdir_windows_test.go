// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// A custom LOG_DIR may hold what DropTrace keeps there, the Diagnostics
// entries and photos too (#121), and nothing else.
func TestCheckOwnLogDir(t *testing.T) {
	photo := strings.Repeat("0a", 32) + ".jpg"
	photos := config.DiagPhotosDir
	ours := []string{"droptrace-2026-12-26.log", "droptrace-2026-12-25.log.gz", config.StatusFileName + ".tmp", config.DiagnosticsFile, config.DiagStatus,
		config.ImportedFile, config.NetworksFile, filepath.Join(photos, photo), filepath.Join(photos, photo+".tmp")}
	fill := func(files ...string) string {
		dir := t.TempDir()
		for _, f := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o700)
			if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	if err := checkOwnLogDir(fill(ours...)); err != nil {
		t.Errorf("its own files: %v", err)
	}
	for _, theirs := range []string{"notes.txt", filepath.Join(photos, "holiday.jpg"), filepath.Join(photos, "more", photo), filepath.Join("other", "x"), filepath.Join("x"+photos, photo)} {
		if err := checkOwnLogDir(fill(append(ours, theirs)...)); err == nil {
			t.Errorf("took a folder holding %s", theirs)
		}
	}
	// A junction in place of the photos folder.
	dir, away := t.TempDir(), t.TempDir()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, photos), away).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	if err := checkOwnLogDir(dir); err == nil {
		t.Error("took a folder holding a junction")
	}
}
