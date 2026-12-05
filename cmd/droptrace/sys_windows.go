package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Small Windows facts: disk space, clock sync, the service's state, and the
// Windows Application event log.

func diskSpace(dir string) (free, total int64, err error) {
	var avail, tot, totFree uint64
	r, _, e := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(u16(dir))),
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
	at      time.Time
	running bool
}

// clockStatus returns 1 synced, 0 not synced (with why), -1 unknown. The
// check runs w32tm in the background every ten minutes; callers get the last
// answer straight away.
func clockStatus() (int, string) {
	clockCache.Lock()
	defer clockCache.Unlock()
	if clockCache.at.IsZero() {
		clockCache.ok = -1
	}
	if !clockCache.running && time.Since(clockCache.at) > 10*time.Minute {
		clockCache.running = true
		go func() {
			ok, why := queryW32Time()
			clockCache.Lock()
			clockCache.ok, clockCache.why, clockCache.at, clockCache.running = ok, why, time.Now(), false
			clockCache.Unlock()
		}()
	}
	return clockCache.ok, clockCache.why
}

func queryW32Time() (int, string) {
	// A hung w32tm would otherwise stop the clock checks for good.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sysTool("w32tm.exe"), "/query", "/status")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.CombinedOutput()
	return parseW32TimeStatus(string(out), err)
}

// parseW32TimeStatus reads `w32tm /query /status`. The source names aren't
// translated, so they're checked first; the English labels are a fallback.
func parseW32TimeStatus(out string, err error) (int, string) {
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "0x80070426"), strings.Contains(low, "has not been started"):
		// Windows Time on many desktops only starts when it's time to sync, so
		// "not running" doesn't mean the clock is wrong.
		return -1, ""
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
	svcName        = progName
	svcDisplayName = "DropTrace"
	svcDescription = "Logs internet dropouts as evidence for your ISP: pings internet targets, your router and the ISP's routers every few seconds and works out where each dropout happened. https://github.com/PaulTizzone/droptrace"
)

type serviceStatus struct {
	ServiceType             uint32
	CurrentState            uint32
	ControlsAccepted        uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
	CheckPoint              uint32
	WaitHint                uint32
}

const (
	svcStopped         = 1
	svcStartPending    = 2
	svcStopPending     = 3
	svcRunning         = 4
	errServiceNotExist = 1060
)

// queryServiceState returns the SCM state, or 0 when it isn't installed.
func queryServiceState() (uint32, error) {
	scm, _, err := procOpenSCManagerW.Call(0, 0, 0x0001) // SC_MANAGER_CONNECT
	if scm == 0 {
		return 0, err
	}
	defer procCloseServiceHandle.Call(scm)
	svc, _, err := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(u16(svcName))), 0x0004) // SERVICE_QUERY_STATUS
	if svc == 0 {
		if e, ok := err.(syscall.Errno); ok && e == errServiceNotExist {
			return 0, nil
		}
		return 0, err
	}
	defer procCloseServiceHandle.Call(svc)
	var st serviceStatus
	if r, _, err := procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st))); r == 0 {
		return 0, err
	}
	return st.CurrentState, nil
}

func serviceStateText() string {
	st, err := queryServiceState()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	switch st {
	case 0:
		return "not installed"
	case svcStopped:
		return "stopped"
	case svcStartPending:
		return "starting"
	case svcStopPending:
		return "stopping"
	case svcRunning:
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
		h, _, _ := procRegisterEventSourceW.Call(0, uintptr(unsafe.Pointer(u16(progName))))
		if h == 0 {
			return
		}
		eventLog.h = h
	}
	if len(text) > 30000 {
		text = text[:30000]
	}
	msg := u16(text)
	strs := []*uint16{msg}
	procReportEventW.Call(eventLog.h, uintptr(kind), 0, uintptr(id), 0, 1, 0, uintptr(unsafe.Pointer(&strs[0])), 0)
}

func logError(text string) { writeEvent(evError, 3, text) }
func logInfo(text string)  { writeEvent(evInfo, 1, text) }
func logWarn(text string)  { writeEvent(evWarning, 2, text) }

// logSignIn writes a web page sign-in to the Application log, with its own
// event ID (10 signed in, 11 failed, 12 locked out) for a SIEM to pick out.
func logSignIn(kind int, text string) {
	if kind == signInOK {
		writeEvent(evInfo, uint32(kind), text)
		return
	}
	writeEvent(evWarning, uint32(kind), text)
}

// wiredOrWifi is left to the adapter watcher on Windows (see connectionKind).
func wiredOrWifi(string) string { return "" }

// clockAdvice is what the "clock not synchronised" event says.
func clockAdvice(why string) string {
	return "Windows Time reports: " + why + ". Turn on time sync (Settings > Time & language, or w32tm /resync), so the timestamps can be trusted."
}
