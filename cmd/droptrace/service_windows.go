package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The Windows service, and the commands that install, control and configure
// it. The MSI installer (installer/) does the same install steps through
// Windows Installer, calling msi-configure and msi-purge for the parts
// Windows Installer can't do by itself (writing the config, folder permissions).

var platformCommands = map[string]func(cfgPath string, opts []string) int{
	"service":         cmdService,
	"install":         cmdInstall,
	"uninstall":       cmdUninstall,
	"start":           func(_ string, _ []string) int { return cmdServiceControl("start") },
	"stop":            func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"restart":         func(_ string, _ []string) int { return cmdServiceControl("restart") },
	"on":              func(_ string, _ []string) int { return cmdServiceControl("start") }, // the scripts' words
	"off":             func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"service-control": func(_ string, o []string) int { return cmdServiceControl(strings.Join(o, "")) },
	"apply-config":    cmdApplyConfig,
	"set":             cmdSet,
	"msi-configure":   cmdMSIConfigure,
	"msi-purge":       cmdMSIPurge,
	"msi-remove":      cmdMSIRemove,
	"install-update":  cmdInstallUpdate,
	"tray":            cmdTray,
}

const trayExeName = "droptrace-gui.exe"

func programDir() string {
	pf := os.Getenv("ProgramW6432") // the real Program Files, even from a 32-bit parent
	if pf == "" {
		pf = os.Getenv("ProgramFiles")
	}
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "DropTrace")
}

func needAdmin(what string) bool {
	if isElevated() {
		return true
	}
	fmt.Fprintf(os.Stderr, "%s: %s needs administrator rights. Open PowerShell or Command Prompt with \"Run as administrator\" and try again.\n", progName, what)
	return false
}

// ---- running as a service ----

var svcState struct {
	sync.Mutex
	handle  uintptr
	status  serviceStatus
	stop    chan struct{}
	cfgPath string
	runner  *runner
}

const (
	svcCtrlStop         = 1
	svcCtrlInterrogate  = 4
	svcCtrlShutdown     = 5
	svcCtrlPowerEvent   = 13
	svcAcceptStop       = 0x1
	svcAcceptShutdown   = 0x4
	svcAcceptPower      = 0x40
	pbtAPMSuspend       = 4
	pbtAPMResumeSuspend = 7
	pbtAPMResumeAuto    = 18
)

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
	table := []serviceTableEntry{{u16(svcName), serviceMainCallback}, {nil, 0}}
	r, _, err := procStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
	if r == 0 {
		fmt.Fprintf(os.Stderr, "%s: the service command is for Windows to run, not for typing in (%v). Use `run` to try it in this window.\n", progName, err)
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
	if state == svcStartPending || state == svcStopPending {
		checkpoint = svcState.status.CheckPoint + 1
	}
	svcState.status = serviceStatus{ServiceType: 0x10, CurrentState: state, ControlsAccepted: accepts, CheckPoint: checkpoint}
	if exitCode != 0 {
		svcState.status.Win32ExitCode = 1066 // ERROR_SERVICE_SPECIFIC_ERROR
		svcState.status.ServiceSpecificExitCode = exitCode
	}
	if checkpoint != 0 {
		svcState.status.WaitHint = 10000
	}
	procSetServiceStatus.Call(svcState.handle, uintptr(unsafe.Pointer(&svcState.status)))
}

func serviceMain(argc uint32, argv uintptr) uintptr {
	h, _, _ := procRegisterServiceCtrlHandlerExW.Call(uintptr(unsafe.Pointer(u16(svcName))), ctlHandlerCallback, 0)
	if h == 0 {
		return 0
	}
	svcState.Lock()
	svcState.handle = h
	svcState.Unlock()
	setServiceState(svcStartPending, 0, 0)

	cfg, warnings, err := LoadConfig(svcState.cfgPath)
	if err != nil {
		logError("The service can't start because the settings have problems:\n" + err.Error() + "\n\nFix them in the tray app's Settings page, or in " + svcState.cfgPath)
		setServiceState(svcStopped, 0, 1)
		return 0
	}
	applyTimezone(cfg)
	r, err := startMonitor(cfg)
	if err != nil {
		logError("The service can't start: " + err.Error())
		setServiceState(svcStopped, 0, 2)
		return 0
	}
	svcState.Lock()
	svcState.runner = r
	svcState.Unlock()
	for _, w := range warnings {
		r.store.Detail(time.Now(), "WARNING config: "+w)
	}
	logInfo(fmt.Sprintf("DropTrace %s started. Logging to %s.", version, cfg.LogDir))
	setServiceState(svcRunning, svcAcceptStop|svcAcceptShutdown|svcAcceptPower, 0)

	<-svcState.stop
	setServiceState(svcStopPending, 0, 0)
	r.stop()
	logInfo("DropTrace stopped.")
	setServiceState(svcStopped, 0, 0)
	return 0
}

