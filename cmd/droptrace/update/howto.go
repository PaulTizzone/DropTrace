// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"runtime"
	"sync/atomic"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// How to update each kind of install, for the dashboard's update banner and
// its More info (#81), and for `droptrace update` where it can't update
// (the Docker image, the Flatpak): one source for both.

// DockerText is how to update the Docker image.
const DockerText = `This is the Docker image: update the container from the host, not from inside it.
With Docker Compose, in the folder with docker-compose.yml:
  docker compose pull && docker compose up -d
With docker run: pull the new image, remove the container, then run your docker run command again:
  docker pull ghcr.io/paultizzone/droptrace:latest
  docker rm -f droptrace
`

// FlatpakText is how to update the Flatpak.
const FlatpakText = "This is the Flatpak: Flatpak updates it.\n  flatpak update " + platform.AppID + "\n"

const linuxText = `On the computer running DropTrace, in a terminal:
  sudo droptrace update
Or in the desktop app: Install update, in the tray menu or on the dashboard.
`

const windowsText = `On the computer running DropTrace, in PowerShell as administrator:
  droptrace update
Or in the desktop app: Install update, in the tray menu or on the dashboard.
`

// HowTo is how to update this install: its kind (docker, flatpak, linux or
// windows) and the steps, commands indented by two spaces.
type HowTo struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// InstalledByOther is the package manager that installed this DropTrace, when
// one says it did (config.InstalledBy), or "".
func InstalledByOther() string {
	switch by := config.InstalledBy(); by {
	case config.ByInstaller, config.ByMSI, config.ByExe:
		return ""
	default:
		return by
	}
}

// HowToUpdate says how to update the install this program is part of.
func HowToUpdate() HowTo {
	switch {
	case platform.Docker():
		return HowTo{"docker", DockerText}
	case platform.Flatpak():
		return HowTo{"flatpak", FlatpakText}
	case InstalledByOther() != "":
		return HowTo{"package", "DropTrace was installed with " + InstalledByOther() + ", which has to do the updating.\n"}
	case runtime.GOOS == "windows":
		return HowTo{"windows", windowsText}
	}
	return HowTo{"linux", linuxText}
}

// latest is the newest release the last check that worked found, in this
// process: the desktop app's, or the service's for the web page.
var latest atomic.Pointer[ReleaseInfo]

// Remember keeps info as the newest release heard of: each check that works
// (Check), and the preview's simulated one.
func Remember(info *ReleaseInfo) { latest.Store(info) }

// Available is the newer release the banner shows, or nil when this is the
// newest (or a development build, or nothing has been checked).
func Available() *ReleaseInfo {
	info := latest.Load()
	if info == nil || about.Version == "dev" || about.Version == "" || !NewerVersion(info.Version, about.Version) {
		return nil
	}
	return info
}
