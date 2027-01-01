// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The tray app: an icon by the clock that shows how the connection is doing,
// a menu, and the dashboard window. It runs as the signed-in person, never
// as administrator, and only reads: anything that changes the system goes
// through a UAC prompt to a separate, short-lived elevated helper.

const (
	wmDestroy       = 0x0002
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmActivate      = 0x0006
	wmClose         = 0x0010
	wmGetMinMaxInfo = 0x0024
	wmSetIcon       = 0x0080
	wmContextMenu   = 0x007B
	wmCommand       = 0x0111
	wmTimer         = 0x0113
	wmLButtonUp     = 0x0202
	wmLButtonDbl    = 0x0203
	wmRButtonUp     = 0x0205
	wmUser          = 0x0400
	wmApp           = 0x8000
	wmTrayCallback  = wmApp + 1
	wmAppCall       = wmApp + 2
	wmAppShow       = wmApp + 3
	ninSelect       = wmUser + 0
	ninKeySelect    = wmUser + 1
	ninBalloonClick = wmUser + 5

	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
	nifMessage    = 0x1
	nifIcon       = 0x2
	nifTip        = 0x4
	nifInfo       = 0x10
	nifShowTip    = 0x80

	mbOK            = 0x0
	mbYesNo         = 0x4
	mbIconError     = 0x10
	mbIconWarning   = 0x30
	mbIconInfo      = 0x40
	mbSetForeground = 0x10000
	mbTopMost       = 0x40000
	idYes           = 6

	trayClass = "DropTraceTray"
	dashClass = "DropTraceDashboard"
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
	Private uint32
}

type notifyIconData struct {
	Size            uint32
	Wnd             uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUIDItem        [16]byte
	BalloonIcon     uintptr
}

var tray struct {
	app        *web.App
	cfgPath    string
	hwnd       uintptr
	instance   uintptr
	icons      map[IconState]uintptr
	bigIcon    uintptr
	state      IconState
	tip        string
	taskbarMsg uint32
	watch      trayWatch
	update     *update.ReleaseInfo
	updateSeen string
	profiles   []string // the Profiles submenu as last shown (window thread)
}

var (
	wndProcCallback = syscall.NewCallback(wndProc)
	uiQueue         = make(chan func(), 512)
)

// runOnUI runs f on the window thread, where Windows and WebView2 calls belong.
func runOnUI(f func()) {
	uiQueue <- f
	platform.ProcPostMessageW.Call(tray.hwnd, wmAppCall, 0, 0)
}

// onUI runs f on the window thread and waits for it.
func onUI(f func()) {
	done := make(chan struct{})
	runOnUI(func() { f(); close(done) })
	<-done
}

func CmdTray(cfgPath string, opts []string) int {
	background := false
	tab := ""
	for _, o := range opts {
		switch o {
		case "--background":
			background = true
		case "--settings":
			tab = "settings"
		case "--open": // the default; the installer passes it after installing
		}
	}
	runtime.LockOSThread()
	// One tray app per person: a second start just opens the dashboard.
	// The handle is never closed, so the mutex lasts as long as this app. The
	// error comes from Call itself, which reads it straight after the call.
	_, _, e := platform.ProcCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(platform.U16(`Local\droptrace-gui`))))
	if errors.Is(e, syscall.ERROR_ALREADY_EXISTS) {
		if h, _, _ := platform.ProcFindWindowW.Call(uintptr(unsafe.Pointer(platform.U16(trayClass))), 0); h != 0 && !background {
			w := uintptr(0)
			if tab == "settings" {
				w = 1
			}
			platform.ProcPostMessageW.Call(h, wmAppShow, w, 0)
		}
		return 0
	}
	platform.ProcCoInitializeEx.Call(0, 0x2) // apartment-threaded, as WebView2 needs
	if platform.ProcSetProcessDpiAwarenessContext.Find() == nil {
		platform.ProcSetProcessDpiAwarenessContext.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	} else {
		platform.ProcSetProcessDPIAware.Call()
	}
	tray.cfgPath = cfgPath
	tray.app = web.NewApp(cfgPath)
	update.Reporter = tray.app.NoteUpdateCheck
	update.StepReporter = tray.app.NoteUpdateStep
	tray.app.Fixed = config.ProfileOf(cfgPath) == "" // --config: no profiles; otherwise the window follows them
	tray.app.Native = nativeHandler()
	tray.app.UpdateReady = func() (ready bool) {
		onUI(func() { ready = tray.update != nil })
		return ready
	}
	tray.instance, _, _ = platform.ProcGetModuleHandleW.Call(0)
	tray.icons = map[IconState]uintptr{}
	tray.state = -1
	tray.taskbarMsg = registerMessage("TaskbarCreated")

	cursor, _, _ := platform.ProcLoadCursorW.Call(0, 32512) // IDC_ARROW
	tray.bigIcon = MakeIcon(IconApp, 48)
	small := MakeIcon(IconApp, 16)
	for _, c := range []string{trayClass, dashClass} {
		wc := wndClassEx{WndProc: wndProcCallback, Instance: tray.instance, Cursor: cursor, ClassName: platform.U16(c), Icon: tray.bigIcon, IconSm: small,
			Background: 6} // COLOR_WINDOW + 1
		wc.Size = uint32(unsafe.Sizeof(wc))
		platform.ProcRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	}
	tray.hwnd, _, _ = platform.ProcCreateWindowExW.Call(0, uintptr(unsafe.Pointer(platform.U16(trayClass))), uintptr(unsafe.Pointer(platform.U16("DropTrace"))),
		0, 0, 0, 0, 0, 0, 0, tray.instance, 0)
	if tray.hwnd == 0 {
		return 1
	}
	refreshTray()
	addTrayIcon()
	procSetTimer := platform.ModUser32.NewProc("SetTimer")
	procSetTimer.Call(tray.hwnd, 1, 3000, 0)         // status every 3 seconds
	procSetTimer.Call(tray.hwnd, 2, 6*60*60*1000, 0) // update check every 6 hours (if turned on)
	go func() { time.Sleep(20 * time.Second); checkForUpdate(false) }()
	if !background {
		openDashboard(tab)
	}

	var m winMsg
	for {
		r, _, _ := platform.ProcGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || int32(r) == -1 { // #nosec G115 -- a Win32 handle checked against -1 (INVALID_HANDLE_VALUE)
			break
		}
		platform.ProcTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		platform.ProcDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	removeTrayIcon()
	return 0
}

