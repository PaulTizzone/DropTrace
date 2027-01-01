// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/backend"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/window"
)

// The Windows service, and the commands that install, control and configure
// it. The MSI installer (installer/) does the same install steps through
// Windows Installer, calling msi-configure and msi-purge for the parts
// Windows Installer can't do by itself (writing the config, folder permissions).

var platformCommands = map[string]func(cfgPath string, opts []string) int{
	"service":            cmdService,
	"install":            cmdInstall,
	"uninstall":          cmdUninstall,
	"start":              func(_ string, _ []string) int { return cmdServiceControl("start") },
	"stop":               func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"restart":            func(_ string, _ []string) int { return cmdServiceControl("restart") },
	"on":                 func(_ string, _ []string) int { return cmdServiceControl("start") }, // the scripts' words
	"off":                func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"service-control":    func(_ string, o []string) int { return cmdServiceControl(strings.Join(o, "")) },
	"apply-config":       cmdApplyConfig,
	"settings-service":   cmdSettingsService,
	"set":                cmdSet,
	"msi-configure":      cmdMSIConfigure,
	"msi-purge":          cmdMSIPurge,
	"msi-forget-welcome": cmdMSIForgetWelcome,
	"msi-remove":         cmdMSIRemove,
	"install-update":     cmdInstallUpdate,
	"update":             cmdUpdate,
	"tray":               window.CmdTray,
}

// ---- running as a service ----

var svcState struct {
	sync.Mutex
	handle  uintptr
	status  platform.ServiceStatus
	stop    chan struct{}
	cfgPath string
	runner  *backend.Runner
}

type serviceTableEntry struct {
	name *uint16
	proc uintptr
}

var (
	serviceMainCallback = syscall.NewCallback(serviceMain)
	ctlHandlerCallback  = syscall.NewCallback(serviceCtlHandler)
)

// cmdService is what the Service Control Manager runs.
func cmdService(cfgPath string, _ []string) int {
	svcState.cfgPath = cfgPath
	svcState.stop = make(chan struct{})
	table := []serviceTableEntry{{platform.U16(platform.SvcName), serviceMainCallback}, {nil, 0}}
	r, _, err := platform.ProcStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
	if r == 0 {
		fmt.Fprintf(os.Stderr, "%s: the service command is for Windows to run, not for typing in (%v). Use `run` to try it in this window.\n", about.Name, err)
		return 1
	}
	return 0
}

func setServiceState(state, accepts, exitCode uint32) {
	svcState.Lock()
	defer svcState.Unlock()
	// The checkpoint counts up through a start or a stop (so Windows sees
	// progress), and is 0 otherwise.
	checkpoint := uint32(0)
	if state == platform.SvcStartPending || state == platform.SvcStopPending {
		checkpoint = svcState.status.CheckPoint + 1
	}
	svcState.status = platform.ServiceStatus{ServiceType: 0x10, CurrentState: state, ControlsAccepted: accepts, CheckPoint: checkpoint}
	if exitCode != 0 {
		svcState.status.Win32ExitCode = 1066 // ERROR_SERVICE_SPECIFIC_ERROR
		svcState.status.ServiceSpecificExitCode = exitCode
	}
	if checkpoint != 0 {
		svcState.status.WaitHint = 10000
	}
	platform.ProcSetServiceStatus.Call(svcState.handle, uintptr(unsafe.Pointer(&svcState.status)))
}

func serviceMain(argc uint32, argv uintptr) uintptr {
	h, _, _ := platform.ProcRegisterServiceCtrlHandlerExW.Call(uintptr(unsafe.Pointer(platform.U16(platform.SvcName))), ctlHandlerCallback, 0)
	if h == 0 {
		return 0
	}
	svcState.Lock()
	svcState.handle = h
	svcState.Unlock()
	setServiceState(platform.SvcStartPending, 0, 0)

	cfg, warnings, err := config.LoadConfig(svcState.cfgPath)
	if err != nil {
		platform.LogError("The service can't start because the settings have problems:\n" + err.Error() + "\n\nFix them in the tray app's Settings page, or in " + svcState.cfgPath)
		setServiceState(platform.SvcStopped, 0, 1)
		return 0
	}
	config.ApplyTimezone(cfg)
	r, err := backend.StartMonitor(cfg)
	if err != nil {
		platform.LogError("The service can't start: " + err.Error())
		setServiceState(platform.SvcStopped, 0, 2)
		return 0
	}
	svcState.Lock()
	svcState.runner = r
	svcState.Unlock()
	for _, w := range warnings {
		r.Store.System(time.Now(), "WARNING config: "+w)
	}
	platform.LogInfo(fmt.Sprintf("DropTrace %s started. Logging to %s.", about.Version, cfg.LogDir))
	setServiceState(platform.SvcRunning, system.SvcAcceptStop|system.SvcAcceptShutdown|system.SvcAcceptPower, 0)

	<-svcState.stop
	setServiceState(platform.SvcStopPending, 0, 0)
	r.Stop()
	platform.LogInfo("DropTrace stopped.")
	setServiceState(platform.SvcStopped, 0, 0)
	return 0
}

