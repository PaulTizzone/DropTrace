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

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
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

func installRelease(cfgPath string, info *update.ReleaseInfo, _ updateOpts) int {
	arch := linuxAssetArch()
	core, guiName := "droptrace-linux-"+arch, "droptrace-gui-linux-"+arch
	names := []string{core}
	withGUI := human.FileExists(guiBinPath)
	if withGUI {
		names = append(names, guiName)
	}
	to := info.Version
	dir, err := updateFolder()
	if err != nil {
		updateFailed(to, "other", "can't make a folder for the download: %v", err)
	}
	defer os.RemoveAll(dir)
	say("Downloading DropTrace %s and checking it against the release's signed SHA256SUMS", info.Version)
	if err := update.DownloadVerified(info, dir, names...); err != nil {
		updateFailed(to, update.FailReason(err), "nothing was changed: %v", err)
	}
	say("Release signature and checksums OK")
	newCore := filepath.Join(dir, core)
	for _, n := range names {
		if err := os.Chmod(filepath.Join(dir, n), 0o755); err != nil {
			updateFailed(to, "other", "%v", err)
		}
	}
	if err := newRuns(newCore); err != nil {
		updateFailed(to, "wont-run", "nothing was changed: the downloaded program won't run on this machine (%v)", err)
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
		at := updateNote(svcCfg, to)
		if err := runNew(newCore, args...); err != nil {
			installerFailed(svcCfg, at, to, "installer")
			platform.Die("the update stopped: %v. The service may still be on the old version: run %s update again, or install.sh", err, about.Name)
		}
	} else {
		say("Replacing %s", platform.BinPath)
		if err := platform.CopyFile(newCore, platform.BinPath, 0o755); err != nil {
			platform.Die("can't replace the program: %v", err)
		}
	}
	if withGUI {
		say("Updating the desktop app")
		if err := platform.CopyFile(filepath.Join(dir, guiName), guiBinPath, 0o755); err != nil {
			platform.Die("can't replace the desktop app: %v", err)
		}
		if err := runNew(platform.BinPath, "desktop-install", "--update"); err != nil {
			fmt.Println("warning: setting up the desktop app's menu entry:", err)
		}
	}
	fmt.Printf("\n%s\n", updatedText(info.Version))
	if withGUI && os.Getenv("PKEXEC_UID") == "" {
		fmt.Println("If the desktop app is open, quit it from the tray menu and open it again to use the new version.")
	}
	return 0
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
func newRuns(bin string) error {
	cmd := exec.Command(bin, "version") // #nosec G204 -- the checked download, a fixed argument, no shell
	cmd.Env = newProgramEnv()
	return cmd.Run()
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