func registerMessage(name string) uint32 {
	r, _, _ := platform.ProcRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(platform.U16(name))))
	return uint32(r) // #nosec G115 -- a Win32 return value, 32 bits by the API
}

func MakeIcon(s IconState, size int) uintptr {
	b := IconPNG(s, size)
	h, _, _ := platform.ProcCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 1, 0x00030000, uintptr(size), uintptr(size), 0)
	return h
}

func trayIconSize() int {
	r, _, _ := platform.ProcGetSystemMetrics.Call(49) // SM_CXSMICON, already DPI-scaled
	if r < 16 {
		return 16
	}
	return int(r)
}

func trayIcon(s IconState) uintptr {
	if h := tray.icons[s]; h != 0 {
		return h
	}
	h := MakeIcon(s, trayIconSize())
	tray.icons[s] = h
	return h
}

func setTip(nid *notifyIconData, s string) {
	u := platform.Utf16z(s)
	if len(u) > len(nid.Tip) {
		u = append(u[:len(nid.Tip)-1], 0)
	}
	copy(nid.Tip[:], u)
}

func addTrayIcon() {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1, Flags: nifMessage | nifIcon | nifTip | nifShowTip, CallbackMessage: wmTrayCallback, Icon: trayIcon(tray.state)}
	nid.Size = uint32(unsafe.Sizeof(nid))
	setTip(&nid, tray.tip)
	platform.ProcShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	nid.Version = 4 // NOTIFYICON_VERSION_4
	platform.ProcShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&nid)))
}

func updateTrayIcon() {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1, Flags: nifIcon | nifTip | nifShowTip, Icon: trayIcon(tray.state)}
	nid.Size = uint32(unsafe.Sizeof(nid))
	setTip(&nid, tray.tip)
	platform.ProcShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func removeTrayIcon() {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1}
	nid.Size = uint32(unsafe.Sizeof(nid))
	platform.ProcShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

// notify shows a Windows notification from the tray icon.
func notify(title, text string) {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1, Flags: nifInfo, InfoFlags: 0x1 | 0x20} // NIIF_INFO | NIIF_LARGE_ICON
	nid.Size = uint32(unsafe.Sizeof(nid))
	copy(nid.InfoTitle[:len(nid.InfoTitle)-1], platform.Utf16z(human.Truncate(title, 60)))
	copy(nid.Info[:len(nid.Info)-1], platform.Utf16z(human.Truncate(text, 250)))
	platform.ProcShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// refreshTray reads the service's status and sets the icon and tooltip.
func refreshTray() {
	s, cfg := tray.app.TrayStatus()
	state, tip := trayView(s, platform.ServiceStateText())
	if cfg != nil {
		if title, body, ok := tray.watch.toNotify(s, cfg.NotifySeverity); ok {
			notify(title, body)
		}
	}
	changed := state != tray.state || tip != tray.tip
	tray.state, tray.tip = state, tip
	if changed && tray.hwnd != 0 {
		updateTrayIcon()
	}
}