func serviceCtlHandler(ctl, evType, evData, ctx uintptr) uintptr {
	switch ctl {
	case system.SvcCtrlStop, system.SvcCtrlShutdown:
		svcState.Lock()
		select {
		case <-svcState.stop:
		default:
			close(svcState.stop)
		}
		svcState.Unlock()
	case system.SvcCtrlPowerEvent:
		svcState.Lock()
		r := svcState.runner
		svcState.Unlock()
		if r != nil {
			// Not on Windows' own thread: the monitor may be busy for a moment,
			// and Windows expects this handler back at once.
			now := time.Now()
			switch evType {
			case system.PbtAPMSuspend:
				go r.Mon.Suspend(now)
			case system.PbtAPMResumeAuto, system.PbtAPMResumeSuspend:
				go r.Mon.Resume(now)
			}
		}
	case system.SvcCtrlInterrogate:
		svcState.Lock()
		platform.ProcSetServiceStatus.Call(svcState.handle, uintptr(unsafe.Pointer(&svcState.status)))
		svcState.Unlock()
	}
	return 0 // NO_ERROR
}

func cmdServiceControl(what string) int {
	if !platform.NeedAdmin("controlling the service") {
		return 1
	}
	var err error
	switch what {
	case "start":
		err = system.StartService()
	case "stop":
		err = system.StopService()
	case "restart":
		if err = system.StopService(); err == nil {
			err = system.StartService()
		}
	default:
		fmt.Fprintln(os.Stderr, "use start, stop or restart")
		return 1
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: couldn't %s the service: %v\n", about.Name, what, err)
		return 1
	}
	fmt.Printf("Service: %s\n", platform.ServiceStateText())
	return 0
}

const (
	regSZ       = 1
	regExpandSZ = 2
	regDWORD    = 4
)

