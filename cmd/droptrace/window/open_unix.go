// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package window

import (
	"os"
	"os/exec"
	"runtime"
)

func hasDisplay() bool { return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" }

func OpenURL(u string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", u).Start() // #nosec G204 -- an argument vector, no shell
	}
	return exec.Command("xdg-open", u).Start() // #nosec G204 -- an argument vector, no shell
}
