// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

const (
	SvcCtrlStop         = 1
	SvcCtrlInterrogate  = 4
	SvcCtrlShutdown     = 5
	SvcCtrlPowerEvent   = 13
	SvcAcceptStop       = 0x1
	SvcAcceptShutdown   = 0x4
	SvcAcceptPower      = 0x40
	PbtAPMSuspend       = 4
	PbtAPMResumeSuspend = 7
	PbtAPMResumeAuto    = 18
)

// ---- service control (start, stop, restart) ----

func OpenService(access uint32) (scm, svc uintptr, err error) {
	// CONNECT is all opening a service needs: the web page's settings helper
	// (#80), with its write-restricted token, gets nothing more.
	scm, _, err = platform.ProcOpenSCManagerW.Call(0, 0, 0x0001) // CONNECT
	if scm == 0 {
		return 0, 0, err
	}
	svc, _, err = platform.ProcOpenServiceW.Call(scm, uintptr(unsafe.Pointer(platform.U16(platform.SvcName))), uintptr(access))
	if svc == 0 {
		platform.ProcCloseServiceHandle.Call(scm)
		return 0, 0, err
	}
	return scm, svc, nil
}

func CloseService(scm, svc uintptr) {
	platform.ProcCloseServiceHandle.Call(svc)
	platform.ProcCloseServiceHandle.Call(scm)
}

func StartService() error {
	scm, svc, err := OpenService(0x0010 | 0x0004) // SERVICE_START | QUERY_STATUS
	if err != nil {
		return err
	}
	defer CloseService(scm, svc)
	if r, _, err := platform.ProcStartServiceW.Call(svc, 0, 0); r == 0 {
		if e, ok := err.(syscall.Errno); ok && e == 1056 { // already running
			return nil
		}
		return err
	}
	return waitService(svc, platform.SvcRunning, 20*time.Second)
}

func StopService() error {
	scm, svc, err := OpenService(0x0020 | 0x0004) // SERVICE_STOP | QUERY_STATUS
	if err != nil {
		if e, ok := err.(syscall.Errno); ok && e == platform.ErrServiceNotExist {
			return nil
		}
		return err
	}
	defer CloseService(scm, svc)
	var st platform.ServiceStatus
	if r, _, err := platform.ProcControlService.Call(svc, SvcCtrlStop, uintptr(unsafe.Pointer(&st))); r == 0 {
		if e, ok := err.(syscall.Errno); ok && e == 1062 { // not running
			return nil
		}
		return err
	}
	return waitService(svc, platform.SvcStopped, 20*time.Second)
}

func waitService(svc uintptr, want uint32, max time.Duration) error {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		var st platform.ServiceStatus
		if r, _, err := platform.ProcQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st))); r == 0 {
			return err
		}
		if st.CurrentState == want {
			return nil
		}
		if want == platform.SvcRunning && st.CurrentState == platform.SvcStopped {
			return errors.New("it stopped straight away; see the Application event log (source droptrace) for why")
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("timed out waiting for the service")
}

// ---- folders and permissions ----

// Who can do what in C:\ProgramData\droptrace:
//
//	SYSTEM and Administrators: everything
//	the service (its own SID, NT SERVICE\droptrace): read the config; change the logs
//	Users: read everything (the tray app shows the logs and the config),
//	       unless LOGS_READABLE_BY is admins
//
// The service is named by its own service SID, not LocalService: other
// services share LocalService, and none of them should read the secrets or
// change the evidence. The SID belongs to the service whatever account it
// runs as (its SID type is "unrestricted", set by setServiceExtras).
//
// Nobody else can change the settings: that's why saving in the tray app
// asks for an administrator through UAC. The owner is set to Administrators
// too, so a folder someone else created before the install can't be taken
// back by them (an owner can always change the permissions).
func folderSDDLs(adminOnly bool) (data, logs string) {
	svc := platform.ServiceSID(platform.SvcName)
	data = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;" + svc + ")" + platform.SettingsACE()
	logs = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;" + svc + ")" + platform.SettingsACE()
	if !adminOnly {
		data += "(A;OICI;0x1200a9;;;BU)"
		logs += "(A;OICI;0x1200a9;;;BU)"
	}
	return data, logs
}

// readersFromFile is LOGS_READABLE_BY from the active profile's file, for
// when its config has problems: a folder set to admins is never opened up
// to every user just because a setting elsewhere is wrong.
func readersFromFile() bool {
	vals, _, _ := config.FileValues(config.DefaultConfigPath())
	return strings.EqualFold(strings.TrimSpace(vals["LOGS_READABLE_BY"]), "admins")
}

