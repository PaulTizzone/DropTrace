// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !linux

package main

import (
	"fmt"
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

// macOS and anything else. The program builds and its shared code runs (so
// `run` and the tests work), but installing it as a service isn't done yet.

var platformCommands = map[string]func(cfgPath string, opts []string) int{}

const platformUsage = `  (On this system the program runs in the foreground only: installing it as
   a service isn't supported here yet.)
`

func init() {
	for _, c := range []string{"install", "uninstall", "start", "stop", "restart", "service-control", "apply-config", "set", "update"} {
		name := c
		platformCommands[c] = func(string, []string) int {
			fmt.Fprintf(os.Stderr, "%s: %q isn't available on this system yet\n", about.Name, name)
			return 1
		}
	}
}

func runWarning() string { return "" }

func shortcutProblem() string { return "" }
