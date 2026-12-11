//go:build !windows && !linux

package main

import (
	"fmt"
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

// macOS and anything else. The program builds and its shared code runs (so
// `run` and the tests work), but installing it as a service isn't done yet:
// on macOS, use the scripts (scripts/macos), which install a launchd service.

var platformCommands = map[string]func(cfgPath string, opts []string) int{}

const platformUsage = `  (On this system the program runs in the foreground only. To run DropTrace
   as a service on macOS, use the scripts: see docs/scripts.md.)
`

func init() {
	for _, c := range []string{"install", "uninstall", "start", "stop", "restart", "service-control", "apply-config", "set", "update"} {
		name := c
		platformCommands[c] = func(string, []string) int {
			fmt.Fprintf(os.Stderr, "%s: %q isn't available on this system yet; use the scripts (see docs/scripts.md)\n", about.Name, name)
			return 1
		}
	}
}

func runWarning() string { return "" }

func shortcutProblem() string { return "" }
