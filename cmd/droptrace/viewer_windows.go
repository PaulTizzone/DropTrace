package main

// The Viewer on Windows: the dashboard in its own window (WebView2), the same
// window as the desktop app's but with no tray icon and nothing else running.
// Without WebView2 (Windows Server out of the box) it uses the browser.

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	procGetOpenFileNameW = modComdlg32.NewProc("GetOpenFileNameW")
	procSetWindowTextW   = modUser32.NewProc("SetWindowTextW")
)

// viewerInWindow is set while the Viewer's window is open.
var viewerInWindow bool

func viewerCanPick() bool { return true }

// pickViewerFile shows the standard Open box.
func pickViewerFile() (string, bool) {
	var file string
	var ok bool
	pick := func() {
		filter := utf16.Encode([]rune("DropTrace exports (*.zip; *.tar.gz; *.tgz)\x00*.zip;*.tar.gz;*.tgz\x00All files (*.*)\x00*.*\x00\x00"))
		buf := make([]uint16, 1024)
		home, _ := os.UserHomeDir()
		dir := filepath.Join(home, "Downloads")
		if _, err := os.Stat(dir); err != nil {
			dir = home
		}
		owner := uintptr(0)
		if viewerInWindow {
			owner = dash.hwnd
		}
		ofn := openFileName{Owner: owner, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)),
			InitialDir: u16(dir), Title: u16("Open DropTrace logs"),
			Flags: 0x1000 | 0x800 | 0x8 | 0x80000} // FILEMUSTEXIST | PATHMUSTEXIST | NOCHANGEDIR | EXPLORER
		ofn.StructSize = uint32(unsafe.Sizeof(ofn))
		if r, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn))); r != 0 {
			file, ok = syscall.UTF16ToString(buf), true
		}
	}
	if viewerInWindow {
		onUI(pick)
	} else {
		pick()
	}
	return file, ok
}

func viewerMessage(msg string) {
	messageBox(0, msg, mbIconError)
}

func openURL(u string) error {
	shellOpen(u)
	return nil
}

// viewerWindow shows the dashboard in its own window until it's closed. It
// returns false when there's no WebView2, so the browser is used instead.
func viewerWindow(a *app, src *viewerSource) bool {
	if webview2Version() == "" {
		return false
	}
	runtime.LockOSThread()
	procCoInitializeEx.Call(0, 0x2) // apartment-threaded, as WebView2 needs
	if procSetProcessDpiAwarenessContext.Find() == nil {
		procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	} else {
		procSetProcessDPIAware.Call()
	}
	tray.app = a
	tray.instance, _, _ = procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	tray.bigIcon = makeIcon(iconApp, 48)
	small := makeIcon(iconApp, 16)
	for _, c := range []string{trayClass, dashClass} {
		wc := wndClassEx{WndProc: wndProcCallback, Instance: tray.instance, Cursor: cursor, ClassName: u16(c), Icon: tray.bigIcon, IconSm: small,
			Background: 6} // COLOR_WINDOW + 1
		wc.Size = uint32(unsafe.Sizeof(wc))
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	}
	// A hidden window for the message loop (no tray icon).
	tray.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(trayClass))), uintptr(unsafe.Pointer(u16("DropTrace Viewer"))),
		0, 0, 0, 0, 0, 0, 0, tray.instance, 0)
	if tray.hwnd == 0 {
		return false
	}
	viewerInWindow = true
	webviewDataOverride = filepath.Join(src.dir, "webview") // deleted with the rest when the Viewer closes
	openDashboard("")
	if dash.hwnd == 0 {
		viewerInWindow = false
		return false
	}
	procSetWindowTextW.Call(dash.hwnd, uintptr(unsafe.Pointer(u16("DropTrace Viewer · "+src.info.File))))
	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return true
}
