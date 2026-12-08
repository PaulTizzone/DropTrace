package main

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

	mbOK          = 0x0
	mbYesNo       = 0x4
	mbIconError   = 0x10
	mbIconWarning = 0x30
	mbIconInfo    = 0x40
	mbTopMost     = 0x40000
	idYes         = 6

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
	app        *app
	cfgPath    string
	hwnd       uintptr
	instance   uintptr
	icons      map[iconState]uintptr
	bigIcon    uintptr
	state      iconState
	tip        string
	taskbarMsg uint32
	watch      trayWatch
	update     *releaseInfo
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
	procPostMessageW.Call(tray.hwnd, wmAppCall, 0, 0)
}

// onUI runs f on the window thread and waits for it.
func onUI(f func()) {
	done := make(chan struct{})
	runOnUI(func() { f(); close(done) })
	<-done
}

func cmdTray(cfgPath string, opts []string) int {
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
	_, _, e := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16(`Local\droptrace-gui`))))
	if errors.Is(e, syscall.ERROR_ALREADY_EXISTS) {
		if h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(u16(trayClass))), 0); h != 0 && !background {
			w := uintptr(0)
			if tab == "settings" {
				w = 1
			}
			procPostMessageW.Call(h, wmAppShow, w, 0)
		}
		return 0
	}
	procCoInitializeEx.Call(0, 0x2) // apartment-threaded, as WebView2 needs
	if procSetProcessDpiAwarenessContext.Find() == nil {
		procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	} else {
		procSetProcessDPIAware.Call()
	}
	tray.cfgPath = cfgPath
	tray.app = newApp(cfgPath)
	tray.app.fixed = profileOf(cfgPath) == "" // --config: no profiles; otherwise the window follows them
	tray.app.native = nativeHandler()
	tray.instance, _, _ = procGetModuleHandleW.Call(0)
	tray.icons = map[iconState]uintptr{}
	tray.state = -1
	tray.taskbarMsg = registerMessage("TaskbarCreated")

	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	tray.bigIcon = makeIcon(iconApp, 48)
	small := makeIcon(iconApp, 16)
	for _, c := range []string{trayClass, dashClass} {
		wc := wndClassEx{WndProc: wndProcCallback, Instance: tray.instance, Cursor: cursor, ClassName: u16(c), Icon: tray.bigIcon, IconSm: small,
			Background: 6} // COLOR_WINDOW + 1
		wc.Size = uint32(unsafe.Sizeof(wc))
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	}
	tray.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(trayClass))), uintptr(unsafe.Pointer(u16("DropTrace"))),
		0, 0, 0, 0, 0, 0, 0, tray.instance, 0)
	if tray.hwnd == 0 {
		return 1
	}
	refreshTray()
	addTrayIcon()
	procSetTimer := modUser32.NewProc("SetTimer")
	procSetTimer.Call(tray.hwnd, 1, 3000, 0)         // status every 3 seconds
	procSetTimer.Call(tray.hwnd, 2, 6*60*60*1000, 0) // update check every 6 hours (if turned on)
	go func() { time.Sleep(20 * time.Second); checkForUpdate(false) }()
	if !background {
		openDashboard(tab)
	}

	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	removeTrayIcon()
	return 0
}

func registerMessage(name string) uint32 {
	r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(u16(name))))
	return uint32(r)
}

func makeIcon(s iconState, size int) uintptr {
	b := iconPNG(s, size)
	h, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 1, 0x00030000, uintptr(size), uintptr(size), 0)
	return h
}

func trayIconSize() int {
	r, _, _ := procGetSystemMetrics.Call(49) // SM_CXSMICON, already DPI-scaled
	if r < 16 {
		return 16
	}
	return int(r)
}

func trayIcon(s iconState) uintptr {
	if h := tray.icons[s]; h != 0 {
		return h
	}
	h := makeIcon(s, trayIconSize())
	tray.icons[s] = h
	return h
}

func setTip(nid *notifyIconData, s string) {
	u := utf16z(s)
	if len(u) > len(nid.Tip) {
		u = append(u[:len(nid.Tip)-1], 0)
	}
	copy(nid.Tip[:], u)
}

