// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"syscall"
	"unsafe"
)

// The web page's settings helper on Windows (#80): a second, demand-start
// service, LocalSystem with a write-restricted token
// (SERVICE_SID_TYPE_RESTRICTED), so it can write only where its own SID,
// NT SERVICE\droptrace-settings, is allowed to. The main service may start it.
const (
	SettingsSvcName        = SvcName + "-settings"
	SettingsSvcDisplayName = "DropTrace settings helper"
	SettingsSvcDescription = "Saves the settings changed on DropTrace's web page, then stops. It can write only DropTrace's own folders. Started by the DropTrace service when needed."
)

var procSetServiceObjectSecurity = modAdvapi32.NewProc("SetServiceObjectSecurity")

// SettingsACE lets the settings helper's own SID change a DropTrace folder
// (and what's in it): it's on every folder DropTrace makes, so the helper's
// write-restricted token can write there and nowhere else.
func SettingsACE() string { return "(A;OICI;FA;;;" + ServiceSID(SettingsSvcName) + ")" }

// FileLinks is how many names an open file has.
func FileLinks(f *os.File) (uint32, error) {
	var fi syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &fi); err != nil {
		return 0, err
	}
	return fi.NumberOfLinks, nil
}

// SetServiceSDDL sets a service's permissions (its DACL) from SDDL.
func SetServiceSDDL(svc uintptr, sddl string) error {
	var sd uintptr
	r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(uintptr(unsafe.Pointer(U16(sddl))), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return err
	}
	defer procLocalFree.Call(sd)
	if r, _, err := procSetServiceObjectSecurity.Call(svc, 0x4, sd); r == 0 { // DACL_SECURITY_INFORMATION
		return err
	}
	return nil
}
