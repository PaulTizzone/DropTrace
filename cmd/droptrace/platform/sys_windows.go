// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

// Small Windows facts: disk space, clock sync, the service's state, and the
// Windows Application event log.

func DiskSpace(dir string) (free, total int64, err error) {
	var avail, tot, totFree uint64
	r, _, e := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(U16(dir))),
		uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&tot)), uintptr(unsafe.Pointer(&totFree)))
	if r == 0 {
		return 0, 0, e
	}
	return int64(avail), int64(tot), nil
}

// ---- clock sync, from Windows Time (w32tm) ----

var clockCache struct {
	sync.Mutex
	ok      int
	why     string
	raw     int // w32tm's own last answer, before W32ConfirmNotSynced
	at      time.Time
	running bool
}

// ClockStatus returns 1 synced, 0 not synced (with why), -1 unknown (with
// why, when there's one). The check runs w32tm in the background every ten
// minutes; callers get the last answer straight away.
func ClockStatus() (int, string) {
	clockCache.Lock()
	defer clockCache.Unlock()
	if clockCache.at.IsZero() {
		clockCache.ok, clockCache.raw = -1, -1
	}
	if !clockCache.running && time.Since(clockCache.at) > 10*time.Minute {
		clockCache.running = true
		go func() {
			raw, why := queryW32Time()
			clockCache.Lock()
			ok, why := W32ConfirmNotSynced(clockCache.raw, raw, why)
			clockCache.ok, clockCache.why, clockCache.raw, clockCache.at, clockCache.running = ok, why, raw, time.Now(), false
			clockCache.Unlock()
		}()
	}
	return clockCache.ok, clockCache.why
}

func queryW32Time() (int, string) {
	// A hung w32tm would otherwise stop the clock checks for good.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, SysTool("w32tm.exe"), "/query", "/status")          // #nosec G204 G702 -- w32tm by full path, fixed arguments
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.CombinedOutput()
	return ParseW32TimeStatus(string(out), err)
}

// ParseW32TimeStatus reads `w32tm /query /status`. The source names aren't
// translated, so they're checked first; the English labels are a fallback.
func ParseW32TimeStatus(out string, err error) (int, string) {
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "0x80070426"), strings.Contains(low, "has not been started"):
		// Windows Time on many desktops only starts when it's time to sync, so
		// "not running" doesn't mean the clock is wrong.
		return -1, W32TimeStopped
	case strings.Contains(low, "free-running system clock"):
		return 0, "Windows Time is free-running, with no time source"
	case strings.Contains(low, "local cmos clock"):
		return 0, "Windows Time is using the local hardware clock, with no time source"
	case strings.Contains(low, "(not synchronized)"), strings.Contains(low, "leap indicator: 3"):
		return 0, "Windows Time says it isn't synchronised"
	case strings.Contains(low, "last successful sync time: unspecified"):
		return 0, "Windows Time has never synchronised"
	case err != nil:
		return -1, ""
	case strings.Contains(low, "source:"), strings.Contains(low, "leap indicator: 0"):
		return 1, ""
	}
	return -1, ""
}

// ---- the service's state ----

const (
	SvcName        = about.Name
	SvcDisplayName = "DropTrace"
	SvcDescription = "Logs internet dropouts as evidence for your ISP: pings internet targets, your router and the ISP's routers every few seconds and works out where the pings stopped during each dropout. https://github.com/PaulTizzone/droptrace"
)

type ServiceStatus struct {
	ServiceType             uint32
	CurrentState            uint32
	ControlsAccepted        uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
	CheckPoint              uint32
	WaitHint                uint32
}

const (
	SvcStopped         = 1
	SvcStartPending    = 2
	SvcStopPending     = 3
	SvcRunning         = 4
	ErrServiceNotExist = 1060
)

// QueryServiceState returns the SCM state, or 0 when it isn't installed.
func QueryServiceState() (uint32, error) {
	scm, _, err := ProcOpenSCManagerW.Call(0, 0, 0x0001) // SC_MANAGER_CONNECT
	if scm == 0 {
		return 0, err
	}
	defer ProcCloseServiceHandle.Call(scm)
	svc, _, err := ProcOpenServiceW.Call(scm, uintptr(unsafe.Pointer(U16(SvcName))), 0x0004) // SERVICE_QUERY_STATUS
	if svc == 0 {
		if e, ok := err.(syscall.Errno); ok && e == ErrServiceNotExist {
			return 0, nil
		}
		return 0, err
	}
	defer ProcCloseServiceHandle.Call(svc)
	var st ServiceStatus
	if r, _, err := ProcQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st))); r == 0 {
		return 0, err
	}
	return st.CurrentState, nil
}

func ServiceStateText() string {
	st, err := QueryServiceState()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	switch st {
	case 0:
		return "not installed"
	case SvcStopped:
		return "stopped"
	case SvcStartPending:
		return "starting"
	case SvcStopPending:
		return "stopping"
	case SvcRunning:
		return "running"
	}
	return fmt.Sprintf("state %d", st)
}

// ---- Windows Application event log ----

const (
	evError   = 0x0001
	evWarning = 0x0002
	evInfo    = 0x0004
)

var eventLog struct {
	sync.Mutex
	h uintptr
}

// writeEvent adds an entry to the Application log under "droptrace".
// The installer registers the source with .NET's generic message file, so the
// text shows properly in Event Viewer; unregistered, it still gets logged.
func writeEvent(kind uint16, id uint32, text string) {
	eventLog.Lock()
	defer eventLog.Unlock()
	if eventLog.h == 0 {
		h, _, _ := procRegisterEventSourceW.Call(0, uintptr(unsafe.Pointer(U16(about.Name))))
		if h == 0 {
			return
		}
		eventLog.h = h
	}
	if len(text) > 30000 {
		text = text[:30000]
	}
	msg := U16(text)
	strs := []*uint16{msg}
	procReportEventW.Call(eventLog.h, uintptr(kind), 0, uintptr(id), 0, 1, 0, uintptr(unsafe.Pointer(&strs[0])), 0)
}

func LogError(text string) { writeEvent(evError, 3, text) }
func LogInfo(text string)  { writeEvent(evInfo, 1, text) }
func LogWarn(text string)  { writeEvent(evWarning, 2, text) }

// LogSignIn writes a web page sign-in to the Application log, with its own
// event ID (10 signed in, 11 failed, 12 locked out) for a SIEM to pick out.
func LogSignIn(kind int, text string) {
	if kind == SignInOK {
		writeEvent(evInfo, uint32(kind), text)
		return
	}
	writeEvent(evWarning, uint32(kind), text) // #nosec G115 -- an event ID, a small constant
}

// WiredOrWifi is left to the adapter watcher on Windows (see connectionKind).
func WiredOrWifi(string) string { return "" }

// ClockAdvice is what the "clock not synchronised" event says.
func ClockAdvice(why string) string {
	return "Windows Time reports: " + why + ". Turn on time sync (Settings > Time & language, or w32tm /resync), so the timestamps can be trusted."
}
