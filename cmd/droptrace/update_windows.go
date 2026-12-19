// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// Windows' half of `droptrace update` (update_cmd.go). An MSI install is
// updated with the release's MSI, as the tray app does it, keeping TRAY and
// SERVICE_ACCOUNT as they were (msiexec forgets them otherwise). An install
// made with `droptrace install` is updated with the bare program, or the
// portable ZIP when the tray app is installed too, and the new program
// installs itself over the old.

func updateElsewhere(info *update.ReleaseInfo) string {
	self, _ := os.Executable()
	if strings.EqualFold(filepath.Dir(self), platform.ProgramDir()) {
		return ""
	}
	return fmt.Sprintf(`This copy (%s) isn't an installed DropTrace, so it isn't updated in place.
To update an install, run the installed program as administrator:
  droptrace update
To install the latest release, in PowerShell as administrator:
  irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1 | iex
For a copy you run yourself, download droptrace-windows-%s.exe or the portable ZIP from %s
`, self, runtime.GOARCH, info.URL)
}

func updateAsAdmin() bool { return platform.NeedAdmin("update") }

func installRelease(cfgPath string, info *update.ReleaseInfo, _ updateOpts) int {
	dir, err := adminUpdatesDir()
	if err != nil {
		return updateFailedWin(info, "other", "can't make a folder for the download: %v", err)
	}
	if installedByMSI() {
		return updateWithMSI(cfgPath, info, dir)
	}
	return updateProgramFiles(cfgPath, info, dir)
}

// updateFailedWin logs why the update failed and says so.
func updateFailedWin(info *update.ReleaseInfo, reason, format string, a ...any) int {
	noteUpdateStep(engine.UpdateFailed, info.Version, reason)
	fmt.Fprintf(os.Stderr, about.Name+": "+format+"\n", a...)
	return 1
}

func updateWithMSI(cfgPath string, info *update.ReleaseInfo, dir string) int {
	if info.MSI == "" {
		return updateFailedWin(info, "missing", "DropTrace %s's release has no installer for this computer, so nothing was changed.", info.Version)
	}
	fmt.Printf("Downloading %s and checking it against the release's signed SHA256SUMS\n", info.MSIName)
	if err := update.DownloadVerified(info, dir, info.MSIName); err != nil {
		return updateFailedWin(info, update.FailReason(err), "nothing was changed: %v", err)
	}
	msi := filepath.Join(dir, info.MSIName)
	if err := checkPublisher(msi); err != nil {
		return updateFailedWin(info, "publisher", "nothing was changed: %v", err)
	}
	fmt.Println("Release signature and checksums OK")
	// The service says at its next start whether this version installed.
	at := updateNote(cfgPath, info.Version)
	log := filepath.Join(dir, "msi-install.log")
	if err := startMSIUpgrade(msi, log); err != nil {
		config.MarkUpdateReported(cfgPath, at)
		return updateFailedWin(info, "installer-start", "the installer didn't start: %v", err)
	}
	// msiexec replaces this program, so it's left to run and this exits.
	fmt.Printf("The installer is running: the service restarts on DropTrace %s in a minute or so.\n", info.Version)
	fmt.Printf("Check with: %s version   (the installer's log: %s)\n", about.Name, log)
	return 0
}

