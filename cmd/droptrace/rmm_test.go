//go:build !windows

package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The release pins DropTrace-RMM.ps1 to its MSIs: the tag and each MSI's
// SHA-256 go into the script's "Pinned release" block, keeping its CRLF line
// endings, and a script that's already pinned is refused.
func TestPinRMMScript(t *testing.T) {
	src, err := os.ReadFile("../../packaging/windows/DropTrace-RMM.ps1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "$PinnedTag = ''") {
		t.Fatal("the repository's copy must not be pinned")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "DropTrace-RMM.ps1")
	os.WriteFile(script, src, 0o644)
	msi := filepath.Join(dir, "DropTrace-v9.9.9-x64.msi")
	os.WriteFile(msi, []byte("not really an msi"), 0o644)
	run := func() error {
		return exec.Command("sh", "../../packaging/windows/pin-rmm.sh", script, "v9.9.9", msi).Run()
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(script)
	sum := sha256.Sum256([]byte("not really an msi"))
	want := fmt.Sprintf("$PinnedTag = 'v9.9.9'\r\n$PinnedMsi = @{\r\n    'DropTrace-v9.9.9-x64.msi' = '%X'\r\n}", sum)
	if !strings.Contains(string(b), want) {
		t.Errorf("pinned block not found:\n%s", want)
	}
	if strings.Count(string(b), "\n") != strings.Count(string(b), "\r\n") {
		t.Error("line endings changed")
	}
	if run() == nil {
		t.Error("pinning an already pinned script should fail")
	}
}
