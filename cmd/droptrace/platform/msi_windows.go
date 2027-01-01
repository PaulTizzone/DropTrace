// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	procOpenMutexW   = ModKernel32.NewProc("OpenMutexW")
	procReleaseMutex = ModKernel32.NewProc("ReleaseMutex")
)

// MSIBusy says whether Windows Installer is installing something: it holds
// this mutex while it does.
func MSIBusy() bool {
	const synchronizeOnly = 0x00100000
	runtime.LockOSThread() // a mutex belongs to the thread that took it
	defer runtime.UnlockOSThread()
	h, _, err := procOpenMutexW.Call(synchronizeOnly, 0, uintptr(unsafe.Pointer(U16(`Global\_MSIExecute`))))
	if h == 0 {
		return err == syscall.ERROR_ACCESS_DENIED // it's there, and can't be opened
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	got, _ := syscall.WaitForSingleObject(syscall.Handle(h), 0)
	if got == syscall.WAIT_TIMEOUT {
		return true
	}
	procReleaseMutex.Call(h)
	return false
}

// RunningAsSystem says whether this program runs as SYSTEM: a scheduled
// task's or an RMM's, with nobody at the screen.
func RunningAsSystem() bool {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return false
	}
	s, err := u.User.Sid.String()
	return err == nil && s == "S-1-5-18"
}
