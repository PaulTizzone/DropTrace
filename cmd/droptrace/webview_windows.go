package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// WebView2 (the Edge engine Windows apps use for their windows), driven
// through its COM interfaces directly so nothing extra has to be compiled in.
// The page is handed over as a string and talks to the program through
// postMessage: no web server, no network, no files served.
//
// The vtable slots below are the method order in WebView2.idl. Only the
// methods used are named.

const (
	// ICoreWebView2Environment
	envCreateController = 3
	// ICoreWebView2Controller
	ctlPutIsVisible    = 4
	ctlPutBounds       = 6
	ctlMoveFocus       = 12
	ctlNotifyMoved     = 23
	ctlClose           = 24
	ctlGetCoreWebView2 = 25
	// ICoreWebView2
	wvGetSettings                = 3
	wvNavigateToString           = 6
	wvAddNavigationStarting      = 7
	wvAddFrameNavigationStarting = 17
	wvPostWebMessageAsString     = 33
	wvAddWebMessageReceived      = 34
	wvAddNewWindowRequested      = 44
	// ICoreWebView2Settings
	setPutDefaultScriptDialogs = 8
	setPutStatusBar            = 10
	setPutDevTools             = 12
	setPutHostObjects          = 16
	// ICoreWebView2WebMessageReceivedEventArgs
	argsGetSource    = 3
	argsTryGetString = 5
	// ICoreWebView2NavigationStartingEventArgs
	navGetURI    = 3
	navPutCancel = 8
	// ICoreWebView2NewWindowRequestedEventArgs
	newWinGetURI           = 3
	newWinPutHandled       = 6
	newWinGetUserInitiated = 8
)

// comCall calls method idx of a COM object.
func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func comAddRef(obj uintptr) {
	if obj != 0 {
		comCall(obj, 1)
	}
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

// comHandler is a COM object made in Go: a pointer to a vtable of
// QueryInterface, AddRef, Release and Invoke. The objects live in package
// variables for the life of the program, so they're never collected.
type comHandler struct {
	vtbl *[4]uintptr
}

var (
	cbQueryInterface = syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
		*(*uintptr)(unsafe.Pointer(ppv)) = this
		return 0
	})
	cbAddRef  = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
	cbRelease = syscall.NewCallback(func(this uintptr) uintptr { return 1 })

	envCompletedHandler = &comHandler{&[4]uintptr{cbQueryInterface, cbAddRef, cbRelease, syscall.NewCallback(onEnvironmentCreated)}}
	ctlCompletedHandler = &comHandler{&[4]uintptr{cbQueryInterface, cbAddRef, cbRelease, syscall.NewCallback(onControllerCreated)}}
	webMessageHandler   = &comHandler{&[4]uintptr{cbQueryInterface, cbAddRef, cbRelease, syscall.NewCallback(onWebMessage)}}
	navStartingHandler  = &comHandler{&[4]uintptr{cbQueryInterface, cbAddRef, cbRelease, syscall.NewCallback(onNavigationStarting)}}
	newWindowHandler    = &comHandler{&[4]uintptr{cbQueryInterface, cbAddRef, cbRelease, syscall.NewCallback(onNewWindowRequested)}}
)

func (h *comHandler) ptr() uintptr { return uintptr(unsafe.Pointer(h)) }

// The one dashboard window's WebView.
var dash struct {
	hwnd       uintptr
	env        uintptr
	controller uintptr
	view       uintptr
	ready      bool
	hash       string // the tab to open, e.g. "settings"
}

// ---- finding the WebView2 Runtime ----

const webview2ClientGUID = "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

