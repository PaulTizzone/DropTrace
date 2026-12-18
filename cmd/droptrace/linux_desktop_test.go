// SPDX-License-Identifier: GPL-3.0-or-later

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
	// The stand-in for the desktop app is this test program, copied under
	// the app's name: a copy of /bin/sleep won't do, as coreutils may be one
	// program that goes by the name it's started as (Ubuntu 26.04).
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	src, err := os.Open(self)
	if err != nil {
		t.Skip(err)
	}
	defer src.Close()
	bin := filepath.Join(t.TempDir(), "droptrace-gui")
	dst, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	dst.Close()
	cmd := exec.Command(bin, "-test.run=^TestCloseRunningStandIn$")
	cmd.Env = append(os.Environ(), "DT_STAND_IN=1")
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

// TestCloseRunningStandIn is the running "desktop app" TestCloseRunning
// closes: it only waits.
func TestCloseRunningStandIn(t *testing.T) {
	if os.Getenv("DT_STAND_IN") != "1" {
		t.Skip("run by TestCloseRunning")
	}
	time.Sleep(60 * time.Second)
}
