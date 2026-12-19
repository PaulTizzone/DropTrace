// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/window"
)

// Shortcuts (.lnk) for installs without the MSI, made through the Windows
// shell's own IShellLink COM object. No PowerShell: under application control
// (WDAC, AppLocker) PowerShell runs in Constrained Language Mode, where
// New-Object -ComObject fails, and it used to fail without a word.

var (
	procCoCreateInstance = platform.ModOle32.NewProc("CoCreateInstance")
	procCoUninitialize   = platform.ModOle32.NewProc("CoUninitialize")
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidShellLink  = comGUID{0x00021401, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW  = comGUID{0x000214F9, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile = comGUID{0x0000010B, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// Method numbers in the vtables (IUnknown's three come first).
const (
	shellLinkSetDescription      = 7
	shellLinkSetWorkingDirectory = 9
	shellLinkSetArguments        = 11
	shellLinkSetIconLocation     = 17
	shellLinkSetPath             = 20
	persistFileSave              = 6
)

// makeShortcut writes the shortcut lnk to target, run with args.
func makeShortcut(lnk, target, args string) error {
	// COM objects belong to the thread that made them.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch hr, _, _ := platform.ProcCoInitializeEx.Call(0, 0x2); hr { // COINIT_APARTMENTTHREADED
	case 0, 1: // S_OK, S_FALSE (already initialised on this thread): each needs its CoUninitialize
		defer procCoUninitialize.Call()
	case 0x80010106: // RPC_E_CHANGED_MODE: initialised another way, which works too
	default:
		return fmt.Errorf("starting COM: %s", hresultText(hr))
	}

	var link uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&link))); hr != 0 {
		return fmt.Errorf("the shell's shortcut object: %s", hresultText(hr))
	}
	defer window.ComRelease(link)

	for _, set := range []struct {
		method int
		value  string
		what   string
	}{
		{shellLinkSetPath, target, "target"},
		{shellLinkSetWorkingDirectory, filepath.Dir(target), "folder"},
		{shellLinkSetArguments, args, "arguments"},
		{shellLinkSetDescription, "DropTrace: internet dropout monitor", "description"},
	} {
		s, err := syscall.UTF16PtrFromString(set.value)
		if err != nil {
			return err
		}
		if hr, _, _ := syscall.SyscallN(comMethod(link, set.method), link, uintptr(unsafe.Pointer(s))); hr != 0 {
			return fmt.Errorf("setting the shortcut's %s: %s", set.what, hresultText(hr))
		}
	}
	icon, _ := syscall.UTF16PtrFromString(target)
	syscall.SyscallN(comMethod(link, shellLinkSetIconLocation), link, uintptr(unsafe.Pointer(icon)), 0)

	// The pointers go straight into SyscallN (not through a helper), so Go
	// keeps what they point to alive and in place for the call.
	var file uintptr
	if hr, _, _ := syscall.SyscallN(comMethod(link, 0), link, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&file))); hr != 0 { // QueryInterface
		return fmt.Errorf("the shortcut's file interface: %s", hresultText(hr))
	}
	defer window.ComRelease(file)
	path, err := syscall.UTF16PtrFromString(lnk)
	if err != nil {
		return err
	}
	if hr, _, _ := syscall.SyscallN(comMethod(file, persistFileSave), file, uintptr(unsafe.Pointer(path)), 1); hr != 0 {
		return fmt.Errorf("saving %s: %s", lnk, hresultText(hr))
	}
	return nil
}

// comMethod is method idx of a COM object's vtable.
func comMethod(obj uintptr, idx int) uintptr {
	vtbl := *(*unsafe.Pointer)(platform.WinPtr(obj))
	return *(*uintptr)(unsafe.Add(vtbl, uintptr(idx)*unsafe.Sizeof(uintptr(0))))
}

// hresultText is a COM error's message, with its code.
func hresultText(hr uintptr) string {
	code := uint32(hr)                 // #nosec G115 -- an HRESULT, 32 bits by the API, shown as hex
	if code&0xFFFF0000 == 0x80070000 { // a Win32 error wrapped as an HRESULT
		return fmt.Sprintf("%v (0x%08X)", syscall.Errno(code&0xFFFF), code)
	}
	return fmt.Sprintf("error 0x%08X", code)
}

// shortcutProblem is what `check` says when an install without the MSI has
// the desktop app but no Start menu shortcut for it, or "".
func shortcutProblem() string {
	if installedByMSI() {
		return ""
	}
	if _, err := os.Stat(filepath.Join(platform.ProgramDir(), platform.TrayExeName)); err != nil {
		return ""
	}
	if _, err := os.Stat(system.StartMenuShortcut()); err == nil {
		return ""
	}
	return "The Start menu shortcut for the desktop app is missing: run `droptrace install` again as an administrator, or open " + filepath.Join(platform.ProgramDir(), platform.TrayExeName) + " directly"
}
