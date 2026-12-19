// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// ServiceStateText is the service's state in the same words the Windows
// service uses (running, stopped, not installed, ...), which the dashboard
// understands.
func ServiceStateText() string {
	d := serviceDetail()
	switch {
	case strings.HasPrefix(d, "running"):
		return "running"
	case strings.HasPrefix(d, "activating"):
		return "starting"
	case strings.HasPrefix(d, "deactivating"):
		return "stopping"
	case strings.HasPrefix(d, "not installed"), d == "no service":
		return "not installed"
	case strings.HasPrefix(d, "running in a container"):
		return "running"
	}
	return "stopped"
}

// Messages for whoever is watching: the journal (or the service log) catches stderr.
func LogError(text string) { fmt.Fprintln(os.Stderr, about.Name+": error: "+text) }
func LogInfo(text string)  { fmt.Fprintln(os.Stderr, about.Name+": "+text) }
func LogWarn(text string)  { fmt.Fprintln(os.Stderr, about.Name+": warning: "+text) }

// ClockStatus asks the kernel whether the clock is synchronised (this works
// in containers too).
func ClockStatus() (int, string) {
	var tx syscall.Timex
	state, err := syscall.Adjtimex(&tx)
	if err != nil {
		return -1, ""
	}
	if state == 5 /* TIME_ERROR */ || tx.Status&0x40 /* STA_UNSYNC */ != 0 {
		return 0, "the kernel reports the clock as unsynchronised (NTP)"
	}
	return 1, ""
}

// Installing as a service. Supported init systems, checked in this order:
//   systemd  (Debian, Ubuntu, Fedora, RHEL, Arch, openSUSE, most distros)
//   OpenRC   (Alpine, Gentoo, Artix-OpenRC)
//   runit    (Void, Artix-runit)
//   SysV     (Devuan, Slackware and other /etc/init.d systems)
// Anything else (or a Docker container) runs "droptrace service" itself.
//
// Whichever installer sets it up (the server's or the desktop app's),
// the service is called "droptrace" and runs /usr/local/bin/droptrace, so
// scripts and the desktop app always know where to find it.

const (
	BinPath     = "/usr/local/bin/droptrace"
	SystemdUnit = "/etc/systemd/system/" + about.Name + ".service"
	// The web page's settings helper (#80): the path unit starts the
	// oneshot service when a request arrives.
	SettingsPathUnit    = "/etc/systemd/system/" + about.Name + "-settings.path"
	SettingsServiceUnit = "/etc/systemd/system/" + about.Name + "-settings.service"
	OpenrcScript        = "/etc/init.d/" + about.Name
	SysvScript          = "/etc/init.d/" + about.Name
	RunitDir            = "/etc/sv/" + about.Name
	ServiceLog          = "/var/log/" + about.Name + ".service.log"
)

func DetectInit() string {
	if human.FileExists("/.dockerenv") || human.FileExists("/run/.containerenv") {
		return "container"
	}
	if human.FileExists("/run/systemd/system") {
		return "systemd"
	}
	if (human.FileExists("/sbin/openrc-run") || human.FileExists("/usr/sbin/openrc-run")) && human.FileExists("/run/openrc") {
		return "openrc"
	}
	if HaveCmd("sv") && (human.FileExists("/run/runit") || human.FileExists("/var/service") || human.FileExists("/etc/runit/runsvdir")) {
		return "runit"
	}
	if human.FileExists("/etc/init.d") {
		return "sysv"
	}
	return "none"
}

func HaveCmd(name string) bool { _, err := exec.LookPath(name); return err == nil }

func RunQuiet(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput() // #nosec G204 G702 -- system tools with fixed names, as root, no shell
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func NeedRoot(what string) {
	if os.Geteuid() != 0 {
		Die("%s needs root. Run it with sudo.", what)
	}
}

func CopyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst) // works even while the old copy is running
}

// serviceDetail is the service's state with how it's run, for `status`.
func serviceDetail() string {
	switch DetectInit() {
	case "container":
		return "running in a container (no service)"
	case "systemd":
		if !human.FileExists(SystemdUnit) {
			return "not installed as a service"
		}
		out, _ := exec.Command("systemctl", "is-active", about.Name).Output() // #nosec G204 -- systemctl with the service's fixed name
		en, _ := exec.Command("systemctl", "is-enabled", about.Name).Output() // #nosec G204 -- systemctl with the service's fixed name
		s := strings.TrimSpace(string(out))
		if s == "active" {
			s = "running"
		}
		return s + " (systemd, " + strings.TrimSpace(string(en)) + ")"
	case "openrc":
		if !human.FileExists(OpenrcScript) {
			return "not installed as a service"
		}
		if exec.Command("rc-service", about.Name, "status").Run() == nil { // #nosec G204 -- rc-service with the service's fixed name
			return "running (OpenRC)"
		}
		return "stopped (OpenRC)"
	case "runit":
		out, _ := exec.Command("sv", "status", about.Name).Output() // #nosec G204 -- sv with the service's fixed name
		s := strings.TrimSpace(string(out))
		if strings.HasPrefix(s, "run:") {
			return "running (runit)"
		}
		if s == "" {
			return "not installed as a service"
		}
		return "stopped (runit)"
	case "sysv":
		if !human.FileExists(SysvScript) {
			return "not installed as a service"
		}
		if exec.Command(SysvScript, "status").Run() == nil {
			return "running (SysV)"
		}
		return "stopped (SysV)"
	}
	return "no service"
}

// WiredOrWifi says how this machine reaches the internet: the interface
// given, or the one with the default route.
func WiredOrWifi(iface string) string {
	if iface == "" {
		b, err := os.ReadFile("/proc/net/route")
		if err != nil {
			return ""
		}
		for _, l := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(l)
			if len(f) > 2 && f[1] == "00000000" {
				iface = f[0]
				break
			}
		}
	}
	if iface == "" {
		return ""
	}
	if _, err := os.Stat("/sys/class/net/" + iface + "/wireless"); err == nil {
		return "Wi-Fi (" + iface + ")"
	}
	return "wired (" + iface + ")"
}
