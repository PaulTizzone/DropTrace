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

// Edition names this build, as shown by `version` and on the dashboard.
func Edition() string {
	if DefaultCommand == "viewer" {
		return "viewer"
	}
	if HasGUI && DefaultCommand == "tray" {
		return "gui"
	}
	return "cli"
}
