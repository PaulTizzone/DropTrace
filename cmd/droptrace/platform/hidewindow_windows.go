// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os/exec"
	"syscall"
)

// HideWindow keeps a console program DropTrace runs from opening a window
// (the desktop app has no console of its own).
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
