// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// Linux's half of `droptrace update` (update_cmd.go). An install is
// /usr/local/bin/droptrace (the CLI and the service), and with the desktop
// app /usr/local/bin/droptrace-gui beside it. The update downloads the same
// files install.sh would, into a folder only root can open, checks them,
// then has the new program install itself as install.sh has it do: that
// keeps the settings and logs, rewrites the service's definition and
// restarts it.

// updateElsewhere says how to update a DropTrace this command doesn't: the
// Docker image, the Flatpak, or a copy that isn't the installed one. "" for
// an install it updates.
func updateElsewhere(info *update.ReleaseInfo) string {
	switch {
	case platform.Docker():
		return update.DockerText
	case platform.Flatpak():
		return update.FlatpakText
	}
	if self := selfPath(); self != platform.BinPath && self != guiBinPath {
		return fmt.Sprintf(`This copy (%s) isn't an installed DropTrace, so it isn't updated in place.
To update an install, run the installed program:
  sudo %s update
To install the latest release (or update an install made with install.sh):
  curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh -s --
For a copy you run yourself, download droptrace-linux-%s from %s
`, self, about.Name, linuxAssetArch(), info.URL)
	}
	return ""
}

func updateAsAdmin() bool {
	platform.NeedRoot("update")
	return true
}

func selfPath() string {
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	if p, err := filepath.EvalSymlinks(self); err == nil {
		return p
	}
	return self
}

// linuxAssetArch is this machine's part of the release's file names, as
// install.sh names it.
func linuxAssetArch() string {
	if runtime.GOARCH != "arm" {
		return runtime.GOARCH
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "GOARM" && strings.HasPrefix(s.Value, "6") {
				return "armv6"
			}
		}
	}
	return "armv7"
}

// installRelease is `droptrace update`'s install: it says how it went, and a
// failure ends the program.
func installRelease(cfgPath string, info *update.ReleaseInfo, _ updateOpts) int {
	if f := installFiles(cfgPath, info, updateFrom()); f != nil {
		f.tell(info.Version)
		platform.Die("%v", f)
	}
	fmt.Printf("\n%s\n", updatedText(info.Version))
	if human.FileExists(guiBinPath) && os.Getenv("PKEXEC_UID") == "" {
		fmt.Println("If the desktop app is open, quit it from the tray menu and open it again to use the new version.")
	}
	return 0
}

// installFiles downloads a release, checks it and installs it, from the
// command line, the desktop app or automatic updates (from). nil when it was
// installed. The caller holds the update lock.
func installFiles(cfgPath string, info *update.ReleaseInfo, from string) *updateFailure {
	arch := linuxAssetArch()
	core, guiName := "droptrace-linux-"+arch, "droptrace-gui-linux-"+arch
	names := []string{core}
	withGUI := human.FileExists(guiBinPath)
	if withGUI {
		names = append(names, guiName)
	}
	to := info.Version
	failed := func(reason, format string, a ...any) *updateFailure {
		return &updateFailure{reason: reason, err: fmt.Errorf(format, a...)}
	}
	dir, err := updateFolder()
	if err != nil {
		return failed("other", "can't make a folder for the download: %w", err)
	}
	defer os.RemoveAll(dir)
	say("Downloading DropTrace %s and checking it against the release's signed SHA256SUMS", info.Version)
	if err := update.DownloadVerified(info, dir, names...); err != nil {
		return failed(update.FailReason(err), "nothing was changed: %w", err)
	}
	say("Release signature and checksums OK")
	newCore := filepath.Join(dir, core)
	for _, n := range names {
		if err := os.Chmod(filepath.Join(dir, n), 0o755); err != nil {
			return failed("other", "%w", err)
		}
	}
	got, err := newRuns(newCore)
	if err != nil {
		return failed("wont-run", "nothing was changed: the downloaded program won't run on this machine (%w)", err)
	}
	if err := isVersion(got, to); err != nil {
		return failed("check", "nothing was changed: %w", err)
	}

	// The new program installs itself, as install.sh has it do: copied to
	// /usr/local/bin, the service's definition rewritten for this version
	// and the service restarted. Settings and logs stay as they are. The
	// note goes beside the config the service runs with, where it reads it.
	if installedService() {
		args := []string{"install", "--update"}
		svcCfg := cfgPath
		if cfg := installedServiceConfig(); cfg != "" {
			args = append([]string{"--config", cfg}, args...)
			svcCfg = cfg
		}
		at := config.NoteUpdate(svcCfg, from, to, updatedBy(from))
		if err := runNew(newCore, args...); err != nil {
			f := failed("installer", "the update stopped: %w. The service may still be on the old version: run %s update again, or install.sh", err, about.Name)
			f.cfgPath, f.noted = svcCfg, at
			return f
		}
	} else {
		say("Replacing %s", platform.BinPath)
		if err := platform.CopyFile(newCore, platform.BinPath, 0o755); err != nil {
			return failed("installer", "can't replace the program: %w", err)
		}
	}
	if withGUI {
		say("Updating the desktop app")
		if err := platform.CopyFile(filepath.Join(dir, guiName), guiBinPath, 0o755); err != nil {
			return failed("installer", "can't replace the desktop app: %w", err)
		}
		if err := runNew(platform.BinPath, "desktop-install", "--update"); err != nil {
			fmt.Println("warning: setting up the desktop app's menu entry:", err)
		}
	}
	return nil
}