// webview2Version returns the installed WebView2 Runtime's version, or "".
// This is Microsoft's documented way to check for it.
func webview2Version() string {
	for _, k := range []struct {
		root uintptr
		path string
	}{
		{hkeyLocalMachine, `SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + webview2ClientGUID},
		{hkeyLocalMachine, `SOFTWARE\Microsoft\EdgeUpdate\Clients\` + webview2ClientGUID},
		{0x80000001, `Software\Microsoft\EdgeUpdate\Clients\` + webview2ClientGUID}, // HKEY_CURRENT_USER
	} {
		if v := regRead(k.root, k.path, "pv"); v != "" && v != "0.0.0.0" {
			return v
		}
	}
	return ""
}

func regRead(root uintptr, path, name string) string {
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.Handle(root), u16(path), 0, syscall.KEY_READ, &key) != nil {
		return ""
	}
	defer syscall.RegCloseKey(key)
	var typ, n uint32
	if syscall.RegQueryValueEx(key, u16(name), nil, &typ, nil, &n) != nil || n == 0 {
		return ""
	}
	buf := make([]uint16, n/2+1)
	if syscall.RegQueryValueEx(key, u16(name), nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// createEnvironment starts WebView2. The usual way is WebView2Loader.dll,
// Microsoft's small loader that the installer puts next to the program. If
// it's missing (someone copied just the .exe), the runtime's own DLL is
// called directly, the way the loader itself does it.
func createEnvironment(userData string) error {
	self, _ := os.Executable()
	loader := filepath.Join(filepath.Dir(self), "WebView2Loader.dll")
	if _, err := os.Stat(loader); err == nil {
		dll, err := syscall.LoadDLL(loader)
		if err == nil {
			proc, err := dll.FindProc("CreateCoreWebView2EnvironmentWithOptions")
			if err == nil {
				hr, _, _ := proc.Call(0, uintptr(unsafe.Pointer(u16(userData))), 0, envCompletedHandler.ptr())
				if int32(hr) < 0 {
					return fmt.Errorf("WebView2 didn't start (error 0x%08X)", uint32(hr))
				}
				return nil
			}
		}
	}
	client, err := webview2ClientDLL()
	if err != nil {
		return err
	}
	dll, err := syscall.LoadDLL(client)
	if err != nil {
		return err
	}
	proc, err := dll.FindProc("CreateWebViewEnvironmentWithOptionsInternal")
	if err != nil {
		return err
	}
	hr, _, _ := proc.Call(1, 0, uintptr(unsafe.Pointer(u16(userData))), 0, envCompletedHandler.ptr())
	if int32(hr) < 0 {
		return fmt.Errorf("WebView2 didn't start (error 0x%08X)", uint32(hr))
	}
	return nil
}

func webview2ClientDLL() (string, error) {
	ver := webview2Version()
	if ver == "" {
		return "", errors.New("the WebView2 Runtime isn't installed")
	}
	arch := map[string]string{"amd64": "x64", "arm64": "arm64", "386": "x86"}[runtime.GOARCH]
	var roots []string
	for _, k := range []string{`SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + webview2ClientGUID, `SOFTWARE\Microsoft\EdgeUpdate\Clients\` + webview2ClientGUID} {
		if loc := regRead(hkeyLocalMachine, k, "location"); loc != "" {
			roots = append(roots, loc)
		}
	}
	roots = append(roots,
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\EdgeWebView\Application`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\EdgeWebView\Application`),
		filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\EdgeWebView\Application`))
	for _, r := range roots {
		for _, dir := range []string{filepath.Join(r, ver), r} {
			p := filepath.Join(dir, "EBWebView", arch, "EmbeddedBrowserWebView.dll")
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	return "", errors.New("the WebView2 Runtime's files weren't found")
}

func webviewDataFolder() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, progName, "WebView2")
}

// ---- callbacks from WebView2 (all on the window's thread) ----

func onEnvironmentCreated(this, hr, env uintptr) uintptr {
	if int32(hr) < 0 || env == 0 {
		messageBox(dash.hwnd, fmt.Sprintf("The dashboard couldn't start the WebView2 engine (error 0x%08X).\n\nTry reinstalling the Microsoft Edge WebView2 Runtime.", uint32(hr)), mbIconError)
		return 0
	}
	if dash.hwnd == 0 {
		return 0 // the window was closed while WebView2 was starting
	}
	comAddRef(env)
	dash.env = env
	comCall(env, envCreateController, dash.hwnd, ctlCompletedHandler.ptr())
	return 0
}

