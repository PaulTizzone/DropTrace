// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
)

// EnvPrefix starts the environment variables that set settings (DT_KEY).
const EnvPrefix = "DT_"

// User mode: the program runs as the person, not as a system service. That's
// the desktop app in a Flatpak (or anything with DT_USER_MODE=1, for testing).
// The config and logs live in the person's own folders, the desktop app runs
// the monitor itself, pings without special rights (see netprobe/icmp_other.go), and
// nothing needs an administrator. If it can see a system service's live
// status, the app shows that instead of monitoring twice.

// AppID names the desktop app everywhere: the Flatpak, the .desktop file,
// the icon and the program name the desktop sees.
const AppID = "io.github.paultizzone.DropTrace"

// Flatpak is the desktop app in its Flatpak sandbox.
func Flatpak() bool { return os.Getenv("FLATPAK_ID") != "" }

func UserMode() bool {
	return os.Getenv("FLATPAK_ID") != "" || os.Getenv(EnvPrefix+"USER_MODE") == "1"
}

// Packaging is set by a build whose folders are fixed: "docker" for the
// Docker image (its Dockerfile builds with -X main.packaging=docker).
var Packaging string

// Docker is the Docker image's build. Its config root is /config and its log
// root /data, and DT_PROFILE picks the profile (config/profile.go).
func Docker() bool { return Packaging == "docker" }

// xdgDir is an XDG base folder: the variable if set, or the fallback in home.
func xdgDir(env, fallback string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

// ~/.config/droptrace (in a Flatpak, the app's own config folder).
func UserConfigDir() string { return filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "droptrace") }

// ~/.local/state/droptrace (in a Flatpak, the app's own state folder).
func UserStateDir() string {
	return filepath.Join(xdgDir("XDG_STATE_HOME", ".local/state"), "droptrace")
}
