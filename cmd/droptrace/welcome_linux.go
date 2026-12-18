// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"os/user"
	"syscall"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// removeRunnerWelcome deletes the Welcome Wizard marker of the person running
// the purge, so the wizard shows again for them: the one behind pkexec or
// sudo, or root's own. Nobody else's: a purge doesn't reach into other
// people's folders.
func removeRunnerWelcome() {
	uid := os.Getenv("PKEXEC_UID")
	if uid == "" {
		uid = os.Getenv("SUDO_UID")
	}
	if uid == "" {
		web.RemoveOwnWelcome()
		return
	}
	if u, err := user.LookupId(uid); err == nil && u.HomeDir != "" {
		removeWelcomeIn(u.HomeDir)
	}
}

// removeWelcomeIn deletes home/.config/droptrace/.welcomed, and the folder if
// it's then empty. Run as root in someone's home: it opens each folder below
// home without following links, so a link put there can't send it elsewhere.
func removeWelcomeIn(home string) {
	const dirFlags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_CLOEXEC
	h, err := syscall.Open(home, dirFlags, 0)
	if err != nil {
		return
	}
	defer syscall.Close(h)
	cfg, err := syscall.Openat(h, ".config", dirFlags|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	defer syscall.Close(cfg)
	dt, err := syscall.Openat(cfg, web.WelcomeDirName(), dirFlags|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	defer syscall.Close(dt)
	syscall.Unlinkat(dt, web.WelcomeMarkerName) // a link here is removed, not followed
	if name, err := syscall.BytePtrFromString(web.WelcomeDirName()); err == nil {
		// unlinkat with AT_REMOVEDIR (0x200): the folder, only if it's now empty.
		syscall.Syscall(syscall.SYS_UNLINKAT, uintptr(cfg), uintptr(unsafe.Pointer(name)), 0x200) // #nosec G103 -- a NUL-terminated name for the syscall, as package syscall passes them
	}
}