func updateProgramFiles(cfgPath string, info *update.ReleaseInfo, dir string) int {
	files := []string{about.Name + ".exe"}
	var download string
	if human.FileExists(filepath.Join(platform.ProgramDir(), platform.TrayExeName)) {
		download = "DropTrace-" + info.Version + "-" + msiArchName() + ".zip"
		files = append(files, platform.TrayExeName, "WebView2Loader.dll")
	} else {
		download = "droptrace-windows-" + runtime.GOARCH + ".exe"
	}
	fmt.Printf("Downloading %s and checking it against the release's signed SHA256SUMS\n", download)
	if err := update.DownloadVerified(info, dir, download); err != nil {
		return updateFailedWin(info, update.FailReason(err), "nothing was changed: %v", err)
	}
	stage := filepath.Join(dir, "program")
	if err := os.Mkdir(stage, 0o700); err != nil {
		return updateFailedWin(info, "other", "%v", err)
	}
	var err error
	if strings.HasSuffix(download, ".zip") {
		err = update.ExtractFiles(filepath.Join(dir, download), stage, files...)
	} else {
		err = os.Rename(filepath.Join(dir, download), filepath.Join(stage, files[0]))
	}
	if err != nil {
		return updateFailedWin(info, "other", "nothing was changed: %v", err)
	}
	for _, f := range files {
		if err == nil && strings.HasSuffix(f, ".exe") {
			err = checkPublisher(filepath.Join(stage, f))
		}
	}
	if err != nil {
		return updateFailedWin(info, "publisher", "nothing was changed: %v", err)
	}
	fmt.Println("Release signature and checksums OK")
	newExe := filepath.Join(stage, files[0])
	if err := exec.Command(newExe, "version").Run(); err != nil { // #nosec G204 G702 -- the verified release, in an admin-only staging folder
		return updateFailedWin(info, "wont-run", "nothing was changed: the downloaded program won't run on this computer (%v)", err)
	}
	// The new program installs itself, as `droptrace install` does: copied
	// into Program Files, the service pointed at it and restarted. Settings
	// and logs stay as they are.
	at := updateNote(cfgPath, info.Version)
	cmd := exec.Command(newExe, "install", "--update") // #nosec G204 -- the checked download, fixed arguments, no shell
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err = cmd.Run()
	removeAside(platform.ProgramDir())
	if err != nil {
		installerFailed(cfgPath, at, info.Version, "installer")
		fmt.Fprintf(os.Stderr, "%s: the update stopped: %v. Run %s update again, or download the release.\n", about.Name, err, about.Name)
		return 1
	}
	fmt.Printf("\n%s\n", updatedText(info.Version))
	return 0
}

// checkPublisher checks a release file's Authenticode signature once
// releases are signed (#17).
func checkPublisher(path string) error {
	if update.ReleasePublisher == "" {
		return nil
	}
	if err := update.VerifySignedBy(path, update.ReleasePublisher); err != nil {
		return fmt.Errorf("%s isn't signed by %s: %v", filepath.Base(path), update.ReleasePublisher, err)
	}
	return nil
}

func msiArchName() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "x64"
}

// adminUpdatesDir is a new folder for one update in
// C:\ProgramData\DropTrace\updates, which only administrators can change.
// Earlier updates' files are deleted first.
func adminUpdatesDir() (string, error) {
	parent := filepath.Join(config.DataDir(), "updates")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	if err := platform.SetFolderSDDL(parent, system.SDDLAdminOnly); err != nil {
		return "", fmt.Errorf("setting permissions on %s: %w", parent, err)
	}
	old, _ := filepath.Glob(filepath.Join(parent, "*"))
	for _, f := range old {
		os.RemoveAll(f)
	}
	return os.MkdirTemp(parent, "update-")
}

// startMSIUpgrade runs msiexec on a checked MSI and leaves it running. A
// plain upgrade would put TRAY and SERVICE_ACCOUNT back to their defaults,
// so it's given them as this install has them: a server stays without the
// tray app, and the service keeps its account. log, when given, is
// msiexec's verbose log.
func startMSIUpgrade(msi, log string) error {
	args := []string{"/i", msi, "/passive", "/norestart"}
	args = append(args, msiKeepProps()...)
	if log != "" {
		args = append(args, "/l*v", log)
	}
	return exec.Command(platform.SysTool("msiexec.exe"), args...).Start() // #nosec G204 G702 -- msiexec by full path, a checked MSI in an admin-only folder, fixed properties
}

// msiKeepProps is TRAY and SERVICE_ACCOUNT as this install has them: TRAY
// from the shortcut that starts the tray app at sign-in, the account from
// the service's own entry.
func msiKeepProps() []string {
	tray := "0"
	if human.FileExists(system.StartupShortcut()) {
		tray = "1"
	}
	acct, _ := platform.RegGetString(`SYSTEM\CurrentControlSet\Services\`+about.Name, "ObjectName")
	return []string{"TRAY=" + tray, "SERVICE_ACCOUNT=" + msiServiceAccount(acct)}
}

// msiServiceAccount turns the service's account into the MSI's
// SERVICE_ACCOUNT value.
func msiServiceAccount(objectName string) string {
	switch strings.ToLower(strings.TrimSpace(objectName)) {
	case `nt authority\localservice`:
		return "LocalService"
	case "localsystem", `.\localsystem`:
		return "LocalSystem"
	}
	return "Service"
}