const (
	eventSourceKey = `SYSTEM\CurrentControlSet\Services\EventLog\Application\` + about.Name
	uninstallKey   = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\` + about.Name
	envKey         = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	eventMsgFile   = `%SystemRoot%\Microsoft.NET\Framework64\v4.0.30319\EventLogMessages.dll`
)

func registerEventSource() {
	platform.RegSet(eventSourceKey, "EventMessageFile", regExpandSZ, eventMsgFile)
	platform.RegSet(eventSourceKey, "TypesSupported", regDWORD, uint32(7))
}

func addToPath(dir string) {
	cur, _ := platform.RegGetString(envKey, "Path")
	for _, p := range strings.Split(cur, ";") {
		if strings.EqualFold(strings.TrimRight(p, `\`), strings.TrimRight(dir, `\`)) {
			return
		}
	}
	if cur != "" && !strings.HasSuffix(cur, ";") {
		cur += ";"
	}
	platform.RegSet(envKey, "Path", regExpandSZ, cur+dir)
	broadcastEnvChange()
}

func removeFromPath(dir string) {
	cur, err := platform.RegGetString(envKey, "Path")
	if err != nil {
		return
	}
	var keep []string
	for _, p := range strings.Split(cur, ";") {
		if p != "" && !strings.EqualFold(strings.TrimRight(p, `\`), strings.TrimRight(dir, `\`)) {
			keep = append(keep, p)
		}
	}
	platform.RegSet(envKey, "Path", regExpandSZ, strings.Join(keep, ";"))
	broadcastEnvChange()
}

func broadcastEnvChange() {
	var res uintptr
	procSendMessageTimeoutW := platform.ModUser32.NewProc("SendMessageTimeoutW")
	procSendMessageTimeoutW.Call(0xffff, 0x001A, 0, uintptr(unsafe.Pointer(platform.U16("Environment"))), 0x0002, 3000, uintptr(unsafe.Pointer(&res)))
}

// makeShortcut is in shortcut_windows.go.

// ---- install and uninstall without the MSI ----

func installedByMSI() bool {
	_, err := os.Stat(filepath.Join(platform.ProgramDir(), "installed-by-msi.txt"))
	return err == nil
}

func cmdInstall(cfgPath string, opts []string) int {
	if !platform.NeedAdmin("install") {
		return 1
	}
	if installedByMSI() {
		fmt.Println("DropTrace was installed with the MSI installer. To change it, run the MSI again (or use Apps & features).")
		return 1
	}
	overrides := map[string]string{}
	tray, updating := true, false
	opts = installFlags(cfgPath, opts, overrides)
	for _, o := range opts {
		switch o {
		case "--no-tray":
			tray = false
			continue
		case "--update": // run by `droptrace update`: asks nothing, keeps the tray as it was, notes an update
			updating = true
			continue
		}
		k, v, ok := strings.Cut(o, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !ok || !config.IsKnownKey(k) {
			fmt.Fprintf(os.Stderr, "%s: %q isn't KEY=value with a known setting\n", about.Name, o)
			return 1
		}
		overrides[k] = v
	}
	// Only the MSI's installs update themselves (#148).
	if v := strings.TrimSpace(overrides["UPDATE_AUTO"]); v != "" && !strings.EqualFold(v, config.AutoOff) {
		fmt.Fprintf(os.Stderr, "%s: automatic updates need the Windows installer (the MSI), so UPDATE_AUTO can't be set here\n", about.Name)
		return 1
	}
	self, _ := os.Executable()
	dir := platform.ProgramDir()
	fmt.Println("Installing to", dir)
	system.StopService()
	killTray()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "can't create", dir, err)
		return 1
	}
	if updating {
		tray = human.FileExists(system.StartupShortcut())
	}
	exe := filepath.Join(dir, about.Name+".exe")
	for _, f := range []string{about.Name + ".exe", platform.TrayExeName, "WebView2Loader.dll"} {
		src := filepath.Join(filepath.Dir(self), f)
		if _, err := os.Stat(src); err != nil {
			if f == about.Name+".exe" {
				src = self
			} else {
				continue
			}
		}
		if dst := filepath.Join(dir, f); !strings.EqualFold(src, dst) {
			restore := func() {}
			if updating { // the old droptrace.exe is running `update`: Windows renames a running program but won't replace it
				var err error
				if restore, err = moveAside(dst); err != nil {
					fmt.Fprintln(os.Stderr, "replacing", f, "failed:", err)
					return 1
				}
			}
			if err := platform.CopyFile(src, dst); err != nil {
				restore()
				fmt.Fprintln(os.Stderr, "copying", f, "failed:", err)
				return 1
			}
		}
	}
	how := config.ChangeUpdate
	if !updating {
		how = config.ChangeInstall
		askUpdateCheckAtInstall(cfgPath, overrides)
		askWebLoginAtInstall(cfgPath, overrides)
	}
	if code := configure(cfgPath, overrides, "", how); code != 0 {
		return code
	}
	record := config.WriteInstalledBy
	if updating {
		record = config.KeepInstalledBy
	}
	if err := record(config.ByExe); err != nil {
		fmt.Fprintln(os.Stderr, "warning: couldn't note how DropTrace was installed:", err)
	}
	if cfg, _, err := config.LoadConfig(cfgPath); err == nil {
		if err := system.SyncFirewall(cfg); err != nil {
			fmt.Fprintln(os.Stderr, "warning:", err)
		} else if line := web.WebPageLine(cfg); line != "" {
			fmt.Println(line)
		}
	}
	registerEventSource()
	if err := createOrUpdateService(exe, svcAccount); err != nil {
		fmt.Fprintln(os.Stderr, "creating the service failed:", err)
		return 1
	}
	if err := system.InstallSettingsService(exe); err != nil {
		fmt.Fprintln(os.Stderr, "warning: the web page's settings helper wasn't set up, so the web page can't save:", err)
	}
	addToPath(dir)
	platform.RegSet(uninstallKey, "DisplayName", regSZ, "DropTrace")
	platform.RegSet(uninstallKey, "DisplayVersion", regSZ, about.Version)
	platform.RegSet(uninstallKey, "Publisher", regSZ, "DropTrace (github.com/PaulTizzone)")
	platform.RegSet(uninstallKey, "InstallLocation", regSZ, dir)
	platform.RegSet(uninstallKey, "UninstallString", regSZ, `"`+exe+`" uninstall`)
	platform.RegSet(uninstallKey, "DisplayIcon", regSZ, filepath.Join(dir, platform.TrayExeName))
	platform.RegSet(uninstallKey, "NoModify", regDWORD, uint32(1))
	platform.RegSet(uninstallKey, "NoRepair", regDWORD, uint32(1))
	trayExe := filepath.Join(dir, platform.TrayExeName)
	if _, err := os.Stat(trayExe); err == nil {
		if err := makeShortcut(system.StartMenuShortcut(), trayExe, ""); err != nil {
			fmt.Fprintln(os.Stderr, "warning: the Start menu shortcut wasn't made:", err)
		}
		if tray {
			if err := makeShortcut(system.StartupShortcut(), trayExe, "--background"); err != nil {
				fmt.Fprintln(os.Stderr, "warning: the shortcut that starts the tray app at sign-in wasn't made:", err)
			}
		}
	}
	if err := system.StartService(); err != nil {
		fmt.Fprintln(os.Stderr, "the service didn't start:", err)
		return 1
	}
	fmt.Println("Installed and running. Open \"DropTrace\" from the Start menu to see the dashboard.")
	if cfg, _, _ := config.LoadConfig(cfgPath); cfg != nil {
		if w := utcWarning(cfg); w != "" {
			fmt.Println("\nWarning: " + w)
		}
	}
	return 0
}

// svcAccount is the account the service runs as: its own virtual account,
// with the same low privileges as LocalService but shared with no other
// service (the MSI's SERVICE_ACCOUNT can choose another).
const svcAccount = `NT SERVICE\droptrace`

// createOrUpdateService makes the service, or updates it when it's there.
// The password is NULL: a virtual account such as NT SERVICE\droptrace has
// none, and CreateService refuses one given as "" (#84).
func createOrUpdateService(exe, account string) error {
	scm, _, err := platform.ProcOpenSCManagerW.Call(0, 0, 0xF003F) // SC_MANAGER_ALL_ACCESS
	if scm == 0 {
		return err
	}
	defer platform.ProcCloseServiceHandle.Call(scm)
	bin := `"` + exe + `" service`
	deps := append(platform.Utf16z("Tcpip"), 0) // a double-NUL-terminated list
	svc, _, _ := platform.ProcOpenServiceW.Call(scm, uintptr(unsafe.Pointer(platform.U16(platform.SvcName))), 0xF01FF)
	if svc == 0 {
		svc, _, err = platform.ProcCreateServiceW.Call(scm, uintptr(unsafe.Pointer(platform.U16(platform.SvcName))), uintptr(unsafe.Pointer(platform.U16(platform.SvcDisplayName))),
			0xF01FF, 0x10, 2, 1, // SERVICE_ALL_ACCESS, WIN32_OWN_PROCESS, AUTO_START, ERROR_NORMAL
			uintptr(unsafe.Pointer(platform.U16(bin))), 0, 0, uintptr(unsafe.Pointer(&deps[0])),
			uintptr(unsafe.Pointer(platform.U16(account))), 0)
		if svc == 0 {
			return err
		}
	} else {
		// Installed again: the program's path or the account may have changed.
		const noChange = 0xFFFFFFFF // SERVICE_NO_CHANGE
		if r, _, err := platform.ProcChangeServiceConfigW.Call(svc, noChange, noChange, noChange,
			uintptr(unsafe.Pointer(platform.U16(bin))), 0, 0, uintptr(unsafe.Pointer(&deps[0])),
			uintptr(unsafe.Pointer(platform.U16(account))), 0, 0); r == 0 {
			platform.ProcCloseServiceHandle.Call(svc)
			return err
		}
	}
	defer platform.ProcCloseServiceHandle.Call(svc)
	setServiceExtras(svc)
	return nil
}

// setServiceExtras sets the description and "restart on failure".
func setServiceExtras(svc uintptr) {
	desc := struct{ d *uint16 }{platform.U16(platform.SvcDescription)}
	platform.ProcChangeServiceConfig2W.Call(svc, 1, uintptr(unsafe.Pointer(&desc))) // SERVICE_CONFIG_DESCRIPTION
	type scAction struct{ Type, Delay uint32 }
	actions := []scAction{{1, 10000}, {1, 30000}, {1, 60000}} // restart after 10s, 30s, 60s
	fa := struct {
		ResetPeriod uint32
		RebootMsg   *uint16
		Command     *uint16
		Count       uint32
		Actions     *scAction
	}{ResetPeriod: 86400, Count: uint32(len(actions)), Actions: &actions[0]} // #nosec G115 -- a few restart actions
	platform.ProcChangeServiceConfig2W.Call(svc, 2, uintptr(unsafe.Pointer(&fa))) // SERVICE_CONFIG_FAILURE_ACTIONS
	// The service's own SID (NT SERVICE\droptrace) in its token, whatever
	// account it runs as: the folders' permissions name that SID.
	sid := struct{ Type uint32 }{1}                                                // SERVICE_SID_TYPE_UNRESTRICTED
	platform.ProcChangeServiceConfig2W.Call(svc, 5, uintptr(unsafe.Pointer(&sid))) // SERVICE_CONFIG_SERVICE_SID_INFO
}

func deleteService() error {
	scm, svc, err := system.OpenService(0x00010000) // DELETE
	if err != nil {
		if e, ok := err.(syscall.Errno); ok && e == platform.ErrServiceNotExist {
			return nil
		}
		return err
	}
	defer system.CloseService(scm, svc)
	if r, _, err := platform.ProcDeleteService.Call(svc); r == 0 {
		return err
	}
	return nil
}

func cmdUninstall(cfgPath string, opts []string) int {
	if !platform.NeedAdmin("uninstall") {
		return 1
	}
	purge := len(opts) > 0 && opts[0] == "--purge"
	if installedByMSI() {
		fmt.Println("DropTrace was installed with the MSI installer: remove it in Apps & features, or with msiexec /x.")
		return 1
	}
	system.StopService()
	if err := deleteService(); err != nil {
		fmt.Fprintln(os.Stderr, "removing the service failed:", err)
	}
	system.RemoveSettingsService()
	forgetUpdates()
	killTray()
	os.Remove(system.StartupShortcut())
	os.Remove(system.StartMenuShortcut())
	platform.RegDeleteTree(eventSourceKey)
	platform.RegDeleteTree(uninstallKey)
	system.SyncFirewall(nil)
	dir := platform.ProgramDir()
	removeFromPath(dir)
	if purge {
		purgeData()
		cmdMSIForgetWelcome("", nil) // the account running this only
		fmt.Println("Deleted the config and logs.")
	} else {
		fmt.Printf("Kept the config and logs in %s (uninstall --purge deletes them).\n", config.DataDir())
	}
	// This program may be running from the folder being removed: whatever
	// can't be deleted now (this program) goes when Windows next starts.
	// (Not a "wait, then delete" command left running: EDR tools rightly
	// read that as malware cleaning up after itself.)
	if removeAllOrOnReboot(dir) {
		fmt.Printf("Some of %s is still in use; Windows removes it at the next restart.\n", dir)
	}
	fmt.Println("Uninstalled.")
	return 0
}

// removeAllOrOnReboot deletes a folder, and asks Windows to delete at the
// next restart whatever is in use now. It says whether anything was left.
func removeAllOrOnReboot(dir string) (later bool) {
	var dirs []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if os.Remove(p) != nil && moveOnReboot(p) == nil { // #nosec G122 -- the program folder, which only administrators can write
			later = true
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- { // innermost first
		if os.Remove(dirs[i]) != nil && moveOnReboot(dirs[i]) == nil {
			later = true
		}
	}
	return later
}

var procMoveFileExW = platform.ModKernel32.NewProc("MoveFileExW")

// moveAside renames a file that may be running out of the way, so a new
// copy can take its name, and deletes it now if it can or else at the next
// restart. restore puts it back, for when the new copy can't be written.
func moveAside(path string) (restore func(), err error) {
	old := fmt.Sprintf("%s.old-%d", path, time.Now().UnixNano())
	if err := os.Rename(path, old); err != nil {
		if os.IsNotExist(err) {
			return func() {}, nil
		}
		return nil, err
	}
	return func() { os.Rename(old, path) }, nil
}

// removeAside deletes what moveAside left in dir: now, or at the next
// restart for a copy that's still running.
func removeAside(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, "*.old-*"))
	for _, f := range old {
		if os.Remove(f) != nil {
			moveOnReboot(f)
		}
	}
}

// moveOnReboot asks Windows to delete path when it next starts.
func moveOnReboot(path string) error {
	if r, _, err := procMoveFileExW.Call(uintptr(unsafe.Pointer(platform.U16(path))), 0, 0x4); r == 0 { // MOVEFILE_DELAY_UNTIL_REBOOT
		return err
	}
	return nil
}

// purgeData deletes the config and logs. Each person's window cache in their
// own %LOCALAPPDATA%\droptrace is left: deleting inside folders other people
// control, as an administrator, could be pointed elsewhere with a link
// (docs/known-limitations.md).
func purgeData() {
	logstore.PurgeLogs(config.AllLogDirs(config.DefaultConfigPath())) // a custom log folder keeps everything but our files
	os.RemoveAll(config.DataDir())
}

// killTray closes every user's tray app, so its files can be replaced or removed.
func killTray() {
	type processEntry struct {
		Size            uint32
		Usage           uint32
		ProcessID       uint32
		DefaultHeapID   uintptr
		ModuleID        uint32
		Threads         uint32
		ParentProcessID uint32
		PriClassBase    int32
		Flags           uint32
		ExeFile         [260]uint16
	}
	snap, _, _ := platform.ProcCreateToolhelp32Snapshot.Call(0x2, 0) // TH32CS_SNAPPROCESS
	if snap == uintptr(syscall.InvalidHandle) {
		return
	}
	defer syscall.CloseHandle(syscall.Handle(snap))
	var pe processEntry
	pe.Size = uint32(unsafe.Sizeof(pe))
	for r, _, _ := platform.ProcProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&pe))); r != 0; r, _, _ = platform.ProcProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&pe))) {
		if strings.EqualFold(syscall.UTF16ToString(pe.ExeFile[:]), platform.TrayExeName) && pe.ProcessID != uint32(os.Getpid()) { // #nosec G115 -- a process ID, 32 bits on Windows
			if h, err := syscall.OpenProcess(0x0001, false, pe.ProcessID); err == nil { // PROCESS_TERMINATE
				platform.ProcTerminateProcess.Call(uintptr(h), 0)
				syscall.CloseHandle(h)
			}
		}
	}
}

// ---- configuring: shared by install, the MSI and the Settings page ----

// configure writes the config files (only the ones that aren't there yet:
// an existing file is never overwritten) and sets up the folders and
// permissions. copyFrom is a droptrace.conf to start from.
func configure(cfgPath string, overrides map[string]string, copyFrom, how string) int {
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// The install's layout: written on a new install, refused if another
	// version set it up (system/layout.go).
	if err := system.CheckLayout(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	_, statErr := os.Stat(cfgPath)
	fresh := os.IsNotExist(statErr)
	existed := map[string]bool{}
	for _, p := range config.ConfigPaths(cfgPath) {
		existed[p] = human.FileExists(p)
	}
	if fresh && copyFrom != "" {
		b, err := os.ReadFile(copyFrom)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: can't read CONFIG_FILE %s: %v\n", about.Name, copyFrom, err)
			return 1
		}
		if err := os.WriteFile(cfgPath, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "writing the config failed:", err)
			return 1
		}
	}
	changes := overrides
	if !fresh {
		changes = nil // settings given on install only apply to a new config
		if len(overrides) > 0 || copyFrom != "" {
			fmt.Printf("Kept the existing %s (settings given on install only apply to a new config; use the tray app's Settings, or the RMM script's SetConfig, to change it).\n", cfgPath)
		}
	}
	err := config.SaveConfigSet(cfgPath, changes, true)
	if err == nil && fresh {
		_, _, err = config.LoadConfig(cfgPath)
	}
	if err != nil && fresh {
		for _, p := range config.ConfigPaths(cfgPath) {
			if !existed[p] {
				os.Remove(p)
			}
		}
		fmt.Fprintf(os.Stderr, "%s: the settings have problems, so nothing was written:\n%s\n", about.Name, human.Indent(err.Error()))
		return 2
	}
	config.NoteInstall(cfgPath, how, changes, platform.ChangedBy())
	if fresh {
		fmt.Println("Wrote the config to", filepath.Dir(cfgPath))
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: the existing config has problems:\n%s\n", human.Indent(err.Error()))
	}
	if cfg != nil && err == nil {
		if e := system.PrepareFolders(cfg); e != nil {
			fmt.Fprintln(os.Stderr, "warning:", e)
		}
	} else if e := system.PrepareFolders(nil); e != nil {
		fmt.Fprintln(os.Stderr, "warning:", e)
	}
	return 0
}

// cmdMSIConfigure is the MSI's custom action, run as SYSTEM after the files
// and the service are in place. Its arguments are the MSI properties as
// KEY=value; empty ones were not given.
func cmdMSIConfigure(cfgPath string, opts []string) int {
	overrides := map[string]string{}
	copyFrom, start, by := "", true, ""
	for _, o := range opts {
		k, v, _ := strings.Cut(o, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch {
		case v == "":
			continue
		case k == "CONFIG_FILE":
			copyFrom = v
		case k == "START_SERVICE":
			start = v != "0"
		case k == "INSTALLED_BY": // a package manager that runs the MSI names itself
			by = strings.ToLower(v)
		case config.IsSecretKey(k):
			// Secrets aren't MSI properties any more: a custom action's command
			// line is recorded by EDR tools and process-creation auditing.
			platform.LogWarn("DropTrace install: " + k + " was ignored. Set secrets after installing with `droptrace set --stdin` (or the RMM script's Settings).")
		case config.IsKnownKey(k):
			overrides[k] = v
		}
	}
	// What installed it says what may update it (#148): the MSI itself
	// unless something says otherwise, now or when it was installed.
	if was := config.InstalledBy(); by == "" && (was == "" || was == config.ByExe) {
		by = config.ByMSI
	}
	if by != "" {
		if err := config.WriteInstalledBy(by); err != nil {
			platform.LogWarn("DropTrace install: couldn't note how it was installed: " + err.Error())
		}
	}
	if err := autoUpdateRefused(overrides); err != nil {
		platform.LogWarn("DropTrace install: UPDATE_AUTO was ignored. " + err.Error())
		delete(overrides, "UPDATE_AUTO")
	}
	code := configure(cfgPath, overrides, copyFrom, config.ChangeInstall)
	if code != 0 {
		platform.LogError("DropTrace install: the settings given to the installer have problems, so the install was rolled back. Check the MSI log for details.")
		return code
	}
	registerEventSource()
	cfg, _, _ := config.LoadConfig(cfgPath)
	if err := system.SyncFirewall(cfg); err != nil {
		platform.LogWarn(err.Error())
	}
	if scm, svc, err := system.OpenService(0xF01FF); err == nil {
		setServiceExtras(svc)
		system.CloseService(scm, svc)
	}
	if exe, err := os.Executable(); err == nil {
		if err := system.InstallSettingsService(exe); err != nil {
			platform.LogWarn("DropTrace install: the web page's settings helper wasn't set up, so the web page can't save: " + err.Error())
		}
	}
	if start {
		if err := system.StartService(); err != nil {
			// Not fatal: the install itself worked. The event log says why.
			fmt.Fprintln(os.Stderr, "the service didn't start:", err)
			platform.LogWarn("DropTrace was installed but the service didn't start: " + err.Error())
		}
	}
	platform.LogInfo("DropTrace " + about.Version + " installed.")
	syncAutoUpdate()
	if update.ReadAutoState().Pending != nil {
		system.RunUpdateTask() // an automatic update: see that it's recording
	}
	return 0
}

// cmdMSIRemove is the MSI's custom action on a full uninstall: it removes
// what Windows keeps outside the program's files (the firewall rule).
func cmdMSIRemove(_ string, _ []string) int {
	system.SyncFirewall(nil)
	system.RemoveSettingsService() // made by msi-configure, not the MSI's tables
	forgetUpdates()
	return 0
}

// forgetUpdates removes the updater's task and what it knows, and the note
// of what installed DropTrace: an uninstall, with or without the settings.
func forgetUpdates() {
	if _, err := system.SyncAutoUpdate(false, ""); err != nil {
		platform.LogWarn("automatic updates: " + err.Error())
	}
	os.Remove(update.AutoStateFile())
	os.Remove(config.InstalledByFile())
	os.RemoveAll(filepath.Join(config.DataDir(), "updates"))
}

func cmdMSIPurge(_ string, _ []string) int {
	purgeData()
	return 0
}

// cmdMSIForgetWelcome is the MSI's custom action on an uninstall with
// PURGE=1 that runs as the person uninstalling (Impersonate="yes"): it
// deletes their own Welcome Wizard marker, so the wizard shows again after a
// reinstall. Run silently as SYSTEM, it's SYSTEM's own (there is none):
// nobody else's folders are touched.
func cmdMSIForgetWelcome(_ string, _ []string) int {
	if dir, err := platform.RoamingAppData(); err == nil {
		web.RemoveWelcomeIn(dir)
	}
	return 0
}

// ---- the Settings page's elevated helper ----

// cmdSet changes settings from the command line (scripts, the RMM script):
//
//	droptrace set "TARGETS=1.1.1.1 Cloudflare" KEEP_DAYS=30
//
// Same checks and same careful file edit as the Settings page, then a restart.
func cmdSet(cfgPath string, opts []string) int {
	if !platform.NeedAdmin("changing settings") {
		return 1
	}
	opts, yes := takeYes(opts)
	changes, err := config.SetArgs(opts, os.Stdin, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return web.ApplyInvalid
	}
	if _, ok := changes[config.ClearRemovedKey]; ok && len(config.RemovedSettings(cfgPath)) == 0 {
		delete(changes, config.ClearRemovedKey)
		if len(changes) == 0 {
			fmt.Println("No removed settings in the config files: nothing to clear.")
			return 0
		}
	} else if ok && !yes && !okToClear(config.RemovedNotes(cfgPath)) {
		fmt.Println("Nothing was changed.")
		return 1
	}
	if err := autoUpdateRefused(changes); err != nil {
		fmt.Fprintf(os.Stderr, "Not saved: %v\n", err)
		return web.ApplyInvalid
	}
	names := config.ChangeNames(changes, config.RemovedSettings(cfgPath))
	b, _ := json.Marshal(changes)
	code := applyConfig(cfgPath, []string{base64.RawURLEncoding.EncodeToString(b)}, config.ChangeCommand)
	switch code {
	case web.ApplyOK:
		// Linux prints this line from applyConfig; here that goes to the event log (#76).
		fmt.Println("Settings changed:", strings.Join(names, ", "))
		fmt.Println("Saved. Service:", platform.ServiceStateText())
		if cfg, _, err := config.LoadConfig(cfgPath); err == nil {
			if n := web.WebLoginNotice(cfg); n != "" {
				fmt.Println(n)
			}
		}
	case web.ApplyInvalid:
		cur, _, _ := config.FileValues(cfgPath)
		if _, err := config.BuildConfig(config.MergeValues(cur, changes), false); err != nil {
			fmt.Fprintf(os.Stderr, "Not saved, the settings have problems:\n%s\n", human.Indent(err.Error()))
		}
	case web.ApplyNoRestart:
		fmt.Println("Saved, but the service didn't restart (see the Application event log).")
	default:
		fmt.Fprintln(os.Stderr, "Not saved: writing the config failed (see the Application event log).")
	}
	return code
}

// cmdApplyConfig runs elevated (UAC) from the Settings page. The changes come
// as a file in the pending folder (system/payload_windows.go), so a typed secret
// never sits on a command line; `set` calls it in-process.
func cmdApplyConfig(cfgPath string, opts []string) int {
	return applyConfig(cfgPath, opts, config.ChangeSettings)
}

// applyConfig saves the changes, noting how they came (config.ChangeSettings
// from the desktop app, config.ChangeCommand from `set`).
func applyConfig(cfgPath string, opts []string, how string) int {
	if len(opts) < 1 {
		return web.ApplyInvalid
	}
	b, err := web.PayloadArg(opts[0])
	if err != nil {
		return web.ApplyInvalid
	}
	var changes map[string]string
	if json.Unmarshal(b, &changes) != nil {
		return web.ApplyInvalid
	}
	for k := range changes {
		if !config.IsChangeKey(k) {
			delete(changes, k)
		}
	}
	if code := saveSettings(cfgPath, changes, how, platform.ChangedBy()); code != web.ApplyOK {
		return code
	}
	return restartAfterSave(cfgPath)
}

// saveSettings writes the changes and does what they need as an
// administrator (the folders' permissions, the firewall), without
// restarting the service: apply-config and the web page's helper (#80).
func saveSettings(cfgPath string, changes map[string]string, how, by string) int {
	if err := autoUpdateRefused(changes); err != nil {
		platform.LogError("Settings weren't saved: " + err.Error())
		return web.ApplyInvalid
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		platform.LogError("Settings weren't saved: " + err.Error())
		return web.ApplyWriteFailed
	}
	names := config.ChangeNames(changes, config.RemovedSettings(cfgPath))
	if err := config.ApplySettingsNotedBy(cfgPath, changes, how, by); err != nil {
		platform.LogError("Settings weren't saved: " + err.Error())
		if config.IsInvalidSettings(err) {
			return web.ApplyInvalid
		}
		return web.ApplyWriteFailed
	}
	where := map[string]string{config.ChangeCommand: "from the command line", config.ChangeWeb: "from the web page",
		config.ChangeInstall: "by the installer", config.ChangeUpdate: "by the update"}[how]
	if where == "" {
		where = "in the tray app"
	}
	platform.LogInfo("Settings changed " + where + ": " + strings.Join(names, ", "))
	if cfg, _, err := config.LoadConfig(cfgPath); err == nil {
		if e := system.PrepareFolders(cfg); e != nil {
			platform.LogWarn(e.Error())
		}
		// Not from the web page (#80): nothing it may change moves the
		// firewall rule (config.WebSaveCheck), and its helper's restricted
		// token can't reach the firewall.
		if config.IsActiveConfig(cfgPath) && how != config.ChangeWeb {
			if e := system.SyncFirewall(cfg); e != nil {
				platform.LogWarn(e.Error())
			}
		}
	}
	if how != config.ChangeWeb { // the web page can't change them
		syncAutoUpdate()
	}
	return web.ApplyOK
}

// restartAfterSave restarts the service when cfgPath is the profile it
// monitors (another profile's settings wait until it's used).
func restartAfterSave(cfgPath string) int {
	active := config.IsActiveConfig(cfgPath)
	if st, _ := platform.QueryServiceState(); active && (st == platform.SvcRunning || st == platform.SvcStartPending) {
		err := system.StopService()
		if err == nil {
			err = system.StartService()
		}
		if err != nil {
			platform.LogError("Settings were saved, but the service didn't restart: " + err.Error())
			return web.ApplyNoRestart
		}
	}
	return web.ApplyOK
}

// msiName is a release MSI's name, with its version.
var msiName = regexp.MustCompile(`^DropTrace-(v\d{1,4}\.\d{1,4}\.\d{1,4}(?:-[0-9A-Za-z.]{1,24})?)-(?:x64|arm64)\.msi$`)

// msiVersion is the version in a release MSI's name, or "" for another name.
// The name is the one SHA256SUMS lists, which the release key signed.
func msiVersion(name string) string {
	if m := msiName.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return ""
}

// cmdInstallUpdate is `install-update FILE.msi SHA256SUMS SHA256SUMS.sig`,
// which the tray app runs through UAC after downloading a release's MSI and
// checking it. The files sit in the person's temp folder, where their own
// programs could swap them after that check, so this checks them again
// itself (stageUpdate): the signature with the release key built into this
// program, then a copy of the MSI in a folder only administrators can change,
// and runs that copy. msiexec is started and left to run, so this program
// (which the MSI replaces) isn't in use. Windows Installer refuses an older
// version (the MSI's MajorUpgrade).
func cmdInstallUpdate(cfgPath string, opts []string) int {
	if len(opts) != 3 || !strings.EqualFold(filepath.Ext(opts[0]), ".msi") {
		fmt.Fprintln(os.Stderr, about.Name+": usage: install-update FILE.msi SHA256SUMS SHA256SUMS.sig")
		return 2
	}
	// The tray app logged UPDATE STARTED; this logs why it fails, and the
	// note it leaves lets the service say at its next start whether the
	// version named in the MSI's name installed.
	to := msiVersion(filepath.Base(opts[0]))
	failed := func(reason string, err error) int {
		noteUpdateStepFrom(engine.UpdateFromApp, engine.UpdateFailed, to, reason)
		fmt.Fprintln(os.Stderr, about.Name+": the update wasn't installed:", err)
		return 1
	}
	keys, err := update.ParseReleaseKeys(update.ReleaseKeyPEM)
	if err != nil {
		return failed("other", err)
	}
	unlock, ok, err := lockUpdates()
	if !ok {
		if err == nil {
			err = errors.New("another update is being installed now: try again in a few minutes")
		}
		return failed("other", err)
	}
	defer unlock()
	dir, err := adminUpdatesDir()
	if err != nil {
		return failed("other", err)
	}
	dst, err := update.StageUpdate(dir, opts[0], opts[1], opts[2], keys)
	if err != nil {
		return failed("check", err)
	}
	if update.ReleasePublisher != "" {
		if e := update.VerifySignedBy(dst, update.ReleasePublisher); e != nil {
			os.Remove(dst)
			return failed("publisher", fmt.Errorf("the update isn't signed by %s: %v", update.ReleasePublisher, e))
		}
	}
	// The monitor says so in the system log when it starts on the new version.
	at := config.NoteUpdate(cfgPath, config.UpdateFromApp, to, platform.ChangedBy())
	if err := startMSIUpgrade(dst, ""); err != nil {
		config.MarkUpdateReported(cfgPath, at)
		return failed("installer-start", err)
	}
	return 0
}
