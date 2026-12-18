// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !js

package platform

import (
	"os"
	"os/user"
	"runtime"
	"strings"
)

// ChangedBy names the person behind a save or install that runs as root or
// an administrator, for the change notes (config/changes.go): on Linux the
// person who ran pkexec or sudo, and otherwise this process's own account.
// Empty when it can't be told.
func ChangedBy() string {
	if runtime.GOOS != "windows" {
		if uid := os.Getenv("PKEXEC_UID"); uid != "" {
			if u, err := user.LookupId(uid); err == nil {
				return u.Username
			}
			return "uid " + uid
		}
		if s := os.Getenv("SUDO_USER"); s != "" && os.Geteuid() == 0 {
			return s
		}
	}
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Username)
}