// PrepareFolders creates the data and log folders with the right permissions.
// A custom LOG_DIR elsewhere gets the same protected permissions as the
// standard one, so nobody but administrators can plant files or links in it
// for the service (or an administrator's cleanup) to follow. So it must be a
// folder for DropTrace alone: one holding anything else is refused.
func PrepareFolders(cfg *config.Config) error {
	adminOnly := readersFromFile()
	if cfg != nil {
		adminOnly = cfg.LogsAdminOnly
	}
	dataSDDL, logSDDL := folderSDDLs(adminOnly)
	if err := os.MkdirAll(config.DataDir(), 0o755); err != nil {
		return err
	}
	if err := platform.SetFolderSDDL(config.DataDir(), dataSDDL); err != nil {
		return fmt.Errorf("setting permissions on %s: %v", config.DataDir(), err)
	}
	if err := preparePending(); err != nil {
		return err
	}
	if err := prepareRequests(adminOnly); err != nil {
		return err
	}
	if cfg == nil {
		return nil
	}
	if err := os.MkdirAll(cfg.LogDir, 0o755); err != nil {
		return err
	}
	inside, _ := filepath.Rel(config.DataDir(), cfg.LogDir)
	if inside != "" && !strings.HasPrefix(inside, "..") && !filepath.IsAbs(inside) {
		// The logs folder holds every profile's: the service writes to the
		// active one's and cleans up all of them.
		if root := config.LogRoot(); cfg.LogDir != root && strings.HasPrefix(strings.ToLower(cfg.LogDir), strings.ToLower(root+`\`)) {
			// Every profile's folder and file, this one's too, then this
			// folder protected again.
			if err := setLogFolder(root, logSDDL); err != nil {
				return err
			}
			if err := platform.SetFolderSDDL(cfg.LogDir, logSDDL); err != nil {
				return fmt.Errorf("setting permissions on %s: %v", cfg.LogDir, err)
			}
			return nil
		}
		return setLogFolder(cfg.LogDir, logSDDL)
	}
	if err := checkOwnLogDir(cfg.LogDir); err != nil {
		return err
	}
	return setLogFolder(cfg.LogDir, logSDDL)
}

// setLogFolder gives a log folder its permissions, and everything already in
// it the same (#108): Windows doesn't always pass a change down by itself, so
// a switch to LOGS_READABLE_BY=admins could leave the logs readable by every
// user. Each time, so it also mends anything changed since.
func setLogFolder(dir, sddl string) error {
	if err := platform.SetFolderSDDL(dir, sddl); err != nil {
		return fmt.Errorf("setting permissions on %s: %v", dir, err)
	}
	if err := platform.InheritBelow(dir, sddl); err != nil {
		return fmt.Errorf("setting permissions in %s: %v", dir, err)
	}
	return nil
}

// LogDirProblem is what `check` says about a custom LOG_DIR that can't be
// locked down (it holds other files), or "".
func LogDirProblem(cfg *config.Config) string {
	inside, _ := filepath.Rel(config.DataDir(), cfg.LogDir)
	if inside != "" && !strings.HasPrefix(inside, "..") && !filepath.IsAbs(inside) {
		return ""
	}
	if err := checkOwnLogDir(cfg.LogDir); err != nil {
		return err.Error()
	}
	return ""
}

// checkOwnLogDir refuses a custom LOG_DIR that holds anything but DropTrace's
// own files (or holds links), since its permissions are about to be replaced.
// The one folder it may hold is the Diagnostics photos', with nothing else in it.
func checkOwnLogDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	refuse := func(name string) error {
		return fmt.Errorf("LOG_DIR %s holds %s, which isn't DropTrace's: use an empty folder (or one for DropTrace alone), as its permissions are set so only administrators and the service can change it", dir, name)
	}
	plain := func(name string) string { return strings.TrimSuffix(strings.TrimSuffix(name, ".tmp"), ".new") }
	for _, e := range entries {
		if e.Name() == config.DiagPhotosDir && e.Type() == os.ModeDir { // a real folder: a junction has other bits
			photos, err := os.ReadDir(filepath.Join(dir, e.Name()))
			if err != nil {
				return err
			}
			for _, p := range photos {
				if !p.Type().IsRegular() || !logstore.OwnPhotoFile(plain(p.Name())) {
					return refuse(filepath.Join(e.Name(), p.Name()))
				}
			}
			continue
		}
		name := plain(e.Name())
		own := logstore.OwnLogFile(name) || name == ".droptrace.pid" || name == ".droptrace.stop" // the scripts' own
		if !e.Type().IsRegular() || !own {
			return refuse(e.Name())
		}
	}
	return nil
}

// ---- shortcuts ----

func StartupShortcut() string {
	return filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs\StartUp`, "DropTrace.lnk")
}

func StartMenuShortcut() string {
	return filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`, "DropTrace.lnk")
}

// ---- profiles (config/profile.go) ----

func ProfileAdmin() bool { return platform.IsElevated() }

func AdminHint() string {
	return `Open PowerShell or Command Prompt with "Run as administrator" and try again.`
}

// prepareProfile gives a profile's log folder the service's permissions and
// points the firewall rule at its WEB_PORT.
func prepareProfile(cfg *config.Config) error {
	if err := PrepareFolders(cfg); err != nil {
		return err
	}
	return SyncFirewall(cfg)
}

// prepareLogRoot makes the standard logs folder, for the service to write to.
func prepareLogRoot() error {
	root := config.LogRoot()
	if platform.DirExists(root) {
		return nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	_, logs := folderSDDLs(readersFromFile())
	return setLogFolder(root, logs)
}

func profileServiceRunning() bool {
	st, _ := platform.QueryServiceState()
	return st == platform.SvcRunning || st == platform.SvcStartPending
}

func profileServiceStop() error  { return StopService() }
func profileServiceStart() error { return StartService() }

// SDDLAdminOnly is the updates folder: SYSTEM and Administrators only.
const SDDLAdminOnly = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// FixServiceOwnership is Linux only: the Windows service runs as LocalService
// with the folder permissions set by prepareFolders.
func FixServiceOwnership() {}

// RestrictLogUmask is Linux only: on Windows LOGS_READABLE_BY sets the
// folders' ACLs (prepareFolders), which new files inherit.
func RestrictLogUmask(*config.Config) {}

// TrayAutostarts reports whether the tray app starts at sign-in (not TRAY=0).
func TrayAutostarts() bool {
	_, err := os.Stat(StartupShortcut())
	return err == nil
}