func addTrayIcon() {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1, Flags: nifMessage | nifIcon | nifTip | nifShowTip, CallbackMessage: wmTrayCallback, Icon: trayIcon(tray.state)}
	nid.Size = uint32(unsafe.Sizeof(nid))
	setTip(&nid, tray.tip)
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	nid.Version = 4 // NOTIFYICON_VERSION_4
	procShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&nid)))
}

func updateTrayIcon() {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1, Flags: nifIcon | nifTip | nifShowTip, Icon: trayIcon(tray.state)}
	nid.Size = uint32(unsafe.Sizeof(nid))
	setTip(&nid, tray.tip)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func removeTrayIcon() {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1}
	nid.Size = uint32(unsafe.Sizeof(nid))
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

// notify shows a Windows notification from the tray icon.
func notify(title, text string) {
	nid := notifyIconData{Wnd: tray.hwnd, ID: 1, Flags: nifInfo, InfoFlags: 0x1 | 0x20} // NIIF_INFO | NIIF_LARGE_ICON
	nid.Size = uint32(unsafe.Sizeof(nid))
	copy(nid.InfoTitle[:len(nid.InfoTitle)-1], utf16z(truncate(title, 60)))
	copy(nid.Info[:len(nid.Info)-1], utf16z(truncate(text, 250)))
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// refreshTray reads the service's status and sets the icon and tooltip.
func refreshTray() {
	s, cfg := tray.app.trayStatus()
	state, tip := trayView(s, serviceStateText())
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
	m, _, _ := procCreatePopupMenu.Call()
	add := func(flags uint32, id int, text string) {
		procAppendMenuW.Call(m, uintptr(flags), uintptr(id), uintptr(unsafe.Pointer(u16(text))))
	}
	const sep, disabled, popup = 0x800, 0x2, 0x10
	add(0, cmdOpen, "Open dashboard")
	add(0, cmdSettings, "Settings")
	add(sep, 0, "")
	sub, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(sub, 0, cmdExportPDF, uintptr(unsafe.Pointer(u16("PDF report, last 24 hours..."))))
	procAppendMenuW.Call(sub, 0, cmdExportZIP, uintptr(unsafe.Pointer(u16("Evidence ZIP, last 7 days..."))))
	procAppendMenuW.Call(m, popup, sub, uintptr(unsafe.Pointer(u16("Quick export"))))
	add(0, cmdOpenLogs, "Open logs folder")
	tray.profiles = nil
	if names, active := trayProfiles(tray.app); len(names) > 0 {
		const checked, radio = 0x8, 0x200 // MF_CHECKED, MFT_RADIOCHECK
		ps, _, _ := procCreatePopupMenu.Call()
		for i, p := range names {
			flags := uint32(radio)
			if p == active {
				flags |= checked
			}
			procAppendMenuW.Call(ps, uintptr(flags), uintptr(cmdProfileBase+i), uintptr(unsafe.Pointer(u16(p))))
		}
		procAppendMenuW.Call(m, popup, ps, uintptr(unsafe.Pointer(u16("Profiles"))))
		tray.profiles = names
	}
	add(sep, 0, "")
	svc := serviceStateText()
	add(disabled, 0, "Service: "+svc)
	if svc == "running" {
		add(0, cmdServiceRestart, "Restart service (admin)")
		add(0, cmdServiceStop, "Stop service (admin)")
	} else if svc != "not installed" {
		add(0, cmdServiceStart, "Start service (admin)")
	}
	add(sep, 0, "")
	if tray.update != nil {
		add(0, cmdUpdate, "Install update "+tray.update.Version+" (admin)")
	} else {
		add(0, cmdCheckUpdate, "Check for updates now")
	}
	add(0, cmdAbout, "About DropTrace")
	add(0, cmdExit, "Exit (the service keeps running)")

	var pt struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(tray.hwnd)
	// TPM_RIGHTBUTTON | TPM_RIGHTALIGN | TPM_BOTTOMALIGN: open up and to the left
	// of the pointer, the usual place for a tray menu.
	procTrackPopupMenu.Call(m, 0x0002|0x0008|0x0020, uintptr(pt.X), uintptr(pt.Y), 0, tray.hwnd, 0)
	procPostMessageW.Call(tray.hwnd, 0, 0, 0)
	procDestroyMenu.Call(m)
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
		cfg, _ := tray.app.config()
		shellOpen(cfg.LogDir)
	case cmdServiceStart, cmdServiceStop, cmdServiceRestart:
		action := map[int]string{cmdServiceStart: "start", cmdServiceStop: "stop", cmdServiceRestart: "restart"}[id]
		go func() {
			code, err := runElevated(trayExePath(), []string{"service-control", action}, true)
			if err == errCancelled {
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
		msg := fmt.Sprintf("DropTrace %s\n\nLogs internet dropouts as evidence for your ISP.\n\nService: %s\nConfig: %s\n\nhttps://github.com/PaulTizzone/droptrace\n\nCopyright (c) 2026 Paul Tizzone. MIT License. No warranty.",
			version, serviceStateText(), tray.app.path())
		messageBox(0, msg, mbIconInfo)
	case cmdExit:
		if dash.hwnd != 0 {
			procDestroyWindow.Call(dash.hwnd)
		}
		procDestroyWindow.Call(tray.hwnd)
	default:
		if i := id - cmdProfileBase; i >= 0 && i < len(tray.profiles) {
			name := tray.profiles[i]
			go func() {
				if name == activeProfile() {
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
		if r, _, _ := procIsIconic.Call(dash.hwnd); r != 0 {
			procShowWindow.Call(dash.hwnd, 9) // SW_RESTORE
		}
		procSetForegroundWindow.Call(dash.hwnd)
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
	procSystemParametersInfoW.Call(0x0030, 0, uintptr(unsafe.Pointer(&work)), 0) // SPI_GETWORKAREA
	dpi := 96
	if procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(tray.hwnd); d > 0 {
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
	dash.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(dashClass))), uintptr(unsafe.Pointer(u16("DropTrace"))),
		wsOverlappedWindow, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, tray.instance, 0)
	if dash.hwnd == 0 {
		return
	}
	procSendMessageW.Call(dash.hwnd, wmSetIcon, 1, tray.bigIcon)
	procShowWindow.Call(dash.hwnd, 5) // SW_SHOW
	procUpdateWindow.Call(dash.hwnd)
	if err := createEnvironment(webviewDataFolder()); err != nil {
		messageBox(dash.hwnd, "The dashboard can't open: "+err.Error(), mbIconError)
		procDestroyWindow.Call(dash.hwnd)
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
		if err := downloadFile("https://go.microsoft.com/fwlink/p/?LinkId=2124703", path, 20<<20); err != nil {
			runOnUI(func() { messageBox(0, "The download didn't work ("+err.Error()+")."+yourself, mbIconWarning) })
			return
		}
		if err := verifySignedBy(path, "Microsoft Corporation"); err != nil {
			runOnUI(func() { messageBox(0, "The downloaded installer wasn't run: "+err.Error()+"."+yourself, mbIconWarning) })
			return
		}
		cmd := exec.Command(path)
		if err := cmd.Run(); err != nil {
			runOnUI(func() { messageBox(0, "The WebView2 installer didn't finish: "+err.Error(), mbIconWarning) })
			return
		}
		runOnUI(func() { openDashboard("") })
	}()
}

func messageBox(owner uintptr, text string, flags uint32) int {
	r, _, _ := procMessageBoxW.Call(owner, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16("DropTrace"))), uintptr(flags))
	return int(r)
}

// ---- window messages ----

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch {
	case hwnd == tray.hwnd:
		switch uint32(msg) {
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
			procPostQuitMessage.Call(0)
			return 0
		}
		if tray.taskbarMsg != 0 && uint32(msg) == tray.taskbarMsg {
			addTrayIcon() // Explorer restarted: put the icon back
			return 0
		}
	case hwnd == dash.hwnd && hwnd != 0:
		switch uint32(msg) {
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
			mmi := (*[10]int32)(winPtr(lparam))
			mmi[6], mmi[7] = 720, 480
			return 0
		case wmDestroy:
			closeWebView()
			dash.hwnd = 0
			if viewerInWindow {
				procPostQuitMessage.Call(0) // the Viewer is just this window
			}
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func trayExePath() string {
	self, _ := os.Executable()
	if strings.EqualFold(filepath.Base(self), trayExeName) {
		return self
	}
	return filepath.Join(filepath.Dir(self), trayExeName)
}