func serviceCtlHandler(ctl, evType, evData, ctx uintptr) uintptr {
	switch ctl {
	case svcCtrlStop, svcCtrlShutdown:
		svcState.Lock()
		select {
		case <-svcState.stop:
		default:
			close(svcState.stop)
		}
		svcState.Unlock()
	case svcCtrlPowerEvent:
		svcState.Lock()
		r := svcState.runner
		svcState.Unlock()
		if r != nil {
			// Not on Windows' own thread: the monitor may be busy for a moment,
			// and Windows expects this handler back at once.
			now := time.Now()
			switch evType {
			case pbtAPMSuspend:
				go r.mon.Suspend(now)
			case pbtAPMResumeAuto, pbtAPMResumeSuspend:
				go r.mon.Resume(now)
			}
		}
	case svcCtrlInterrogate:
		svcState.Lock()
		procSetServiceStatus.Call(svcState.handle, uintptr(unsafe.Pointer(&svcState.status)))
		svcState.Unlock()
	}
	return 0 // NO_ERROR
}

// ---- service control (start, stop, restart) ----

func openService(access uint32) (scm, svc uintptr, err error) {
	scm, _, err = procOpenSCManagerW.Call(0, 0, 0x0001|0x0002) // CONNECT | CREATE_SERVICE
	if scm == 0 {
		return 0, 0, err
	}
	svc, _, err = procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(u16(svcName))), uintptr(access))
	if svc == 0 {
		procCloseServiceHandle.Call(scm)
		return 0, 0, err
	}
	return scm, svc, nil
}

func closeService(scm, svc uintptr) {
	procCloseServiceHandle.Call(svc)
	procCloseServiceHandle.Call(scm)
}

func startService() error {
	scm, svc, err := openService(0x0010 | 0x0004) // SERVICE_START | QUERY_STATUS
	if err != nil {
		return err
	}
	defer closeService(scm, svc)
	if r, _, err := procStartServiceW.Call(svc, 0, 0); r == 0 {
		if e, ok := err.(syscall.Errno); ok && e == 1056 { // already running
			return nil
		}
		return err
	}
	return waitService(svc, svcRunning, 20*time.Second)
}

func stopService() error {
	scm, svc, err := openService(0x0020 | 0x0004) // SERVICE_STOP | QUERY_STATUS
	if err != nil {
		if e, ok := err.(syscall.Errno); ok && e == errServiceNotExist {
			return nil
		}
		return err
	}
	defer closeService(scm, svc)
	var st serviceStatus
	if r, _, err := procControlService.Call(svc, svcCtrlStop, uintptr(unsafe.Pointer(&st))); r == 0 {
		if e, ok := err.(syscall.Errno); ok && e == 1062 { // not running
			return nil
		}
		return err
	}
	return waitService(svc, svcStopped, 20*time.Second)
}

func waitService(svc uintptr, want uint32, max time.Duration) error {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		var st serviceStatus
		if r, _, err := procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st))); r == 0 {
			return err
		}
		if st.CurrentState == want {
			return nil
		}
		if want == svcRunning && st.CurrentState == svcStopped {
			return errors.New("it stopped straight away; see the Application event log (source droptrace) for why")
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("timed out waiting for the service")
}

func cmdServiceControl(what string) int {
	if !needAdmin("controlling the service") {
		return 1
	}
	var err error
	switch what {
	case "start":
		err = startService()
	case "stop":
		err = stopService()
	case "restart":
		if err = stopService(); err == nil {
			err = startService()
		}
	default:
		fmt.Fprintln(os.Stderr, "use start, stop or restart")
		return 1
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: couldn't %s the service: %v\n", progName, what, err)
		return 1
	}
	fmt.Printf("Service: %s\n", serviceStateText())
	return 0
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
	svc := serviceSID(svcName)
	data = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;" + svc + ")"
	logs = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;" + svc + ")"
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
	vals, _, _ := fileValues(defaultConfigPath())
	return strings.EqualFold(strings.TrimSpace(vals["LOGS_READABLE_BY"]), "admins")
}

var procLocalFree = modKernel32.NewProc("LocalFree")

func setFolderSDDL(dir, sddl string) error {
	var sd uintptr
	r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(uintptr(unsafe.Pointer(u16(sddl))), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return err
	}
	defer procLocalFree.Call(sd)
	var present, defaulted int32
	var dacl uintptr
	if r, _, err := procGetSecurityDescriptorDacl.Call(sd, uintptr(unsafe.Pointer(&present)), uintptr(unsafe.Pointer(&dacl)), uintptr(unsafe.Pointer(&defaulted))); r == 0 {
		return err
	}
	// SE_FILE_OBJECT, DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION,
	// plus OWNER_SECURITY_INFORMATION when the SDDL names an owner.
	info, owner := uintptr(0x4|0x80000000), uintptr(0)
	if strings.HasPrefix(sddl, "O:") {
		if r, _, err := procGetSecurityDescriptorOwner.Call(sd, uintptr(unsafe.Pointer(&owner)), uintptr(unsafe.Pointer(&defaulted))); r == 0 {
			return err
		}
		info |= 0x1
	}
	if r, _, _ := procSetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(u16(dir))), 1, info, owner, 0, dacl, 0); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// prepareFolders creates the data and log folders with the right permissions.
