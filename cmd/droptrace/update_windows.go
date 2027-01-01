// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// installRelease is `droptrace update`'s install. The caller holds the
// update lock.
func installRelease(cfgPath string, info *update.ReleaseInfo, _ updateOpts) int {
	if installedByMSI() {
		_, log, f := updateWithMSI(cfgPath, info, updateFrom())
		if f != nil {
			return f.say(info.Version)
		}
		// msiexec replaces this program, so it's left to run and this exits.
		fmt.Printf("The installer is running: the service restarts on DropTrace %s in a minute or so.\n", info.Version)
		fmt.Printf("Check with: %s version   (the installer's log: %s)\n", about.Name, log)
		return 0
	}
	if f := updateProgramFiles(cfgPath, info, updateFrom()); f != nil {
		return f.say(info.Version)
	}
	fmt.Printf("\n%s\n", updatedText(info.Version))
	return 0
}

// say logs why the update failed and says so.
func (f *updateFailure) say(to string) int {
	f.tell(to)
	fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, f)
	return 1
}

func failedUpdate(reason, format string, a ...any) *updateFailure {
	return &updateFailure{reason: reason, err: fmt.Errorf(format, a...)}
}

// updateWithMSI downloads a release's MSI, checks it and starts it, leaving
// it to run. noted is when the note for the service's next start was left.
func updateWithMSI(cfgPath string, info *update.ReleaseInfo, from string) (noted int64, log string, f *updateFailure) {
	dir, err := adminUpdatesDir()
	if err != nil {
		return 0, "", failedUpdate("other", "can't make a folder for the download: %w", err)
	}
	if info.MSI == "" {
		return 0, "", failedUpdate("missing", "DropTrace %s's release has no installer for this computer, so nothing was changed.", info.Version)
	}
	fmt.Printf("Downloading %s and checking it against the release's signed SHA256SUMS\n", info.MSIName)
	if err := update.DownloadVerified(info, dir, info.MSIName); err != nil {
		return 0, "", failedUpdate(update.FailReason(err), "nothing was changed: %w", err)
	}
	msi := filepath.Join(dir, info.MSIName)
	if err := checkPublisher(msi); err != nil {
		return 0, "", failedUpdate("publisher", "nothing was changed: %w", err)
	}
	fmt.Println("Release signature and checksums OK")
	// The service says at its next start whether this version installed.
	at := config.NoteUpdate(cfgPath, from, info.Version, updatedBy(from))
	log = filepath.Join(dir, "msi-install.log")
	if err := startMSIUpgrade(msi, log); err != nil {
		config.MarkUpdateReported(cfgPath, at)
		return 0, "", failedUpdate("installer-start", "the installer didn't start: %w", err)
	}
	return at, log, nil
}

func updateProgramFiles(cfgPath string, info *update.ReleaseInfo, from string) *updateFailure {
	dir, err := adminUpdatesDir()
	if err != nil {
		return failedUpdate("other", "can't make a folder for the download: %w", err)
	}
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
		return failedUpdate(update.FailReason(err), "nothing was changed: %w", err)
	}
	stage := filepath.Join(dir, "program")
	if err := os.Mkdir(stage, 0o700); err != nil {
		return failedUpdate("other", "%w", err)
	}
	if strings.HasSuffix(download, ".zip") {
		err = update.ExtractFiles(filepath.Join(dir, download), stage, files...)
	} else {
		err = os.Rename(filepath.Join(dir, download), filepath.Join(stage, files[0]))
	}
	if err != nil {
		return failedUpdate("other", "nothing was changed: %w", err)
	}
	for _, f := range files {
		if err == nil && strings.HasSuffix(f, ".exe") {
			err = checkPublisher(filepath.Join(stage, f))
		}
	}
	if err != nil {
		return failedUpdate("publisher", "nothing was changed: %w", err)
	}
	fmt.Println("Release signature and checksums OK")
	newExe := filepath.Join(stage, files[0])
	out, err := exec.Command(newExe, "version").Output() // #nosec G204 G702 -- the verified release, in an admin-only staging folder
	if err != nil {
		return failedUpdate("wont-run", "nothing was changed: the downloaded program won't run on this computer (%w)", err)
	}
	if err := isVersion(versionSaid(out), info.Version); err != nil {
		return failedUpdate("check", "nothing was changed: %w", err)
	}
	// The new program installs itself, as `droptrace install` does: copied
	// into Program Files, the service pointed at it and restarted. Settings
	// and logs stay as they are.
	at := config.NoteUpdate(cfgPath, from, info.Version, updatedBy(from))
	cmd := exec.Command(newExe, "install", "--update") // #nosec G204 -- the checked download, fixed arguments, no shell
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err = cmd.Run()
	removeAside(platform.ProgramDir())
	if err != nil {
		f := failedUpdate("installer", "the update stopped: %w. Run %s update again, or download the release.", err, about.Name)
		f.cfgPath, f.noted = cfgPath, at
		return f
	}
	return nil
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
// Earlier updates' files are deleted first: the caller holds the update lock.
func adminUpdatesDir() (string, error) {
	parent, err := updatesParent()
	if err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(parent, "update-*"))
	for _, f := range old {
		os.RemoveAll(f)
	}
	return os.MkdirTemp(parent, "update-")
}

