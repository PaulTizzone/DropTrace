// SPDX-License-Identifier: GPL-3.0-or-later

// Package about is what this build is: its name, version and edition.
package about

// Name is the program's name, in messages and paths.
const Name = "droptrace"

// Version is set at start from main.version, which the build sets
// (-ldflags "-X main.version=...").
var Version = "dev"

// DefaultCommand is what runs with no command given, set at start from
// main.defaultCommand: the desktop app (droptrace-gui) is built with "tray",
// the Viewer with "viewer".
var DefaultCommand = ""

// Service is set when the monitor runs as an installed service (the
// `service` command: systemd, OpenRC, runit, SysV, the Windows service
// manager or Docker), which makes it the server edition.
var Service bool

// Edition names what is running, as shown by `version`, on the dashboard and
// in the log's header: the editions are one program, told apart by how it
// was started. The Viewer and the desktop app are their own builds; the
// installed monitor is the server; anything else is the CLI.
func Edition() string {
	switch {
	case DefaultCommand == "viewer":
		return "viewer"
	case HasGUI && DefaultCommand == "tray":
		return "gui"
	case Service:
		return "server"
	}
	return "cli"
}