// ---- the menu ----

const (
	cmdOpen = 100 + iota
	cmdSettings
	cmdExportPDF
	cmdExportZIP
	cmdOpenLogs
	cmdServiceStart
	cmdServiceStop
	cmdServiceRestart
	cmdUpdate
	cmdCheckUpdate
	cmdAbout
	cmdExit
	cmdProfileBase = 300 // + the profile's place in tray.profiles
)

func showMenu() {
	m, _, _ := platform.ProcCreatePopupMenu.Call()
	add := func(flags uint32, id int, text string) {
		platform.ProcAppendMenuW.Call(m, uintptr(flags), uintptr(id), uintptr(unsafe.Pointer(platform.U16(text))))
	}
	const sep, disabled, popup = 0x800, 0x2, 0x10
	add(0, cmdOpen, "Open dashboard")
	add(0, cmdSettings, "Settings")
	add(sep, 0, "")
	sub, _, _ := platform.ProcCreatePopupMenu.Call()
	platform.ProcAppendMenuW.Call(sub, 0, cmdExportPDF, uintptr(unsafe.Pointer(platform.U16("PDF report, last 24 hours..."))))
	platform.ProcAppendMenuW.Call(sub, 0, cmdExportZIP, uintptr(unsafe.Pointer(platform.U16("Evidence ZIP, last 7 days..."))))
	platform.ProcAppendMenuW.Call(m, popup, sub, uintptr(unsafe.Pointer(platform.U16("Quick export"))))
	add(0, cmdOpenLogs, "Open logs folder")
	tray.profiles = nil
	if names, active := trayProfiles(tray.app); len(names) > 0 {
		const checked, radio = 0x8, 0x200 // MF_CHECKED, MFT_RADIOCHECK
		ps, _, _ := platform.ProcCreatePopupMenu.Call()
		for i, p := range names {
			flags := uint32(radio)
			if p == active {
				flags |= checked
			}
			platform.ProcAppendMenuW.Call(ps, uintptr(flags), uintptr(cmdProfileBase+i), uintptr(unsafe.Pointer(platform.U16(p))))
		}
		platform.ProcAppendMenuW.Call(m, popup, ps, uintptr(unsafe.Pointer(platform.U16("Profiles"))))
		tray.profiles = names
	}
	add(sep, 0, "")
	svc := platform.ServiceStateText()
	add(disabled, 0, "Service: "+svc)
	if svc == "running" {
		add(0, cmdServiceRestart, "Restart service (admin)")
		add(0, cmdServiceStop, "Stop service (admin)")
	} else if svc != "not installed" {
		add(0, cmdServiceStart, "Start service (admin)")
	}
	add(sep, 0, "")
	if tray.update != nil {
		what := "Install update "
		if len(tray.update.Fixes) > 0 {
			what = "Install security update "
		}
		add(0, cmdUpdate, what+tray.update.Version+" (admin)")
	} else {
		add(0, cmdCheckUpdate, "Check for updates now")
	}
	add(0, cmdAbout, "About DropTrace")
	add(0, cmdExit, "Exit (the service keeps running)")

	var pt struct{ X, Y int32 }
	platform.ProcGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	platform.ProcSetForegroundWindow.Call(tray.hwnd)
	// TPM_RIGHTBUTTON | TPM_RIGHTALIGN | TPM_BOTTOMALIGN: open up and to the left
	// of the pointer, the usual place for a tray menu.
	platform.ProcTrackPopupMenu.Call(m, 0x0002|0x0008|0x0020, uintptr(pt.X), uintptr(pt.Y), 0, tray.hwnd, 0) // #nosec G115 -- screen coordinates, passed through as the API expects
	platform.ProcPostMessageW.Call(tray.hwnd, 0, 0, 0)
	platform.ProcDestroyMenu.Call(m)
}

