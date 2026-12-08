//go:build linux

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/window"
)

// ---- desktop integration: menu entry, autostart, admin prompt, icon ----

//go:embed desktop/io.github.paultizzone.DropTrace.desktop
var desktopEntry []byte

//go:embed desktop/droptrace-autostart.desktop
var autostartEntry []byte

//go:embed desktop/io.github.paultizzone.droptrace.policy
var polkitPolicy []byte

//go:embed desktop/io.github.paultizzone.DropTrace.svg
var desktopIcon []byte

const guiBinPath = "/usr/local/bin/droptrace-gui"

// desktopFiles are where the desktop app's files go, and what's in them.
// The same places on every distro and desktop (GNOME, KDE, XFCE, Cinnamon...).
func desktopFiles() map[string][]byte {
	return map[string][]byte{
		"/usr/share/applications/" + platform.AppID + ".desktop":             desktopEntry,
		"/etc/xdg/autostart/" + platform.AppID + ".desktop":                  autostartEntry,
		"/usr/share/polkit-1/actions/io.github.paultizzone.droptrace.policy": polkitPolicy,
		"/usr/share/icons/hicolor/scalable/apps/" + platform.AppID + ".svg":  desktopIcon,
		"/usr/share/icons/hicolor/128x128/apps/" + platform.AppID + ".png":   window.IconPNG(window.IconApp, 128),
		"/usr/share/icons/hicolor/48x48/apps/" + platform.AppID + ".png":     window.IconPNG(window.IconApp, 48),
	}
}

// oldDesktopFiles are the names used before the app ID, removed on install
// and uninstall.
var oldDesktopFiles = []string{
	"/usr/share/applications/droptrace.desktop",
	"/etc/xdg/autostart/droptrace.desktop",
	"/usr/share/icons/hicolor/scalable/apps/droptrace.svg",
	"/usr/share/icons/hicolor/128x128/apps/droptrace.png",
	"/usr/share/icons/hicolor/48x48/apps/droptrace.png",
}

// cmdDesktopInstall sets up the desktop app: `droptrace desktop-install`
// (as root), run by install.sh --gui after droptrace-gui is in place.
func cmdDesktopInstall(_ string, opts []string) int {
	platform.NeedRoot("desktop-install")
	if _, err := os.Stat(guiBinPath); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s isn't there: install the desktop app first (install.sh --gui)\n", about.Name, guiBinPath)
		return 1
	}
	for _, path := range oldDesktopFiles {
		os.Remove(path)
	}
	for path, data := range desktopFiles() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
	}
	refreshDesktopCaches()
	fmt.Println("Desktop app set up: DropTrace is in your applications menu, and starts in the tray when you log in.")
	// The dashboard reads the logs, which the droptrace-logs group can read.
	for _, n := range system.UpgradeLayout() {
		fmt.Println(n)
	}
	if system.ActiveLogsAdminOnly() {
		fmt.Println("Note: LOGS_READABLE_BY is admins, so only root can read the logs and the dashboard will be empty. Set LOGS_READABLE_BY=users to let the droptrace-logs group read them.")
	} else if who := os.Getenv("SUDO_USER"); who != "" {
		if err := system.EnsureServiceUser(); err == nil {
			if err := system.AddToLogGroup(who); err != nil {
				fmt.Println("Note:", err)
			} else {
				fmt.Printf("Added %s to the %s group, so the dashboard can read the logs: log out and back in once for it to take effect.\n", who, platform.LogGroup)
			}
		}
	}
	fmt.Printf("Anyone else who uses the desktop app needs: sudo usermod -aG %s <their user name>\n", platform.LogGroup)
	if window.PkexecPath() == "" {
		fmt.Println("Note: pkexec (polkit) isn't installed, so the Settings page can't save. Install polkit, or use: sudo droptrace set KEY=value")
	}
	return 0
}

// removeDesktop takes the desktop app away again (uninstall does this too).
func removeDesktop() bool {
	found := false
	for _, path := range oldDesktopFiles {
		if os.Remove(path) == nil {
			found = true
		}
	}
	for path := range desktopFiles() {
		if os.Remove(path) == nil {
			found = true
		}
	}
	if os.Remove(guiBinPath) == nil {
		found = true
	}
	if found {
		refreshDesktopCaches()
	}
	return found
}

func cmdDesktopUninstall(_ string, _ []string) int {
	platform.NeedRoot("desktop-uninstall")
	if removeDesktop() {
		fmt.Println("Desktop app removed (the service is untouched).")
	} else {
		fmt.Println("The desktop app isn't installed.")
	}
	return 0
}

func refreshDesktopCaches() {
	if _, err := exec.LookPath("update-desktop-database"); err == nil {
		exec.Command("update-desktop-database", "-q", "/usr/share/applications").Run()
	}
	if _, err := exec.LookPath("gtk-update-icon-cache"); err == nil {
		exec.Command("gtk-update-icon-cache", "-q", "-t", "-f", "/usr/share/icons/hicolor").Run()
	}
}

func init() {
	platformCommands["desktop-install"] = cmdDesktopInstall
	platformCommands["desktop-uninstall"] = cmdDesktopUninstall
}
