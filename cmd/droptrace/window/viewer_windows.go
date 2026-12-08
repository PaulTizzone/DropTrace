package window

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

var (
	procGetOpenFileNameW = platform.ModComdlg32.NewProc("GetOpenFileNameW")
	procSetWindowTextW   = platform.ModUser32.NewProc("SetWindowTextW")
)

// ViewerInWindow is set while the Viewer's window is open.
var ViewerInWindow bool

func ViewerCanPick() bool { return true }

// PickViewerFile shows the standard Open box.
func PickViewerFile() (string, bool) {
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
		if ViewerInWindow {
			owner = dash.hwnd
		}
		ofn := openFileName{Owner: owner, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)),
			InitialDir: platform.U16(dir), Title: platform.U16("Open DropTrace logs"),
			Flags: 0x1000 | 0x800 | 0x8 | 0x80000} // FILEMUSTEXIST | PATHMUSTEXIST | NOCHANGEDIR | EXPLORER
		ofn.StructSize = uint32(unsafe.Sizeof(ofn))
		if r, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn))); r != 0 {
			file, ok = syscall.UTF16ToString(buf), true
		}
	}
	if ViewerInWindow {
		onUI(pick)
	} else {
		pick()
	}
	return file, ok
}

func ViewerMessage(msg string) {
	messageBox(0, msg, mbIconError)
}

func OpenURL(u string) error {
	shellOpen(u)
	return nil
}

// ViewerWindow shows the dashboard in its own window until it's closed. It
// returns false when there's no WebView2, so the browser is used instead.
func ViewerWindow(a *web.App, src *analyser.ViewerSource) bool {
	if webview2Version() == "" {
		return false
	}
	runtime.LockOSThread()
	platform.ProcCoInitializeEx.Call(0, 0x2) // apartment-threaded, as WebView2 needs
	if platform.ProcSetProcessDpiAwarenessContext.Find() == nil {
		platform.ProcSetProcessDpiAwarenessContext.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	} else {
		platform.ProcSetProcessDPIAware.Call()
	}
	tray.app = a
	tray.instance, _, _ = platform.ProcGetModuleHandleW.Call(0)
	cursor, _, _ := platform.ProcLoadCursorW.Call(0, 32512) // IDC_ARROW
	tray.bigIcon = MakeIcon(IconApp, 48)
	small := MakeIcon(IconApp, 16)
	for _, c := range []string{trayClass, dashClass} {
		wc := wndClassEx{WndProc: wndProcCallback, Instance: tray.instance, Cursor: cursor, ClassName: platform.U16(c), Icon: tray.bigIcon, IconSm: small,
			Background: 6} // COLOR_WINDOW + 1
		wc.Size = uint32(unsafe.Sizeof(wc))
		platform.ProcRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	}
	// A hidden window for the message loop (no tray icon).
	tray.hwnd, _, _ = platform.ProcCreateWindowExW.Call(0, uintptr(unsafe.Pointer(platform.U16(trayClass))), uintptr(unsafe.Pointer(platform.U16("DropTrace Viewer"))),
		0, 0, 0, 0, 0, 0, 0, tray.instance, 0)
	if tray.hwnd == 0 {
		return false
	}
	ViewerInWindow = true
	webviewDataOverride = filepath.Join(src.Dir, "webview") // deleted with the rest when the Viewer closes
	openDashboard("")
	if dash.hwnd == 0 {
		ViewerInWindow = false
		return false
	}
	procSetWindowTextW.Call(dash.hwnd, uintptr(unsafe.Pointer(platform.U16("DropTrace Viewer · "+src.Info.File))))
	var m winMsg
	for {
		r, _, _ := platform.ProcGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			break
		}
		platform.ProcTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		platform.ProcDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return true
}
