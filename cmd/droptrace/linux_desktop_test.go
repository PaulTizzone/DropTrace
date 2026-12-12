//go:build linux

package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Uninstall closes the desktop app wherever it's still running, its
// program already deleted or not (#76).
func TestCloseRunning(t *testing.T) {
	src, err := os.Open("/bin/sleep")
	if err != nil {
		t.Skip("no /bin/sleep")
	}
	defer src.Close()
	bin := filepath.Join(t.TempDir(), "droptrace-gui")
	dst, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(dst, src)
	dst.Close()
	cmd := exec.Command(bin, "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	os.Remove(bin) // as uninstall does
	time.Sleep(100 * time.Millisecond)
	if n := closeRunning(bin); n != 1 {
		t.Errorf("closed %d, want 1", n)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		t.Error("it was still running")
	}
}
