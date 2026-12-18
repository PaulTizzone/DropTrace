// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The web page's settings helper on Windows (#80): the service
// droptrace-settings (demand start, LocalSystem with a write-restricted
// token: it can write only where NT SERVICE\droptrace-settings may, which is
// DropTrace's own folders). The main service starts it after leaving a
// request, and may do nothing else to it.
//
//	C:\ProgramData\DropTrace\web-settings      SYSTEM, Administrators; both services pass through
//	  in    the service adds files and reads its own; the helper reads and deletes
//	  out   the helper writes; the service reads

// WebSaveDir is the requests' folder, or "" where the web page can't save.
func WebSaveDir() string {
	if platform.Docker() || platform.UserMode() {
		return ""
	}
	return filepath.Join(config.DataDir(), "web-settings")
}

// WebSaveAvailable says whether the helper is installed, so the web page
// can save; otherwise why not.
func WebSaveAvailable() (bool, string) {
	if WebSaveDir() == "" {
		return false, "saving from the web page isn't possible here"
	}
	scm, _, err := platform.ProcOpenSCManagerW.Call(0, 0, 0x0001) // CONNECT
	if scm == 0 {
		return false, "can't ask Windows about the settings helper: " + err.Error()
	}
	defer platform.ProcCloseServiceHandle.Call(scm)
	svc, _, _ := platform.ProcOpenServiceW.Call(scm, uintptr(unsafe.Pointer(platform.U16(platform.SettingsSvcName))), 0x0004) // QUERY_STATUS
	if svc == 0 {
		return false, "the settings helper isn't installed: reinstall DropTrace (the MSI, or droptrace update --reinstall)"
	}
	platform.ProcCloseServiceHandle.Call(svc)
	return true, ""
}

// checkWebSaveFile is the helper's check of an open request: a plain file
// (OpenNoFollow refused a reparse point) with no other name. Only the
// service, SYSTEM and Administrators can make files in the folder.
func checkWebSaveFile(f *os.File) error {
	n, err := platform.FileLinks(f)
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("has another name")
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return errors.New("not a plain file")
	}
	return nil
}

// webSaveAnswerOwner: an answer takes the out folder's permissions.
func webSaveAnswerOwner(*os.File) error { return nil }

// startWebSaveHelper starts the helper service (the main service may).
func startWebSaveHelper() error {
	scm, _, err := platform.ProcOpenSCManagerW.Call(0, 0, 0x0001) // CONNECT
	if scm == 0 {
		return err
	}
	defer platform.ProcCloseServiceHandle.Call(scm)
	svc, _, err := platform.ProcOpenServiceW.Call(scm, uintptr(unsafe.Pointer(platform.U16(platform.SettingsSvcName))), 0x0010) // SERVICE_START
	if svc == 0 {
		return errors.New("can't start the settings helper: " + err.Error())
	}
	defer platform.ProcCloseServiceHandle.Call(svc)
	if r, _, err := platform.ProcStartServiceW.Call(svc, 0, 0); r == 0 {
		if e, ok := err.(syscall.Errno); ok && e == 1056 { // already running: it looks again before it stops
			return nil
		}
		return errors.New("can't start the settings helper: " + err.Error())
	}
	return nil
}

// webSaveSDDLs are the folders' permissions.
func webSaveSDDLs() (root, in, out string) {
	svc, helper := platform.ServiceSID(platform.SvcName), platform.ServiceSID(platform.SettingsSvcName)
	base := "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	root = base + "(A;;0x1200a9;;;" + svc + ")" + platform.SettingsACE()
	in = base + "(A;;0x100003;;;" + svc + ")(A;OICIIO;FA;;;CO)" + platform.SettingsACE() // list and add files; its own files
	out = base + "(A;OICI;0x1200a9;;;" + svc + ")(A;OICI;FA;;;" + helper + ")"
	return
}