func onControllerCreated(this, hr, controller uintptr) uintptr {
	if int32(hr) < 0 || controller == 0 || dash.hwnd == 0 {
		return 0
	}
	comAddRef(controller)
	dash.controller = controller
	var view uintptr
	comCall(controller, ctlGetCoreWebView2, uintptr(unsafe.Pointer(&view)))
	if view == 0 {
		return 0
	}
	dash.view = view
	var settings uintptr
	comCall(view, wvGetSettings, uintptr(unsafe.Pointer(&settings)))
	if settings != 0 {
		comCall(settings, setPutStatusBar, 0)
		comCall(settings, setPutHostObjects, 0)
		comCall(settings, setPutDefaultScriptDialogs, 1)
		comCall(settings, setPutDevTools, boolArg(os.Getenv("DT_DEVTOOLS") == "1"))
		comRelease(settings)
	}
	var token int64
	comCall(view, wvAddWebMessageReceived, webMessageHandler.ptr(), uintptr(unsafe.Pointer(&token)))
	comCall(view, wvAddNavigationStarting, navStartingHandler.ptr(), uintptr(unsafe.Pointer(&token)))
	comCall(view, wvAddFrameNavigationStarting, navStartingHandler.ptr(), uintptr(unsafe.Pointer(&token)))
	comCall(view, wvAddNewWindowRequested, newWindowHandler.ptr(), uintptr(unsafe.Pointer(&token)))
	resizeWebView()
	page := bundledPage()
	if dash.hash != "" {
		page = withStartTab(page, dash.hash)
	}
	comCall(view, wvNavigateToString, uintptr(unsafe.Pointer(u16(page))))
	comCall(controller, ctlPutIsVisible, 1)
	comCall(controller, ctlMoveFocus, 0)
	dash.ready = true
	return 0
}

// The window only ever shows the app's own page, handed over as a string
// (about:blank or a data: URL). The page can talk to the program, so any
// navigation elsewhere is cancelled and new windows aren't opened; web links
// a person clicks open in their browser instead.
func ownPage(uri string) bool {
	u := strings.ToLower(uri)
	return u == "" || strings.HasPrefix(u, "about:") || strings.HasPrefix(u, "data:")
}

// comString calls a getter that returns a CoTaskMem string, and frees it.
func comString(obj uintptr, idx int) string {
	var p uintptr
	if comCall(obj, idx, uintptr(unsafe.Pointer(&p))) != 0 || p == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(p)
	return fromU16ptr(p)
}

func onNavigationStarting(this, sender, args uintptr) uintptr {
	if !ownPage(comString(args, navGetURI)) {
		comCall(args, navPutCancel, 1)
	}
	return 0
}

func onNewWindowRequested(this, sender, args uintptr) uintptr {
	comCall(args, newWinPutHandled, 1) // never open a WebView window
	uri := comString(args, newWinGetURI)
	var user int32
	comCall(args, newWinGetUserInitiated, uintptr(unsafe.Pointer(&user)))
	if l := strings.ToLower(uri); user != 0 && (strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")) {
		shellOpen(uri)
	}
	return 0
}

func onWebMessage(this, sender, args uintptr) uintptr {
	if !ownPage(comString(args, argsGetSource)) {
		return 0 // only the app's own page talks to the program
	}
	var p uintptr
	if comCall(args, argsTryGetString, uintptr(unsafe.Pointer(&p))) != 0 || p == 0 {
		return 0
	}
	msg := fromU16ptr(p)
	procCoTaskMemFree.Call(p)
	go handleBridgeMessage(msg)
	return 0
}

// postToPage sends a message to the page. It must run on the window's thread.
func postToPage(json string) {
	if dash.view != 0 {
		comCall(dash.view, wvPostWebMessageAsString, uintptr(unsafe.Pointer(u16(json))))
	}
}

func resizeWebView() {
	if dash.controller == 0 {
		return
	}
	var rc rect
	procGetClientRect.Call(dash.hwnd, uintptr(unsafe.Pointer(&rc)))
	putBounds(dash.controller, rc)
}

func closeWebView() {
	if dash.controller != 0 {
		comCall(dash.controller, ctlClose)
		comRelease(dash.controller)
	}
	comRelease(dash.view)
	comRelease(dash.env)
	dash.controller, dash.view, dash.env, dash.ready = 0, 0, 0, false
}

type rect struct{ Left, Top, Right, Bottom int32 }