func onMenu(id int) {
	switch id {
	case cmdOpen:
		openDashboard("")
	case cmdSettings:
		openDashboard("settings")
	case cmdExportPDF:
		go quickExport("/export/report.pdf?range=24h")
	case cmdExportZIP:
		go quickExport("/export/logs.zip?range=7d")
	case cmdOpenLogs:
		cfg, _ := tray.app.Config()
		shellOpen(cfg.LogDir)
	case cmdServiceStart, cmdServiceStop, cmdServiceRestart:
		action := map[int]string{cmdServiceStart: "start", cmdServiceStop: "stop", cmdServiceRestart: "restart"}[id]
		go func() {
			code, err := runElevated(trayExePath(), []string{"service-control", action}, true)
			if err == web.ErrCancelled {
				return
			}
			if err != nil || code != 0 {
				runOnUI(func() {
					messageBox(0, "The service didn't "+action+". The Application event log (source droptrace) has the details.", mbIconWarning)
				})
			}
			runOnUI(refreshTray)
		}()
	case cmdUpdate:
		go installUpdate()
	case cmdCheckUpdate:
		go checkUpdateMenu()
	case cmdAbout:
		msg := fmt.Sprintf("DropTrace %s\n\nLogs internet dropouts as evidence for your ISP.\n\nService: %s\nConfig: %s\n\nhttps://github.com/PaulTizzone/droptrace\n\nCopyright (c) 2026 Paul Tizzone. GNU GPL v3 or later. No warranty.",
			about.Version, platform.ServiceStateText(), tray.app.Path())
		messageBox(0, msg, mbIconInfo)
	case cmdExit:
		if dash.hwnd != 0 {
			platform.ProcDestroyWindow.Call(dash.hwnd)
		}
		platform.ProcDestroyWindow.Call(tray.hwnd)
	default:
		if i := id - cmdProfileBase; i >= 0 && i < len(tray.profiles) {
			name := tray.profiles[i]
			go func() {
				if name == config.ActiveProfile() {
					return
				}
				p := trayUseProfile(tray.app, name, false, func(args ...string) (int, error) {
					return runElevated(trayExePath(), args, false)
				}, nil)
				if p != "" {
					runOnUI(func() { messageBox(0, p, mbIconWarning) })
				}
				runOnUI(refreshTray)
			}()
		}
	}
}

func quickExport(path string) {
	if _, err := saveExport(path, 0); err != nil {
		runOnUI(func() { messageBox(0, "Saving the export failed: "+err.Error(), mbIconWarning) })
	}
}

// ---- the dashboard window ----

func openDashboard(tab string) {
	if dash.hwnd != 0 {
		if r, _, _ := platform.ProcIsIconic.Call(dash.hwnd); r != 0 {
			platform.ProcShowWindow.Call(dash.hwnd, 9) // SW_RESTORE
		}
		platform.ProcSetForegroundWindow.Call(dash.hwnd)
		if tab != "" && dash.ready {
			postToPage(`{"event":"tab","data":"` + tab + `"}`)
		}
		return
	}
	if webview2Version() == "" {
		offerWebView2Install()
		return
	}
	// A comfortable size: 1280 x 860 at 100%, scaled for the screen, and never
	// bigger than the work area.
	var work rect
	platform.ProcSystemParametersInfoW.Call(0x0030, 0, uintptr(unsafe.Pointer(&work)), 0) // SPI_GETWORKAREA
	dpi := 96
	if platform.ProcGetDpiForWindow.Find() == nil {
		if d, _, _ := platform.ProcGetDpiForWindow.Call(tray.hwnd); d > 0 {
			dpi = int(d)
		}
	}
	w, h := 1280*dpi/96, 860*dpi/96
	ww, wh := int(work.Right-work.Left), int(work.Bottom-work.Top)
	if w > ww-40 {
		w = ww - 40
	}
	if h > wh-40 {
		h = wh - 40
	}
	x, y := int(work.Left)+(ww-w)/2, int(work.Top)+(wh-h)/2
	const wsOverlappedWindow = 0x00CF0000
	dash.hash = tab
	dash.hwnd, _, _ = platform.ProcCreateWindowExW.Call(0, uintptr(unsafe.Pointer(platform.U16(dashClass))), uintptr(unsafe.Pointer(platform.U16("DropTrace"))),
		wsOverlappedWindow, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, tray.instance, 0)
	if dash.hwnd == 0 {
		return
	}
	platform.ProcSendMessageW.Call(dash.hwnd, wmSetIcon, 1, tray.bigIcon)
	platform.ProcShowWindow.Call(dash.hwnd, 5) // SW_SHOW
	platform.ProcUpdateWindow.Call(dash.hwnd)
	if err := createEnvironment(webviewDataFolder()); err != nil {
		messageBox(dash.hwnd, "The dashboard can't open: "+err.Error(), mbIconError)
		platform.ProcDestroyWindow.Call(dash.hwnd)
	}
}

