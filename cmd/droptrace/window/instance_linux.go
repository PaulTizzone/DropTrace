// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package window

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// singleInstanceAddr is the socket the desktop app's copies meet on.
func singleInstanceAddr() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() && fi.Mode().Perm()&0o077 == 0 {
			return filepath.Join(d, "droptrace-gui.sock")
		}
	}
	return fmt.Sprintf("@droptrace-gui-%d", os.Getuid())
}

// sameUser reports whether the other end of a Unix socket runs as this user.
func sameUser(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil || cerr != nil {
		return false
	}
	return int(cred.Uid) == os.Getuid()
}
