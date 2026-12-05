package main

import (
	"syscall"
	"unsafe"
)

// Windows API calls, straight from the system DLLs. Only the standard library
// is used, so there is nothing extra to download or trust.

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modIphlpapi = syscall.NewLazyDLL("iphlpapi.dll")
	modOle32    = syscall.NewLazyDLL("ole32.dll")
	modComdlg32 = syscall.NewLazyDLL("comdlg32.dll")
	modWlanapi  = syscall.NewLazyDLL("wlanapi.dll")
	modShlwapi  = syscall.NewLazyDLL("shlwapi.dll")
)

var (
	procGetDiskFreeSpaceExW      = modKernel32.NewProc("GetDiskFreeSpaceExW")
	procCreateMutexW             = modKernel32.NewProc("CreateMutexW")
	procGetModuleHandleW         = modKernel32.NewProc("GetModuleHandleW")
	procCreateToolhelp32Snapshot = modKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW          = modKernel32.NewProc("Process32FirstW")
	procProcess32NextW           = modKernel32.NewProc("Process32NextW")
	procTerminateProcess         = modKernel32.NewProc("TerminateProcess")
	procProcessIdToSessionId     = modKernel32.NewProc("ProcessIdToSessionId")
	procGetConsoleWindow         = modKernel32.NewProc("GetConsoleWindow")

	procRegisterClassExW              = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW               = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW                = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow                 = modUser32.NewProc("DestroyWindow")
	procShowWindow                    = modUser32.NewProc("ShowWindow")
	procUpdateWindow                  = modUser32.NewProc("UpdateWindow")
	procGetMessageW                   = modUser32.NewProc("GetMessageW")
	procTranslateMessage              = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW              = modUser32.NewProc("DispatchMessageW")
	procPostMessageW                  = modUser32.NewProc("PostMessageW")
	procPostQuitMessage               = modUser32.NewProc("PostQuitMessage")
	procLoadCursorW                   = modUser32.NewProc("LoadCursorW")
	procCreatePopupMenu               = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW                   = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu                = modUser32.NewProc("TrackPopupMenu")
	procSetForegroundWindow           = modUser32.NewProc("SetForegroundWindow")
	procDestroyMenu                   = modUser32.NewProc("DestroyMenu")
	procGetCursorPos                  = modUser32.NewProc("GetCursorPos")
	procRegisterWindowMessageW        = modUser32.NewProc("RegisterWindowMessageW")
	procMessageBoxW                   = modUser32.NewProc("MessageBoxW")
	procSetWindowPos                  = modUser32.NewProc("SetWindowPos")
	procGetClientRect                 = modUser32.NewProc("GetClientRect")
	procCreateIconFromResourceEx      = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon                   = modUser32.NewProc("DestroyIcon")
	procSendMessageW                  = modUser32.NewProc("SendMessageW")
	procFindWindowW                   = modUser32.NewProc("FindWindowW")
	procIsIconic                      = modUser32.NewProc("IsIconic")
	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = modUser32.NewProc("SetProcessDPIAware")
	procGetDpiForWindow               = modUser32.NewProc("GetDpiForWindow")
	procGetSystemMetrics              = modUser32.NewProc("GetSystemMetrics")
	procSystemParametersInfoW         = modUser32.NewProc("SystemParametersInfoW")
	procSetWindowTextW                = modUser32.NewProc("SetWindowTextW")
	procIsWindowVisible               = modUser32.NewProc("IsWindowVisible")

	procShellNotifyIconW     = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteExW      = modShell32.NewProc("ShellExecuteExW")
	procShellExecuteW        = modShell32.NewProc("ShellExecuteW")
	procSHBrowseForFolderW   = modShell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = modShell32.NewProc("SHGetPathFromIDListW")
	procIsUserAnAdmin        = modShell32.NewProc("IsUserAnAdmin")

	procGetSaveFileNameW = modComdlg32.NewProc("GetSaveFileNameW")

	procCoInitializeEx = modOle32.NewProc("CoInitializeEx")
	procCoTaskMemFree  = modOle32.NewProc("CoTaskMemFree")

	procSHCreateMemStream = modShlwapi.NewProc("SHCreateMemStream")

	procOpenSCManagerW                                       = modAdvapi32.NewProc("OpenSCManagerW")
	procOpenServiceW                                         = modAdvapi32.NewProc("OpenServiceW")
	procCreateServiceW                                       = modAdvapi32.NewProc("CreateServiceW")
	procDeleteService                                        = modAdvapi32.NewProc("DeleteService")
	procStartServiceW                                        = modAdvapi32.NewProc("StartServiceW")
	procControlService                                       = modAdvapi32.NewProc("ControlService")
	procQueryServiceStatus                                   = modAdvapi32.NewProc("QueryServiceStatus")
	procChangeServiceConfig2W                                = modAdvapi32.NewProc("ChangeServiceConfig2W")
	procCloseServiceHandle                                   = modAdvapi32.NewProc("CloseServiceHandle")
	procStartServiceCtrlDispatcherW                          = modAdvapi32.NewProc("StartServiceCtrlDispatcherW")
	procRegisterServiceCtrlHandlerExW                        = modAdvapi32.NewProc("RegisterServiceCtrlHandlerExW")
	procSetServiceStatus                                     = modAdvapi32.NewProc("SetServiceStatus")
	procRegisterEventSourceW                                 = modAdvapi32.NewProc("RegisterEventSourceW")
	procReportEventW                                         = modAdvapi32.NewProc("ReportEventW")
	procDeregisterEventSource                                = modAdvapi32.NewProc("DeregisterEventSource")
	procRegCreateKeyExW                                      = modAdvapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW                                       = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteTreeW                                       = modAdvapi32.NewProc("RegDeleteTreeW")
	procRegDeleteValueW                                      = modAdvapi32.NewProc("RegDeleteValueW")
	procConvertStringSecurityDescriptorToSecurityDescriptorW = modAdvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procGetSecurityDescriptorDacl                            = modAdvapi32.NewProc("GetSecurityDescriptorDacl")
	procGetSecurityDescriptorOwner                           = modAdvapi32.NewProc("GetSecurityDescriptorOwner")
	procSetNamedSecurityInfoW                                = modAdvapi32.NewProc("SetNamedSecurityInfoW")

	procIcmpCreateFile       = modIphlpapi.NewProc("IcmpCreateFile")
	procIcmp6CreateFile      = modIphlpapi.NewProc("Icmp6CreateFile")
	procIcmpCloseHandle      = modIphlpapi.NewProc("IcmpCloseHandle")
	procIcmpSendEcho2Ex      = modIphlpapi.NewProc("IcmpSendEcho2Ex")
	procIcmp6SendEcho2       = modIphlpapi.NewProc("Icmp6SendEcho2")
	procGetBestRoute         = modIphlpapi.NewProc("GetBestRoute")
	procGetIpForwardTable    = modIphlpapi.NewProc("GetIpForwardTable")
	procGetAdaptersAddresses = modIphlpapi.NewProc("GetAdaptersAddresses")

	procWlanOpenHandle     = modWlanapi.NewProc("WlanOpenHandle")
	procWlanCloseHandle    = modWlanapi.NewProc("WlanCloseHandle")
	procWlanEnumInterfaces = modWlanapi.NewProc("WlanEnumInterfaces")
	procWlanQueryInterface = modWlanapi.NewProc("WlanQueryInterface")
	procWlanFreeMemory     = modWlanapi.NewProc("WlanFreeMemory")
)

// u16 makes a NUL-terminated UTF-16 string for an API call.
func u16(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("")
	}
	return p
}

// fromU16 reads a NUL-terminated UTF-16 string the system handed back.
func fromU16(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for ptr := unsafe.Pointer(p); ; ptr = unsafe.Add(ptr, 2) {
		c := *(*uint16)(ptr)
		if c == 0 {
			break
		}
		s = append(s, c)
		if len(s) > 32768 {
			break
		}
	}
	return syscall.UTF16ToString(s)
}

func fromU16ptr(p uintptr) string { return fromU16((*uint16)(winPtr(p))) }

// winPtr turns an address that Windows handed over as a number (a window
// message's lparam, a COM object, a string Windows allocated) into a pointer.
// That memory belongs to Windows, not Go's heap, so Go's garbage collector
// never moves or frees it and the conversion is safe. Reading the uintptr's
// own storage as a pointer says so explicitly, which is why go vet doesn't
// warn here (its "possible misuse of unsafe.Pointer" check is about Go memory).
func winPtr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// isElevated says whether this process has administrator rights right now.
func isElevated() bool {
	r, _, _ := procIsUserAnAdmin.Call()
	return r != 0
}