func offerWebView2Install() {
	if messageBox(0, "The dashboard needs the Microsoft Edge WebView2 Runtime, which isn't on this computer. It comes with Windows 11 and up-to-date Windows 10, but not with Windows Server 2016 or 2019.\n\nDownload and install it from Microsoft now?", mbYesNo|mbIconInfo) != idYes {
		return
	}
	go func() {
		const yourself = " You can get the \"Evergreen Bootstrapper\" from https://developer.microsoft.com/microsoft-edge/webview2/"
		// A fresh folder of its own, and Microsoft's signature checked
		// before the installer runs.
		dir, err := os.MkdirTemp("", "droptrace-webview2-")
		if err != nil {
			runOnUI(func() { messageBox(0, "The download didn't work ("+err.Error()+")."+yourself, mbIconWarning) })
			return
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "MicrosoftEdgeWebview2Setup.exe")
		if err := update.DownloadFile("https://go.microsoft.com/fwlink/p/?LinkId=2124703", path, 20<<20); err != nil {
			runOnUI(func() { messageBox(0, "The download didn't work ("+err.Error()+")."+yourself, mbIconWarning) })
			return
		}
		if err := update.VerifySignedBy(path, "Microsoft Corporation"); err != nil {
			runOnUI(func() { messageBox(0, "The downloaded installer wasn't run: "+err.Error()+"."+yourself, mbIconWarning) })
			return
		}
		cmd := exec.Command(path) // #nosec G204 -- the WebView2 installer, run only after checking it's signed by Microsoft
		if err := cmd.Run(); err != nil {
			runOnUI(func() { messageBox(0, "The WebView2 installer didn't finish: "+err.Error(), mbIconWarning) })
			return
		}
		runOnUI(func() { openDashboard("") })
	}()
}

// messageBox asks or tells something in a Windows message box. One with no
// owner window is opened on top: the page's buttons and the tray menu ask
// from another thread, and Windows would otherwise put the box behind the
// dashboard, where Install update looked as if it did nothing.
func messageBox(owner uintptr, text string, flags uint32) int {
	if owner == 0 {
		flags |= mbSetForeground | mbTopMost
	}
	r, _, _ := platform.ProcMessageBoxW.Call(owner, uintptr(unsafe.Pointer(platform.U16(text))), uintptr(unsafe.Pointer(platform.U16("DropTrace"))), uintptr(flags))
	return int(r)
}

// ---- window messages ----

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch {
	case hwnd == tray.hwnd:
		switch uint32(msg) { // #nosec G115 -- a Win32 return value, 32 bits by the API
		case wmTrayCallback:
			switch uint32(lparam & 0xffff) {
			case ninSelect, ninKeySelect, wmLButtonDbl:
				openDashboard("")
			case wmContextMenu, wmRButtonUp:
				showMenu()
			case ninBalloonClick:
				openDashboard("")
			}
			return 0
		case wmCommand:
			onMenu(int(wparam & 0xffff))
			return 0
		case wmTimer:
			if wparam == 1 {
				refreshTray()
			} else if wparam == 2 {
				go checkForUpdate(false)
			}
			return 0
		case wmAppCall:
			for {
				select {
				case f := <-uiQueue:
					f()
				default:
					return 0
				}
			}
		case wmAppShow:
			tab := ""
			if wparam == 1 {
				tab = "settings"
			}
			openDashboard(tab)
			return 0
		case wmDestroy:
			platform.ProcPostQuitMessage.Call(0)
			return 0
		}
		if tray.taskbarMsg != 0 && uint32(msg) == tray.taskbarMsg { // #nosec G115 -- a Win32 return value, 32 bits by the API
			addTrayIcon() // Explorer restarted: put the icon back
			return 0
		}
	case hwnd == dash.hwnd && hwnd != 0:
		switch uint32(msg) { // #nosec G115 -- a Win32 return value, 32 bits by the API
		case wmSize:
			resizeWebView()
			return 0
		case wmMove:
			if dash.controller != 0 {
				comCall(dash.controller, ctlNotifyMoved)
			}
		case wmActivate:
			if dash.controller != 0 && wparam&0xffff != 0 {
				comCall(dash.controller, ctlMoveFocus, 0)
			}
		case wmGetMinMaxInfo:
			// Smallest useful window: 720 x 480.
			mmi := (*[10]int32)(platform.WinPtr(lparam))
			mmi[6], mmi[7] = 720, 480
			return 0
		case wmDestroy:
			closeWebView()
			dash.hwnd = 0
			if ViewerInWindow {
				platform.ProcPostQuitMessage.Call(0) // the Viewer is just this window
			}
			return 0
		}
	}
	r, _, _ := platform.ProcDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func trayExePath() string {
	self, _ := os.Executable()
	if strings.EqualFold(filepath.Base(self), platform.TrayExeName) {
		return self
	}
	return filepath.Join(filepath.Dir(self), platform.TrayExeName)
}
