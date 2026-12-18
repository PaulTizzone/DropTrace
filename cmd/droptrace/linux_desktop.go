// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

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

// cmdDesktopInstall sets up the desktop app: `droptrace desktop-install`
// (as root), run by install.sh --gui after droptrace-gui is in place.
func cmdDesktopInstall(_ string, opts []string) int {
	platform.NeedRoot("desktop-install")
	if _, err := os.Stat(guiBinPath); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s isn't there: install the desktop app first (install.sh --gui)\n", about.Name, guiBinPath)
		return 1
	}
	if err := system.CheckLayout(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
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
	if len(opts) == 1 && opts[0] == "--update" { // `droptrace update`: the files above only
		return 0
	}
	fmt.Println("Desktop app set up: DropTrace is in your applications menu, and starts in the tray when you log in.")
	// The dashboard reads the logs, which the droptrace-logs group can read.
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
	fmt.Printf("Anyone else who uses the desktop app presses Give access in it, or runs sudo %s logs-access, then logs out and back in once.\n", about.Name)
	if window.PkexecPath() == "" {
		fmt.Println("Note: pkexec (polkit) isn't installed, so the Settings page can't save. Install polkit, or use: sudo droptrace set KEY=value")
	}
	return 0
}

// removeDesktop takes the desktop app away again (uninstall does this too),
// closing it wherever it's open: left running, it would stay in the tray with
// its program gone (#76). closed is how many were open.
func removeDesktop() (found bool, closed int) {
	closed = closeRunning(guiBinPath)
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
	return found || closed > 0, closed
}

// closeRunning asks every running copy of a program (anyone's: the desktop
// app's at guiBinPath) to close, even once its file is deleted. Run as root,
// which may read every process's program.
func closeRunning(bin string) int {
	ents, _ := os.ReadDir("/proc")
	n := 0
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		exe, err := os.Readlink(filepath.Join("/proc", e.Name(), "exe"))
		if err != nil || (exe != bin && exe != bin+" (deleted)") {
			continue
		}
		if syscall.Kill(pid, syscall.SIGTERM) == nil {
			n++
		}
	}
	return n
}

func cmdDesktopUninstall(_ string, _ []string) int {
	platform.NeedRoot("desktop-uninstall")
	if found, closed := removeDesktop(); found {
		if closed > 0 {
			fmt.Println("Closed the desktop app where it was open.")
		}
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
