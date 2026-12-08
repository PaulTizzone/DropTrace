//go:build linux

package system

import (
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// TrayAutostarts reports whether the desktop app starts at log-in for everyone.
func TrayAutostarts() bool {
	_, err := os.Stat("/etc/xdg/autostart/" + platform.AppID + ".desktop")
	return err == nil
}