// A custom LOG_DIR elsewhere gets the same protected permissions as the
// standard one, so nobody but administrators can plant files or links in it
// for the service (or an administrator's cleanup) to follow. So it must be a
// folder for DropTrace alone: one holding anything else is refused.
func prepareFolders(cfg *Config) error {
	adminOnly := readersFromFile()
	if cfg != nil {
		adminOnly = cfg.LogsAdminOnly
	}
	dataSDDL, logSDDL := folderSDDLs(adminOnly)
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		return err
	}
	if err := setFolderSDDL(dataDir(), dataSDDL); err != nil {
		return fmt.Errorf("setting permissions on %s: %v", dataDir(), err)
	}
	if err := preparePending(); err != nil {
		return err
	}
	if cfg == nil {
		return nil
	}
	if err := os.MkdirAll(cfg.LogDir, 0o755); err != nil {
		return err
	}
	inside, _ := filepath.Rel(dataDir(), cfg.LogDir)
	if inside != "" && !strings.HasPrefix(inside, "..") && !filepath.IsAbs(inside) {
		// The logs folder holds every profile's: the service writes to the
		// active one's and cleans up all of them.
		if root := logRoot(); cfg.LogDir != root && strings.HasPrefix(strings.ToLower(cfg.LogDir), strings.ToLower(root+`\`)) {
			if err := setFolderSDDL(root, logSDDL); err != nil {
				return fmt.Errorf("setting permissions on %s: %v", root, err)
			}
		}
		if err := setFolderSDDL(cfg.LogDir, logSDDL); err != nil {
			return fmt.Errorf("setting permissions on %s: %v", cfg.LogDir, err)
		}
		return nil
	}
	if err := checkOwnLogDir(cfg.LogDir); err != nil {
		return err
	}
	if err := setFolderSDDL(cfg.LogDir, logSDDL); err != nil {
		return fmt.Errorf("setting permissions on %s: %v", cfg.LogDir, err)
	}
	return nil
}

// logDirProblem is what `check` says about a custom LOG_DIR that can't be
// locked down (it holds other files), or "".
func logDirProblem(cfg *Config) string {
	inside, _ := filepath.Rel(dataDir(), cfg.LogDir)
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
func checkOwnLogDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := strings.TrimSuffix(strings.TrimSuffix(e.Name(), ".tmp"), ".new")
		own := ownLogFile(name) || name == ".droptrace.pid" || name == ".droptrace.stop" // the scripts' own
		if !e.Type().IsRegular() || !own {
			return fmt.Errorf("LOG_DIR %s holds %s, which isn't DropTrace's: use an empty folder (or one for DropTrace alone), as its permissions are set so only administrators and the service can change it", dir, e.Name())
		}
	}
	return nil
}

func hiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd
}

// ---- registry: only for things Windows itself needs ----
// (The event log source, the service, PATH and the Apps & features entry.
// Settings never go in the registry.)

const (
	hkeyLocalMachine = 0x80000002
	regSZ            = 1
	regExpandSZ      = 2
	regDWORD         = 4
)

func regSet(path, name string, typ uint32, value any) error {
	var key syscall.Handle
	if r, _, _ := procRegCreateKeyExW.Call(hkeyLocalMachine, uintptr(unsafe.Pointer(u16(path))), 0, 0, 0,
		0x20006|0x0100, 0, uintptr(unsafe.Pointer(&key)), 0); r != 0 { // KEY_WRITE | KEY_WOW64_64KEY
		return syscall.Errno(r)
	}
	defer syscall.RegCloseKey(key)
	var data []byte
	switch v := value.(type) {
	case string:
		u := utf16z(v)
		data = unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
	case uint32:
		data = []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
	}
	if r, _, _ := procRegSetValueExW.Call(uintptr(key), uintptr(unsafe.Pointer(u16(name))), 0, uintptr(typ), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func regGetString(path, name string) (string, error) {
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(hkeyLocalMachine, u16(path), 0, syscall.KEY_READ|0x0100, &key); err != nil {
		return "", err
	}
	defer syscall.RegCloseKey(key)
	var typ, n uint32
	if err := syscall.RegQueryValueEx(key, u16(name), nil, &typ, nil, &n); err != nil {
		return "", err
	}
	buf := make([]uint16, n/2+1)
	if err := syscall.RegQueryValueEx(key, u16(name), nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buf), nil
}

func regDeleteTree(path string) {
	procRegDeleteTreeW.Call(hkeyLocalMachine, uintptr(unsafe.Pointer(u16(path))))
	var key syscall.Handle
	// RegDeleteTree leaves the key itself; remove it through its parent.
	parent, leaf := filepath.Split(path)
	if syscall.RegOpenKeyEx(hkeyLocalMachine, u16(strings.TrimRight(parent, `\`)), 0, 0x20006|0x0100, &key) == nil {
		procRegDeleteTreeW.Call(uintptr(key), uintptr(unsafe.Pointer(u16(leaf))))
		syscall.RegCloseKey(key)
	}
}

const (
	eventSourceKey = `SYSTEM\CurrentControlSet\Services\EventLog\Application\` + progName
	uninstallKey   = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\` + progName
	envKey         = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	eventMsgFile   = `%SystemRoot%\Microsoft.NET\Framework64\v4.0.30319\EventLogMessages.dll`
)

func registerEventSource() {
	regSet(eventSourceKey, "EventMessageFile", regExpandSZ, eventMsgFile)
	regSet(eventSourceKey, "TypesSupported", regDWORD, uint32(7))
}

func addToPath(dir string) {
	cur, _ := regGetString(envKey, "Path")
	for _, p := range strings.Split(cur, ";") {
		if strings.EqualFold(strings.TrimRight(p, `\`), strings.TrimRight(dir, `\`)) {
			return
		}
	}
	if cur != "" && !strings.HasSuffix(cur, ";") {
		cur += ";"
	}
	regSet(envKey, "Path", regExpandSZ, cur+dir)
	broadcastEnvChange()
}

func removeFromPath(dir string) {
	cur, err := regGetString(envKey, "Path")
	if err != nil {
		return
	}
	var keep []string
	for _, p := range strings.Split(cur, ";") {
		if p != "" && !strings.EqualFold(strings.TrimRight(p, `\`), strings.TrimRight(dir, `\`)) {
			keep = append(keep, p)
		}
	}
	regSet(envKey, "Path", regExpandSZ, strings.Join(keep, ";"))
	broadcastEnvChange()
}

func broadcastEnvChange() {
	var res uintptr
	procSendMessageTimeoutW := modUser32.NewProc("SendMessageTimeoutW")
	procSendMessageTimeoutW.Call(0xffff, 0x001A, 0, uintptr(unsafe.Pointer(u16("Environment"))), 0x0002, 3000, uintptr(unsafe.Pointer(&res)))
}

// ---- shortcuts ----

func startupShortcut() string {
	return filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs\StartUp`, "DropTrace.lnk")
}

func startMenuShortcut() string {
	return filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`, "DropTrace.lnk")
}

// makeShortcut is in shortcut_windows.go.

// ---- install and uninstall without the MSI ----

func installedByMSI() bool {
	_, err := os.Stat(filepath.Join(programDir(), "installed-by-msi.txt"))
	return err == nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst + ".new")
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return replaceFile(dst+".new", dst)
}

func cmdInstall(cfgPath string, opts []string) int {
	if !needAdmin("install") {
		return 1
	}
	if installedByMSI() {
		fmt.Println("DropTrace was installed with the MSI installer. To change it, run the MSI again (or use Apps & features).")
		return 1
	}
	overrides := map[string]string{}
	tray := true
	opts = installFlags(cfgPath, opts, overrides)
	for _, o := range opts {
		if o == "--no-tray" {
			tray = false
			continue
		}
		k, v, ok := strings.Cut(o, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !ok || !isKnownKey(k) {
			fmt.Fprintf(os.Stderr, "%s: %q isn't KEY=value with a known setting\n", progName, o)
			return 1
		}
		overrides[k] = v
	}
	self, _ := os.Executable()
	dir := programDir()
	fmt.Println("Installing to", dir)
	stopService()
	killTray()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "can't create", dir, err)
		return 1
	}
	exe := filepath.Join(dir, progName+".exe")
	for _, f := range []string{progName + ".exe", trayExeName, "WebView2Loader.dll"} {
		src := filepath.Join(filepath.Dir(self), f)
		if _, err := os.Stat(src); err != nil {
			if f == progName+".exe" {
				src = self
			} else {
				continue
			}
		}
		if !strings.EqualFold(src, filepath.Join(dir, f)) {
			if err := copyFile(src, filepath.Join(dir, f)); err != nil {
				fmt.Fprintln(os.Stderr, "copying", f, "failed:", err)
				return 1
			}
		}
	}
	if code := configure(cfgPath, overrides, ""); code != 0 {
		return code
	}
	if cfg, _, err := LoadConfig(cfgPath); err == nil {
		if err := syncFirewall(cfg); err != nil {
			fmt.Fprintln(os.Stderr, "warning:", err)
		} else if line := webPageLine(cfg); line != "" {
			fmt.Println(line)
		}
	}
	registerEventSource()
	if err := createOrUpdateService(exe, svcAccount); err != nil {
		fmt.Fprintln(os.Stderr, "creating the service failed:", err)
		return 1
	}
	addToPath(dir)
	regSet(uninstallKey, "DisplayName", regSZ, "DropTrace")
	regSet(uninstallKey, "DisplayVersion", regSZ, version)
	regSet(uninstallKey, "Publisher", regSZ, "DropTrace (github.com/PaulTizzone)")
	regSet(uninstallKey, "InstallLocation", regSZ, dir)
	regSet(uninstallKey, "UninstallString", regSZ, `"`+exe+`" uninstall`)
	regSet(uninstallKey, "DisplayIcon", regSZ, filepath.Join(dir, trayExeName))
	regSet(uninstallKey, "NoModify", regDWORD, uint32(1))
	regSet(uninstallKey, "NoRepair", regDWORD, uint32(1))
	trayExe := filepath.Join(dir, trayExeName)
	if _, err := os.Stat(trayExe); err == nil {
		if err := makeShortcut(startMenuShortcut(), trayExe, ""); err != nil {
			fmt.Fprintln(os.Stderr, "warning: the Start menu shortcut wasn't made:", err)
		}
		if tray {
			if err := makeShortcut(startupShortcut(), trayExe, "--background"); err != nil {
				fmt.Fprintln(os.Stderr, "warning: the shortcut that starts the tray app at sign-in wasn't made:", err)
			}
		}
	}
	if err := startService(); err != nil {
		fmt.Fprintln(os.Stderr, "the service didn't start:", err)
		return 1
	}
	fmt.Println("Installed and running. Open \"DropTrace\" from the Start menu to see the dashboard.")
	return 0
}

// svcAccount is the account the service runs as: its own virtual account,
// with the same low privileges as LocalService but shared with no other
// service (the MSI's SERVICE_ACCOUNT can choose another).
const svcAccount = `NT SERVICE\droptrace`

func createOrUpdateService(exe, account string) error {
	scm, _, err := procOpenSCManagerW.Call(0, 0, 0xF003F) // SC_MANAGER_ALL_ACCESS
	if scm == 0 {
		return err
	}
	defer procCloseServiceHandle.Call(scm)
	bin := `"` + exe + `" service`
	deps := append(utf16z("Tcpip"), 0) // a double-NUL-terminated list
	svc, _, _ := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(u16(svcName))), 0xF01FF)
	if svc == 0 {
		svc, _, err = procCreateServiceW.Call(scm, uintptr(unsafe.Pointer(u16(svcName))), uintptr(unsafe.Pointer(u16(svcDisplayName))),
			0xF01FF, 0x10, 2, 1, // SERVICE_ALL_ACCESS, WIN32_OWN_PROCESS, AUTO_START, ERROR_NORMAL
			uintptr(unsafe.Pointer(u16(bin))), 0, 0, uintptr(unsafe.Pointer(&deps[0])),
			uintptr(unsafe.Pointer(u16(account))), uintptr(unsafe.Pointer(u16(""))))
		if svc == 0 {
			return err
		}
	} else {
		// An upgrade: the program's path and the account may have changed
		// (ALPHA-v0.1.0 ran as LocalService).
		const noChange = 0xFFFFFFFF // SERVICE_NO_CHANGE
		if r, _, err := procChangeServiceConfigW.Call(svc, noChange, noChange, noChange,
			uintptr(unsafe.Pointer(u16(bin))), 0, 0, uintptr(unsafe.Pointer(&deps[0])),
			uintptr(unsafe.Pointer(u16(account))), uintptr(unsafe.Pointer(u16(""))), 0); r == 0 {
			procCloseServiceHandle.Call(svc)
			return err
		}
	}
	defer procCloseServiceHandle.Call(svc)
	setServiceExtras(svc)
	return nil
}

// setServiceExtras sets the description and "restart on failure".
func setServiceExtras(svc uintptr) {
	desc := struct{ d *uint16 }{u16(svcDescription)}
	procChangeServiceConfig2W.Call(svc, 1, uintptr(unsafe.Pointer(&desc))) // SERVICE_CONFIG_DESCRIPTION
	type scAction struct{ Type, Delay uint32 }
	actions := []scAction{{1, 10000}, {1, 30000}, {1, 60000}} // restart after 10s, 30s, 60s
	fa := struct {
		ResetPeriod uint32
		RebootMsg   *uint16
		Command     *uint16
		Count       uint32
		Actions     *scAction
	}{ResetPeriod: 86400, Count: uint32(len(actions)), Actions: &actions[0]}
	procChangeServiceConfig2W.Call(svc, 2, uintptr(unsafe.Pointer(&fa))) // SERVICE_CONFIG_FAILURE_ACTIONS
	// The service's own SID (NT SERVICE\droptrace) in its token, whatever
	// account it runs as: the folders' permissions name that SID.
	sid := struct{ Type uint32 }{1}                                       // SERVICE_SID_TYPE_UNRESTRICTED
	procChangeServiceConfig2W.Call(svc, 5, uintptr(unsafe.Pointer(&sid))) // SERVICE_CONFIG_SERVICE_SID_INFO
}

func deleteService() error {
	scm, svc, err := openService(0x00010000) // DELETE
	if err != nil {
		if e, ok := err.(syscall.Errno); ok && e == errServiceNotExist {
			return nil
		}
		return err
	}
	defer closeService(scm, svc)
	if r, _, err := procDeleteService.Call(svc); r == 0 {
		return err
	}
	return nil
}

func cmdUninstall(cfgPath string, opts []string) int {
	if !needAdmin("uninstall") {
		return 1
	}
	purge := len(opts) > 0 && opts[0] == "--purge"
	if installedByMSI() {
		fmt.Println("DropTrace was installed with the MSI installer: remove it in Apps & features, or with msiexec /x.")
		return 1
	}
	stopService()
	if err := deleteService(); err != nil {
		fmt.Fprintln(os.Stderr, "removing the service failed:", err)
	}
	killTray()
	os.Remove(startupShortcut())
	os.Remove(startMenuShortcut())
	regDeleteTree(eventSourceKey)
	regDeleteTree(uninstallKey)
	syncFirewall(nil)
	dir := programDir()
	removeFromPath(dir)
	if purge {
		purgeData()
		fmt.Println("Deleted the config and logs.")
	} else {
		fmt.Printf("Kept the config and logs in %s (uninstall --purge deletes them).\n", dataDir())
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
		if os.Remove(p) != nil && moveOnReboot(p) == nil {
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

var procMoveFileExW = modKernel32.NewProc("MoveFileExW")

// moveOnReboot asks Windows to delete path when it next starts.
func moveOnReboot(path string) error {
	if r, _, err := procMoveFileExW.Call(uintptr(unsafe.Pointer(u16(path))), 0, 0x4); r == 0 { // MOVEFILE_DELAY_UNTIL_REBOOT
		return err
	}
	return nil
}

// purgeData deletes the config and logs. Each person's window cache in their
// own %LOCALAPPDATA%\droptrace is left: deleting inside folders other people
// control, as an administrator, could be pointed elsewhere with a link
// (docs/known-limitations.md).
func purgeData() {
	for _, logDir := range allLogDirs(defaultConfigPath()) {
		removeLogDir(logDir) // a custom log folder keeps everything but our files
	}
	os.RemoveAll(dataDir())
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
	snap, _, _ := procCreateToolhelp32Snapshot.Call(0x2, 0) // TH32CS_SNAPPROCESS
	if snap == uintptr(syscall.InvalidHandle) {
		return
	}
	defer syscall.CloseHandle(syscall.Handle(snap))
	var pe processEntry
	pe.Size = uint32(unsafe.Sizeof(pe))
	for r, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&pe))); r != 0; r, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&pe))) {
		if strings.EqualFold(syscall.UTF16ToString(pe.ExeFile[:]), trayExeName) && pe.ProcessID != uint32(os.Getpid()) {
			if h, err := syscall.OpenProcess(0x0001, false, pe.ProcessID); err == nil { // PROCESS_TERMINATE
				procTerminateProcess.Call(uintptr(h), 0)
				syscall.CloseHandle(h)
			}
		}
	}
}

// ---- configuring: shared by install, the MSI and the Settings page ----

// configure writes the config files (only the ones that aren't there yet:
// an existing file is never overwritten) and sets up the folders and
// permissions. copyFrom is a droptrace.conf to start from.
func configure(cfgPath string, overrides map[string]string, copyFrom string) int {
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, statErr := os.Stat(cfgPath)
	fresh := os.IsNotExist(statErr)
	existed := map[string]bool{}
	for _, p := range configPaths(cfgPath) {
		existed[p] = fileExists(p)
	}
	if fresh && copyFrom != "" {
		b, err := os.ReadFile(copyFrom)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: can't read CONFIG_FILE %s: %v\n", progName, copyFrom, err)
			return 1
		}
		if err := os.WriteFile(cfgPath, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "writing the config failed:", err)
			return 1
		}
	}
	for _, n := range upgradeLayout() {
		fmt.Println(n)
	}
	if !fresh {
		notes, err := upgradeAllConfigs(cfgPath)
		for _, n := range notes {
			fmt.Println(n)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "warning:", err)
		}
	}
	changes := overrides
	if !fresh {
		changes = nil // settings given on install only apply to a new config
		if len(overrides) > 0 || copyFrom != "" {
			fmt.Printf("Kept the existing %s (settings given on install only apply to a new config; use the tray app's Settings, or the RMM script's SetConfig, to change it).\n", cfgPath)
		}
	}
	err := saveConfigSet(cfgPath, changes, true)
	if err == nil && fresh {
		_, _, err = LoadConfig(cfgPath)
	}
	if err != nil && fresh {
		for _, p := range configPaths(cfgPath) {
			if !existed[p] {
				os.Remove(p)
			}
		}
		fmt.Fprintf(os.Stderr, "%s: the settings have problems, so nothing was written:\n%s\n", progName, indent(err.Error()))
		return 2
	}
	if fresh {
		fmt.Println("Wrote the config to", filepath.Dir(cfgPath))
	}
	cfg, _, err := LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: the existing config has problems:\n%s\n", indent(err.Error()))
	}
	if cfg != nil && err == nil {
		if e := prepareFolders(cfg); e != nil {
			fmt.Fprintln(os.Stderr, "warning:", e)
		}
	} else if e := prepareFolders(nil); e != nil {
		fmt.Fprintln(os.Stderr, "warning:", e)
	}
	return 0
}

// cmdMSIConfigure is the MSI's custom action, run as SYSTEM after the files
// and the service are in place. Its arguments are the MSI properties as
// KEY=value; empty ones were not given.
func cmdMSIConfigure(cfgPath string, opts []string) int {
	overrides := map[string]string{}
	copyFrom, start := "", true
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
		case isSecretKey(k):
			// Secrets aren't MSI properties any more: a custom action's command
			// line is recorded by EDR tools and process-creation auditing.
			logWarn("DropTrace install: " + k + " was ignored. Set secrets after installing with `droptrace set --stdin` (or the RMM script's Settings).")
		case isKnownKey(k):
			overrides[k] = v
		}
	}
	code := configure(cfgPath, overrides, copyFrom)
	if code != 0 {
		logError("DropTrace install: the settings given to the installer have problems, so the install was rolled back. Check the MSI log for details.")
		return code
	}
	registerEventSource()
	cfg, _, _ := LoadConfig(cfgPath)
	if err := syncFirewall(cfg); err != nil {
		logWarn(err.Error())
	}
	if scm, svc, err := openService(0xF01FF); err == nil {
		setServiceExtras(svc)
		closeService(scm, svc)
	}
	if start {
		if err := startService(); err != nil {
			// Not fatal: the install itself worked. The event log says why.
			fmt.Fprintln(os.Stderr, "the service didn't start:", err)
			logWarn("DropTrace was installed but the service didn't start: " + err.Error())
		}
	}
	logInfo("DropTrace " + version + " installed.")
	return 0
}

// cmdMSIRemove is the MSI's custom action on a full uninstall: it removes
// what Windows keeps outside the program's files (the firewall rule).
func cmdMSIRemove(_ string, _ []string) int {
	syncFirewall(nil)
	return 0
}

func cmdMSIPurge(_ string, _ []string) int {
	purgeData()
	return 0
}

// ---- the Settings page's elevated helper ----

// cmdSet changes settings from the command line (scripts, the RMM script):
//
//	droptrace set "TARGETS=1.1.1.1 Cloudflare" KEEP_DAYS=30
//
// Same checks and same careful file edit as the Settings page, then a restart.
func cmdSet(cfgPath string, opts []string) int {
	if !needAdmin("changing settings") {
		return 1
	}
	changes, err := setArgs(opts, os.Stdin, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
		return applyInvalid
	}
	b, _ := json.Marshal(changes)
	code := cmdApplyConfig(cfgPath, []string{base64.RawURLEncoding.EncodeToString(b)})
	switch code {
	case applyOK:
		fmt.Println("Saved. Service:", serviceStateText())
		if cfg, _, err := LoadConfig(cfgPath); err == nil {
			if n := webLoginNotice(cfg); n != "" {
				fmt.Println(n)
			}
		}
	case applyInvalid:
		cur, _, _ := fileValues(cfgPath)
		if _, err := buildConfig(mergeValues(cur, changes), false); err != nil {
			fmt.Fprintf(os.Stderr, "Not saved, the settings have problems:\n%s\n", indent(err.Error()))
		}
	case applyNoRestart:
		fmt.Println("Saved, but the service didn't restart (see the Application event log).")
	default:
		fmt.Fprintln(os.Stderr, "Not saved: writing the config failed (see the Application event log).")
	}
	return code
}

// cmdApplyConfig runs elevated (UAC) from the Settings page. The changes come
// as a file in the pending folder (payload_windows.go), so a typed secret
// never sits on a command line; `set` calls it in-process.
func cmdApplyConfig(cfgPath string, opts []string) int {
	if len(opts) < 1 {
		return applyInvalid
	}
	b, err := payloadArg(opts[0])
	if err != nil {
		return applyInvalid
	}
	var changes map[string]string
	if json.Unmarshal(b, &changes) != nil {
		return applyInvalid
	}
	for k := range changes {
		if !isKnownKey(k) {
			delete(changes, k)
		}
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		logError("Settings weren't saved: " + err.Error())
		return applyWriteFailed
	}
	if err := applySettings(cfgPath, changes); err != nil {
		logError("Settings weren't saved: " + err.Error())
		if isInvalidSettings(err) {
			return applyInvalid
		}
		return applyWriteFailed
	}
	var keys []string
	for k := range changes {
		keys = append(keys, k)
	}
	logInfo("Settings changed in the tray app: " + strings.Join(keys, ", "))
	active := isActiveConfig(cfgPath) // another profile's settings wait until it's used
	if cfg, _, err := LoadConfig(cfgPath); err == nil {
		if e := prepareFolders(cfg); e != nil {
			logWarn(e.Error())
		}
		if active {
			if e := syncFirewall(cfg); e != nil {
				logWarn(e.Error())
			}
		}
	}
	if st, _ := queryServiceState(); active && (st == svcRunning || st == svcStartPending) {
		err := stopService()
		if err == nil {
			err = startService()
		}
		if err != nil {
			logError("Settings were saved, but the service didn't restart: " + err.Error())
			return applyNoRestart
		}
	}
	return applyOK
}

// ---- profiles (profile.go) ----

func profileAdmin() bool { return isElevated() }

func adminHint() string {
	return `Open PowerShell or Command Prompt with "Run as administrator" and try again.`
}

// prepareProfile gives a profile's log folder the service's permissions and
// points the firewall rule at its WEB_PORT.
func prepareProfile(cfg *Config) error {
	if err := prepareFolders(cfg); err != nil {
		return err
	}
	return syncFirewall(cfg)
}

func profileServiceRunning() bool {
	st, _ := queryServiceState()
	return st == svcRunning || st == svcStartPending
}

func profileServiceStop() error  { return stopService() }
func profileServiceStart() error { return startService() }

// ---- installing an update ----

// sddlSecretFile is secrets.conf: SYSTEM and Administrators, and the service
// (by its service SID) may read it. Not Users, unlike the other config files.
func sddlSecretFile() string {
	return "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;" + serviceSID(svcName) + ")"
}

// protectSecretFile sets secrets.conf's permissions. Run elevated (or as the
// service); in user mode (no service) the person's own folder is private anyway.
func protectSecretFile(path string) error {
	if userMode() {
		return nil
	}
	return setFolderSDDL(path, sddlSecretFile())
}

// sddlAdminOnly is the updates folder: SYSTEM and Administrators only.
const sddlAdminOnly = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// cmdInstallUpdate is `install-update MSI SHA256`, which the tray app runs
// through UAC after downloading and checking a release's MSI. The MSI sits
// in the person's temp folder, where their own programs could swap it after
// that check, so this copies it into a folder only administrators can change,
// checks the copy against the hash, and runs that copy. msiexec is started
// and left to run, so this program (which the MSI replaces) isn't in use.
func cmdInstallUpdate(_ string, opts []string) int {
	if len(opts) != 2 || len(opts[1]) != 64 || !strings.EqualFold(filepath.Ext(opts[0]), ".msi") {
		fmt.Fprintln(os.Stderr, progName+": usage: install-update FILE.msi SHA256")
		return 2
	}
	dir := filepath.Join(dataDir(), "updates")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, progName+":", err)
		return 1
	}
	if err := setFolderSDDL(dir, sddlAdminOnly); err != nil {
		fmt.Fprintln(os.Stderr, progName+": setting permissions on", dir+":", err)
		return 1
	}
	old, _ := filepath.Glob(filepath.Join(dir, "*.msi"))
	for _, f := range old {
		os.Remove(f)
	}
	dst := filepath.Join(dir, filepath.Base(opts[0]))
	in, err := os.Open(opts[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, progName+":", err)
		return 1
	}
	out, err := os.Create(dst)
	if err != nil {
		in.Close()
		fmt.Fprintln(os.Stderr, progName+":", err)
		return 1
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(in, 200<<20))
	in.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), opts[1]) {
		err = errors.New("the update's checksum changed after it was checked, so it wasn't installed")
	}
	if err == nil && releasePublisher != "" {
		if e := verifySignedBy(dst, releasePublisher); e != nil {
			err = fmt.Errorf("the update isn't signed by %s, so it wasn't installed: %v", releasePublisher, e)
		}
	}
	if err != nil {
		os.Remove(dst)
		fmt.Fprintln(os.Stderr, progName+":", err)
		return 1
	}
	msiexec := sysTool("msiexec.exe")
	if err := exec.Command(msiexec, "/i", dst, "/passive", "/norestart").Start(); err != nil {
		fmt.Fprintln(os.Stderr, progName+":", err)
		return 1
	}
	return 0
}

// systemDir is Windows' System32 folder, asked of Windows itself rather than
// read from %SystemRoot%, which the environment could change.
// sysTool is a Windows tool in System32, by its full path, so a copy planted
// in a folder on PATH is never run in its place.
func sysTool(name string) string { return filepath.Join(systemDir(), name) }

func systemDir() string {
	buf := make([]uint16, 300)
	if n, _, _ := modKernel32.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 && int(n) < len(buf) {
		return syscall.UTF16ToString(buf[:n])
	}
	return `C:\Windows\System32`
}

// fixServiceOwnership is Linux only: the Windows service runs as LocalService
// with the folder permissions set by prepareFolders.
func fixServiceOwnership() {}

// restrictLogUmask is Linux only: on Windows LOGS_READABLE_BY sets the
// folders' ACLs (prepareFolders), which new files inherit.
func restrictLogUmask(*Config) {}

// trayAutostarts reports whether the tray app starts at sign-in (not TRAY=0).
func trayAutostarts() bool {
	_, err := os.Stat(startupShortcut())
	return err == nil
}

// writeSecretFile creates path (which mustn't exist) with the secrets' own
// permissions already on it, so it's never readable by Users, not even for
// the moment between writing and locking it down.
func writeSecretFile(path string, data []byte) error {
	if userMode() {
		return os.WriteFile(path, data, 0o600)
	}
	h, err := createWithSDDL(path, sddlSecretFile())
	if err != nil {
		// An owner this process may not set: the same permissions without
		// it, then protectSecretFile sets the owner.
		h, err = createWithSDDL(path, sddlSecretFile()[strings.Index(sddlSecretFile(), "D:"):])
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return protectSecretFile(path)
}

// createWithSDDL creates a new file with the given permissions.
func createWithSDDL(path, sddl string) (syscall.Handle, error) {
	var sd uintptr
	r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(uintptr(unsafe.Pointer(u16(sddl))), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return syscall.InvalidHandle, err
	}
	defer procLocalFree.Call(sd)
	sa := syscall.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	return syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, &sa, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL, 0)
}

// layoutStep upgrades the install's layout from n to n+1 (migrate.go). On
// Windows the upgrade itself does it: the MSI (or install) sets the service's
// account and SID type, and prepareFolders sets the folders' permissions.
func layoutStep(n int) []string { return nil }
