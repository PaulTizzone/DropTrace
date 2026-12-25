// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"strings"
	"syscall"
	"unsafe"
)

// Windows API calls, straight from the system DLLs. Only the standard library
// is used, so there is nothing extra to download or trust.

var (
	ModKernel32 = syscall.NewLazyDLL("kernel32.dll")
	ModUser32   = syscall.NewLazyDLL("user32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	ModIphlpapi = syscall.NewLazyDLL(SysTool("iphlpapi.dll")) // these three by full path: not KnownDLLs, so a copy beside the program would be loaded first
	ModOle32    = syscall.NewLazyDLL("ole32.dll")
	ModComdlg32 = syscall.NewLazyDLL("comdlg32.dll")
	modWlanapi  = syscall.NewLazyDLL(SysTool("wlanapi.dll"))
)

var (
	procGetDiskFreeSpaceExW      = ModKernel32.NewProc("GetDiskFreeSpaceExW")
	ProcCreateMutexW             = ModKernel32.NewProc("CreateMutexW")
	ProcGetModuleHandleW         = ModKernel32.NewProc("GetModuleHandleW")
	ProcCreateToolhelp32Snapshot = ModKernel32.NewProc("CreateToolhelp32Snapshot")
	ProcProcess32FirstW          = ModKernel32.NewProc("Process32FirstW")
	ProcProcess32NextW           = ModKernel32.NewProc("Process32NextW")
	ProcTerminateProcess         = ModKernel32.NewProc("TerminateProcess")

	ProcRegisterClassExW              = ModUser32.NewProc("RegisterClassExW")
	ProcCreateWindowExW               = ModUser32.NewProc("CreateWindowExW")
	ProcDefWindowProcW                = ModUser32.NewProc("DefWindowProcW")
	ProcDestroyWindow                 = ModUser32.NewProc("DestroyWindow")
	ProcShowWindow                    = ModUser32.NewProc("ShowWindow")
	ProcUpdateWindow                  = ModUser32.NewProc("UpdateWindow")
	ProcGetMessageW                   = ModUser32.NewProc("GetMessageW")
	ProcTranslateMessage              = ModUser32.NewProc("TranslateMessage")
	ProcDispatchMessageW              = ModUser32.NewProc("DispatchMessageW")
	ProcPostMessageW                  = ModUser32.NewProc("PostMessageW")
	ProcPostQuitMessage               = ModUser32.NewProc("PostQuitMessage")
	ProcLoadCursorW                   = ModUser32.NewProc("LoadCursorW")
	ProcCreatePopupMenu               = ModUser32.NewProc("CreatePopupMenu")
	ProcAppendMenuW                   = ModUser32.NewProc("AppendMenuW")
	ProcTrackPopupMenu                = ModUser32.NewProc("TrackPopupMenu")
	ProcSetForegroundWindow           = ModUser32.NewProc("SetForegroundWindow")
	ProcDestroyMenu                   = ModUser32.NewProc("DestroyMenu")
	ProcGetCursorPos                  = ModUser32.NewProc("GetCursorPos")
	ProcRegisterWindowMessageW        = ModUser32.NewProc("RegisterWindowMessageW")
	ProcMessageBoxW                   = ModUser32.NewProc("MessageBoxW")
	ProcGetClientRect                 = ModUser32.NewProc("GetClientRect")
	ProcCreateIconFromResourceEx      = ModUser32.NewProc("CreateIconFromResourceEx")
	ProcDestroyIcon                   = ModUser32.NewProc("DestroyIcon")
	ProcSendMessageW                  = ModUser32.NewProc("SendMessageW")
	ProcFindWindowW                   = ModUser32.NewProc("FindWindowW")
	ProcIsIconic                      = ModUser32.NewProc("IsIconic")
	ProcSetProcessDpiAwarenessContext = ModUser32.NewProc("SetProcessDpiAwarenessContext")
	ProcSetProcessDPIAware            = ModUser32.NewProc("SetProcessDPIAware")
	ProcGetDpiForWindow               = ModUser32.NewProc("GetDpiForWindow")
	ProcGetSystemMetrics              = ModUser32.NewProc("GetSystemMetrics")
	ProcSystemParametersInfoW         = ModUser32.NewProc("SystemParametersInfoW")

	ProcShellNotifyIconW     = modShell32.NewProc("Shell_NotifyIconW")
	ProcShellExecuteExW      = modShell32.NewProc("ShellExecuteExW")
	ProcShellExecuteW        = modShell32.NewProc("ShellExecuteW")
	ProcSHBrowseForFolderW   = modShell32.NewProc("SHBrowseForFolderW")
	ProcSHGetPathFromIDListW = modShell32.NewProc("SHGetPathFromIDListW")
	procSHGetKnownFolderPath = modShell32.NewProc("SHGetKnownFolderPath")
	procIsUserAnAdmin        = modShell32.NewProc("IsUserAnAdmin")

	ProcGetSaveFileNameW = ModComdlg32.NewProc("GetSaveFileNameW")

	ProcCoInitializeEx = ModOle32.NewProc("CoInitializeEx")
	ProcCoTaskMemFree  = ModOle32.NewProc("CoTaskMemFree")

	ProcOpenSCManagerW                                       = modAdvapi32.NewProc("OpenSCManagerW")
	ProcOpenServiceW                                         = modAdvapi32.NewProc("OpenServiceW")
	ProcCreateServiceW                                       = modAdvapi32.NewProc("CreateServiceW")
	ProcDeleteService                                        = modAdvapi32.NewProc("DeleteService")
	ProcStartServiceW                                        = modAdvapi32.NewProc("StartServiceW")
	ProcControlService                                       = modAdvapi32.NewProc("ControlService")
	ProcQueryServiceStatus                                   = modAdvapi32.NewProc("QueryServiceStatus")
	ProcChangeServiceConfig2W                                = modAdvapi32.NewProc("ChangeServiceConfig2W")
	ProcChangeServiceConfigW                                 = modAdvapi32.NewProc("ChangeServiceConfigW")
	ProcCloseServiceHandle                                   = modAdvapi32.NewProc("CloseServiceHandle")
	ProcStartServiceCtrlDispatcherW                          = modAdvapi32.NewProc("StartServiceCtrlDispatcherW")
	ProcRegisterServiceCtrlHandlerExW                        = modAdvapi32.NewProc("RegisterServiceCtrlHandlerExW")
	ProcSetServiceStatus                                     = modAdvapi32.NewProc("SetServiceStatus")
	procRegisterEventSourceW                                 = modAdvapi32.NewProc("RegisterEventSourceW")
	procReportEventW                                         = modAdvapi32.NewProc("ReportEventW")
	procRegCreateKeyExW                                      = modAdvapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW                                       = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteTreeW                                       = modAdvapi32.NewProc("RegDeleteTreeW")
	procConvertStringSecurityDescriptorToSecurityDescriptorW = modAdvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procGetSecurityDescriptorDacl                            = modAdvapi32.NewProc("GetSecurityDescriptorDacl")
	procGetSecurityDescriptorOwner                           = modAdvapi32.NewProc("GetSecurityDescriptorOwner")
	procSetNamedSecurityInfoW                                = modAdvapi32.NewProc("SetNamedSecurityInfoW")

	ProcIcmpCreateFile       = ModIphlpapi.NewProc("IcmpCreateFile")
	ProcIcmp6CreateFile      = ModIphlpapi.NewProc("Icmp6CreateFile")
	ProcIcmpCloseHandle      = ModIphlpapi.NewProc("IcmpCloseHandle")
	ProcIcmpSendEcho2Ex      = ModIphlpapi.NewProc("IcmpSendEcho2Ex")
	ProcIcmp6SendEcho2       = ModIphlpapi.NewProc("Icmp6SendEcho2")
	ProcGetBestRoute         = ModIphlpapi.NewProc("GetBestRoute")
	ProcGetIpForwardTable    = ModIphlpapi.NewProc("GetIpForwardTable")
	ProcGetAdaptersAddresses = ModIphlpapi.NewProc("GetAdaptersAddresses")
	ProcGetIfEntry2          = ModIphlpapi.NewProc("GetIfEntry2")

	ProcWlanOpenHandle     = modWlanapi.NewProc("WlanOpenHandle")
	ProcWlanCloseHandle    = modWlanapi.NewProc("WlanCloseHandle")
	ProcWlanEnumInterfaces = modWlanapi.NewProc("WlanEnumInterfaces")
	ProcWlanQueryInterface = modWlanapi.NewProc("WlanQueryInterface")
	ProcWlanFreeMemory     = modWlanapi.NewProc("WlanFreeMemory")
)

// U16 makes a NUL-terminated UTF-16 string for an API call.
func U16(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("")
	}
	return p
}