func updatesParent() (string, error) {
	parent := filepath.Join(config.DataDir(), "updates")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	if err := platform.SetFolderSDDL(parent, system.SDDLAdminOnly); err != nil {
		return "", fmt.Errorf("setting permissions on %s: %w", parent, err)
	}
	return parent, nil
}

// lockUpdates takes the lock that keeps updates one at a time: this command,
// the desktop app's Install update (install-update) and automatic updates. ok
// is false while another has it, or while Windows Installer is installing
// something: an MSI update goes on after the program that started it ends.
func lockUpdates() (unlock func(), ok bool, err error) {
	parent, err := updatesParent()
	if err != nil {
		return nil, false, err
	}
	p, err := syscall.UTF16PtrFromString(filepath.Join(parent, updateLockName))
	if err != nil {
		return nil, false, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, syscall.Errno(32)) { // ERROR_SHARING_VIOLATION
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if platform.MSIBusy() {
		syscall.CloseHandle(h)
		return nil, false, nil
	}
	return func() { syscall.CloseHandle(h) }, true, nil
}

// startMSIUpgrade runs msiexec on a checked MSI and leaves it running. A
// plain upgrade would put TRAY and SERVICE_ACCOUNT back to their defaults,
// so it's given them as this install has them: a server stays without the
// tray app, and the service keeps its account. log, when given, is
// msiexec's verbose log. Run as SYSTEM (automatic updates, an RMM), nobody's
// there to see a window, and the MSI would open the desktop app as SYSTEM.
func startMSIUpgrade(msi, log string) error {
	show := "/passive"
	if platform.RunningAsSystem() {
		show = "/qn"
	}
	args := []string{"/i", msi, show, "/norestart"}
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

// Automatic updates (update_auto.go) -------------------------------------------

func updaterMayRun() bool { return platform.RunningAsSystem() }

// installedServiceConfig is a config the service was given with --config:
// Windows' always runs the active profile.
func installedServiceConfig() string { return "" }

// startAutoInstall starts a release's MSI from the updater. It replaces this
// program, so it's left to run; msi-configure runs the updater again once the
// new version is in place (system.RunUpdateTask).
func startAutoInstall(cfgPath string, info *update.ReleaseInfo) (running bool, f *updateFailure) {
	_, _, f = updateWithMSI(cfgPath, info, config.UpdateFromAuto)
	return true, f
}

// autoInstalling says an update started at at is still being installed: its
// MSI gets a few minutes to start, and lockUpdates has seen that none is
// running now.
func autoInstalling(at time.Time) bool {
	return time.Since(at) < 5*time.Minute && installedVersion() == about.Version && update.ReadAutoState().Pending.Version != about.Version
}

func restartService() error {
	system.StopService()
	return system.StartService()
}

// installedVersion is the version of the program that's installed.
func installedVersion() string {
	return programVersion(filepath.Join(platform.ProgramDir(), about.Name+".exe"))
}
