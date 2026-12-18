// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSingleInstanceSocketIsPrivate(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if got := singleInstanceAddr(); got != filepath.Join(dir, "droptrace-gui.sock") {
		t.Errorf("with a private XDG_RUNTIME_DIR: %q", got)
	}
	os.Chmod(dir, 0o755)
	if got := singleInstanceAddr(); !strings.HasPrefix(got, "@") {
		t.Errorf("a shared XDG_RUNTIME_DIR was used: %q", got)
	}
	os.Chmod(dir, 0o700)
	ln, err := net.Listen("unix", singleInstanceAddr())
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Close()
		}
	}()
	c, err := net.Dial("unix", singleInstanceAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !sameUser(c) {
		t.Error("our own socket doesn't count as the same user")
	}
}