// FromU16 reads a NUL-terminated UTF-16 string the system handed back.
func FromU16(p *uint16) string { return fromU16(p, 32768) }

// fromU16 stops after max characters, in case the string never ends.
func fromU16(p *uint16, max int) string {
	if p == nil {
		return ""
	}
	n := 0
	for ptr := unsafe.Pointer(p); n < max && *(*uint16)(ptr) != 0; ptr = unsafe.Add(ptr, 2) {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

func FromU16ptr(p uintptr) string { return FromU16((*uint16)(WinPtr(p))) }

// MessageFromU16ptr reads a message from the page, which can carry a photo
// (10 MB, as base64) or a picture of a graph: FromU16's limit would cut it.
func MessageFromU16ptr(p uintptr) string { return fromU16((*uint16)(WinPtr(p)), 64<<20) }

// WinPtr turns an address that Windows handed over as a number (a window
// message's lparam, a COM object, a string Windows allocated) into a pointer.
// That memory belongs to Windows, not Go's heap, so Go's garbage collector
// never moves or frees it and the conversion is safe. Reading the uintptr's
// own storage as a pointer says so explicitly, which is why go vet doesn't
// warn here (its "possible misuse of unsafe.Pointer" check is about Go memory).
func WinPtr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func BoolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// IsElevated says whether this process has administrator rights right now.
func IsElevated() bool {
	r, _, _ := procIsUserAnAdmin.Call()
	return r != 0
}

// Utf16z is s as a NUL-terminated UTF-16 string for Windows. A NUL inside s
// would end the string early, so any is dropped (they never come from
// DropTrace's own text).
func Utf16z(s string) []uint16 {
	u, _ := syscall.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	return u
}

// RoamingAppData is this process's account's own Roaming AppData folder, from
// Windows rather than %APPDATA%: an MSI custom action that runs as the person
// may not have their environment.
func RoamingAppData() (string, error) {
	folderID := syscall.GUID{Data1: 0x3EB685DB, Data2: 0x65F9, Data3: 0x4CF6, Data4: [8]byte{0xA0, 0x3A, 0xE3, 0xEF, 0x65, 0x72, 0x9F, 0x3D}} // FOLDERID_RoamingAppData
	var p *uint16
	r, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&folderID)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if p != nil {
		defer ProcCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	}
	if r != 0 || p == nil {
		return "", syscall.Errno(r)
	}
	return syscall.UTF16ToString(unsafe.Slice(p, wcslen(p))), nil
}

// wcslen is the length of a NUL-terminated UTF-16 string.
func wcslen(p *uint16) int {
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; ptr = unsafe.Add(ptr, 2) {
		n++
	}
	return n
}
