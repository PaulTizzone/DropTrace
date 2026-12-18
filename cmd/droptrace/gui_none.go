// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !(linux && gui && cgo)

package main

import (
	"fmt"
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

func init() {
	platformCommands["tray"] = func(string, []string) int {
		fmt.Fprintf(os.Stderr, "%s: this is the %s edition, which has no desktop app. Install the GUI edition (droptrace-gui) for that.\n", about.Name, about.Edition())
		return 1
	}
}
