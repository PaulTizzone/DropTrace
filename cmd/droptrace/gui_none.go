//go:build !windows && !(linux && gui && cgo)

package main

import (
	"fmt"
	"os"
)

// Builds without the desktop app: the CLI and server editions, and macOS for
// now. The Linux desktop app is built with -tags gui (see gui_linux.go).

const hasGUI = false

func init() {
	platformCommands["tray"] = func(string, []string) int {
		fmt.Fprintf(os.Stderr, "%s: this is the %s edition, which has no desktop app. Install the GUI edition (droptrace-gui) for that.\n", progName, edition())
		return 1
	}
}
