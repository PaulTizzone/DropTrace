// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

import "os/exec"

// HideWindow: only Windows opens a window for a console program.
func HideWindow(*exec.Cmd) {}