// runNew runs the new program with this command's output. It isn't run
// through pkexec itself, even when this is, so it doesn't inherit pkexec's
// limits on what may be run (the update is what was allowed).
func runNew(bin string, args ...string) error {
	cmd := exec.Command(bin, args...) // #nosec G204 -- the checked download or the installed program, fixed arguments, no shell
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = newProgramEnv()
	return cmd.Run()
}

// newRuns checks that the downloaded program starts on this machine.
func newRuns(bin string) (string, error) {
	cmd := exec.Command(bin, "version") // #nosec G204 -- the checked download, a fixed argument, no shell
	cmd.Env = newProgramEnv()
	out, err := cmd.Output()
	return versionSaid(out), err
}

// newProgramEnv is this environment without PKEXEC_UID and SUDO_USER: from
// the desktop app's Install update (pkexec), the new program would otherwise
// take itself for one the app started through pkexec, and its guard refuses
// everything but the app's own commands, version and install included.
func newProgramEnv() []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "PKEXEC_UID=") && !strings.HasPrefix(e, "SUDO_USER=") {
			env = append(env, e)
		}
	}
	return env
}

// updatesDir holds the update folders: /var/lib/droptrace/updates. Empty
// where there's no system data folder (Docker, a user's own copy).
func updatesDir() string {
	if config.RequestsDir() == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(config.RequestsDir()), "updates")
}

// updateFolder is a new folder in /var/lib/droptrace/updates, which only
// root can open: never /tmp, where anyone could swap a file between its
// check and its use.
func updateFolder() (string, error) {
	parent := updatesDir()
	if parent == "" {
		return "", errors.New("no system data folder for the update")
	}
	if err := os.MkdirAll(filepath.Dir(parent), 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(parent, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	for _, d := range []string{filepath.Dir(parent), parent} {
		fi, err := os.Lstat(d)
		if err != nil {
			return "", err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !fi.IsDir() || !ok || st.Uid != 0 {
			return "", fmt.Errorf("%s isn't a folder of root's", d)
		}
	}
	if err := os.Chmod(parent, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(parent, "update-")
}

// lockUpdates takes the lock that keeps updates one at a time: this command,
// the desktop app's Install update (which runs it) and automatic updates. ok
// is false while another has it.
func lockUpdates() (unlock func(), ok bool, err error) {
	dir, err := updateFolder() // makes and checks the folder it's in
	if err != nil {
		return nil, false, err
	}
	os.Remove(dir)
	f, err := platform.OpenNoFollow(filepath.Join(filepath.Dir(dir), updateLockName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil { // #nosec G115 -- a file descriptor
		f.Close()
		return nil, false, nil
	}
	return func() { f.Close() }, true, nil
}

// installedService says whether install set up a service here (any init
// system's definition).
func installedService() bool {
	for _, p := range []string{platform.SystemdUnit, platform.OpenrcScript, filepath.Join(platform.RunitDir, "run"), platform.SysvScript} {
		if human.FileExists(p) {
			return true
		}
	}
	return false
}

var serviceConfigArg = regexp.MustCompile(`\bservice --config (/[A-Za-z0-9/._-]+)`)

// installedServiceConfig is the config the installed service was given with
// --config, so the update keeps it; "" when it runs the active profile.
func installedServiceConfig() string {
	for _, p := range []string{platform.SystemdUnit, platform.OpenrcScript, filepath.Join(platform.RunitDir, "run"), platform.SysvScript} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if m := serviceConfigArg.FindSubmatch(b); m != nil {
			return string(m[1])
		}
		return ""
	}
	return ""
}

// Automatic updates (update_auto.go) -------------------------------------------

func updaterMayRun() bool { return os.Geteuid() == 0 }

// startAutoInstall installs a release from the updater. running is false:
// it's done when this returns.
func startAutoInstall(cfgPath string, info *update.ReleaseInfo) (running bool, f *updateFailure) {
	return false, installFiles(cfgPath, info, config.UpdateFromAuto)
}

// autoInstalling says an update started at at is still being installed:
// never, since the updater that started it holds the lock until it's done.
func autoInstalling(time.Time) bool { return false }

func restartService() error { return system.ServiceControl("restart") }

// installedVersion is the version of the program that's installed.
func installedVersion() string { return programVersion(platform.BinPath) }