// prepareWebSave makes the folders (elevated: install, msi-configure).
func prepareWebSave() error {
	root := WebSaveDir()
	if root == "" {
		return nil
	}
	rs, is, os_ := webSaveSDDLs()
	for _, d := range []struct{ path, sddl string }{{root, rs}, {filepath.Join(root, "in"), is}, {filepath.Join(root, "out"), os_}} {
		if fi, err := os.Lstat(d.path); err == nil && (!fi.IsDir() || isReparse(d.path)) {
			if err := os.RemoveAll(d.path); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(d.path, 0o700); err != nil {
			return err
		}
		if err := platform.SetFolderSDDL(d.path, d.sddl); err != nil {
			return errors.New("setting permissions on " + d.path + ": " + err.Error())
		}
	}
	return nil
}

// settingsServiceSDDL: SYSTEM and Administrators as usual, everyone may ask
// its state, and the main service may start it, nothing more.
func settingsServiceSDDL() string {
	return "D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)(A;;LCRP;;;" + platform.ServiceSID(platform.SvcName) + ")"
}

// InstallSettingsService creates (or updates) the helper service for the
// program at exe, and its folders.
func InstallSettingsService(exe string) error {
	if err := prepareWebSave(); err != nil {
		return err
	}
	scm, _, err := platform.ProcOpenSCManagerW.Call(0, 0, 0xF003F) // SC_MANAGER_ALL_ACCESS
	if scm == 0 {
		return err
	}
	defer platform.ProcCloseServiceHandle.Call(scm)
	bin := `"` + exe + `" settings-service`
	name := platform.U16(platform.SettingsSvcName)
	svc, _, _ := platform.ProcOpenServiceW.Call(scm, uintptr(unsafe.Pointer(name)), 0xF01FF)
	if svc == 0 {
		svc, _, err = platform.ProcCreateServiceW.Call(scm, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(platform.U16(platform.SettingsSvcDisplayName))),
			0xF01FF, 0x10, 3, 1, // SERVICE_ALL_ACCESS, WIN32_OWN_PROCESS, DEMAND_START, ERROR_NORMAL
			uintptr(unsafe.Pointer(platform.U16(bin))), 0, 0, 0, 0, 0) // LocalSystem
		if svc == 0 {
			return err
		}
	} else {
		const noChange = 0xFFFFFFFF
		if r, _, err := platform.ProcChangeServiceConfigW.Call(svc, noChange, 3, noChange,
			uintptr(unsafe.Pointer(platform.U16(bin))), 0, 0, 0, 0, 0, 0); r == 0 {
			platform.ProcCloseServiceHandle.Call(svc)
			return err
		}
	}
	defer platform.ProcCloseServiceHandle.Call(svc)
	desc := struct{ d *uint16 }{platform.U16(platform.SettingsSvcDescription)}
	platform.ProcChangeServiceConfig2W.Call(svc, 1, uintptr(unsafe.Pointer(&desc))) // SERVICE_CONFIG_DESCRIPTION
	// A write-restricted token: it writes only where its own SID may.
	sid := struct{ Type uint32 }{3} // SERVICE_SID_TYPE_RESTRICTED
	if r, _, err := platform.ProcChangeServiceConfig2W.Call(svc, 5, uintptr(unsafe.Pointer(&sid))); r == 0 {
		return errors.New("making the settings helper's token write-restricted: " + err.Error())
	}
	// And none of LocalSystem's privileges but passing through folders.
	privs := append(platform.Utf16z("SeChangeNotifyPrivilege"), 0)
	req := struct{ p *uint16 }{&privs[0]}
	if r, _, err := platform.ProcChangeServiceConfig2W.Call(svc, 6, uintptr(unsafe.Pointer(&req))); r == 0 { // SERVICE_CONFIG_REQUIRED_PRIVILEGES_INFO
		return errors.New("limiting the settings helper's privileges: " + err.Error())
	}
	return platform.SetServiceSDDL(svc, settingsServiceSDDL())
}

// RemoveSettingsService deletes the helper service and its folders
// (uninstall).
func RemoveSettingsService() {
	scm, _, _ := platform.ProcOpenSCManagerW.Call(0, 0, 0x0001)
	if scm != 0 {
		svc, _, _ := platform.ProcOpenServiceW.Call(scm, uintptr(unsafe.Pointer(platform.U16(platform.SettingsSvcName))), 0x00010000|0x0020) // DELETE | STOP
		if svc != 0 {
			var st platform.ServiceStatus
			platform.ProcControlService.Call(svc, SvcCtrlStop, uintptr(unsafe.Pointer(&st)))
			platform.ProcDeleteService.Call(svc)
			platform.ProcCloseServiceHandle.Call(svc)
		}
		platform.ProcCloseServiceHandle.Call(scm)
	}
	if d := WebSaveDir(); d != "" {
		os.RemoveAll(d)
	}
}

// RemoveWebSave deletes the folders.
func RemoveWebSave() { RemoveSettingsService() }
