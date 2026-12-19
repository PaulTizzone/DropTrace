// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && cgo && (gui || viewergui)

package window

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#cgo CFLAGS: -Wno-deprecated-declarations
#include <stdlib.h>
#include <gtk/gtk.h>
#include "gui_linux.h"
*/
import "C"

import (
	"encoding/json"
	"net"
	"strings"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The GTK side of the dashboard window and its dialogs (gtk_linux.c), shared
// by the Linux desktop app (-tags gui: gui_linux.go adds the tray) and the
// Viewer's own window (-tags viewergui: viewer_gtk_linux.go). All the logic
// is in linux_desktop.go. GTK runs on the program's main thread; other
// goroutines hand it work through onMain.
//
// Built with cgo on a machine with the development packages for GTK 3 and
// WebKitGTK 4.1 (and Ayatana AppIndicator for -tags gui; see
// docs/building.md). Runs with the matching runtime libraries.

var gui struct {
	d       *linuxDesktop
	ln      net.Listener // the single-instance socket, closed before a restart
	icons   map[IconState]string
	hasTray bool
	ready   bool // the page has loaded (it asks for /api/status first)
	tab     string
	state   IconState
	tip     string
	// The Profiles submenu as last made (GTK thread only).
	profiles []string
	profKey  string
}

// ---- running things on the GTK thread ----

var mainQueue = make(chan func(), 256)

//export goMainQueue
func goMainQueue() {
	for {
		select {
		case f := <-mainQueue:
			f()
		default:
			return
		}
	}
}

// onMain runs f on the GTK thread and waits for it. Never call it from the
// GTK thread itself (callbacks from C are on it already).
func onMain(f func()) {
	done := make(chan struct{})
	mainQueue <- func() { f(); close(done) }
	C.dt_wake()
	<-done
}

// postMain runs f on the GTK thread soon, without waiting.
func postMain(f func()) {
	mainQueue <- f
	C.dt_wake()
}

// ---- desktopUI for linux_desktop.go ----

type gtkUI struct{}

func (gtkUI) PickFolder(title string) (string, bool) { return fileDialog(1, title, "") }
func (gtkUI) SaveFile(name string) (string, bool)    { return fileDialog(0, "Save "+name, name) }

func fileDialog(mode C.int, title, suggested string) (string, bool) {
	var out string
	var ok bool
	onMain(func() {
		ct, cs := C.CString(title), C.CString(suggested)
		defer C.free(unsafe.Pointer(ct))
		defer C.free(unsafe.Pointer(cs))
		if r := C.dt_file_dialog(mode, ct, cs); r != nil {
			out, ok = C.GoString(r), true
			C.free(unsafe.Pointer(r))
		}
	})
	return out, ok
}

// ---- the page ----

//export goBridgeMessage
func goBridgeMessage(msg *C.char) {
	m := C.GoString(msg)
	if strings.Contains(m, `"/api/status"`) && !gui.ready {
		gui.ready = true
	}
	go func() {
		reply := gui.d.bridge(m)
		if reply != "" {
			postMain(func() { postToPage(reply) })
		}
	}()
}

// postToPage hands a message to bridge.js (window.__dtReceive). It runs on the
// GTK thread. The JSON goes in as a JS string literal: json.Marshal escapes
// everything that could break out of one.
func postToPage(msg string) {
	lit, _ := json.Marshal(msg)
	js := C.CString("window.__dtReceive && window.__dtReceive(" + string(lit) + ")")
	defer C.free(unsafe.Pointer(js))
	C.dt_run_js(js)
}

// openDashboard shows the window (on the GTK thread), on a tab if given.
func openDashboard(tab string) {
	if C.dt_window_visible() != 0 || gui.ready {
		ch := C.CString("")
		C.dt_show_window(ch, 0, 0, nil) // already made: just bring it forward
		C.free(unsafe.Pointer(ch))
		if web.DashTabs[tab] {
			msg, _ := json.Marshal(map[string]string{"event": "tab", "data": tab})
			postToPage(string(msg))
		}
		return
	}
	page := web.WithStartTab(web.BundledPage(), tab)
	html := C.CString(page)
	defer C.free(unsafe.Pointer(html))
	icon := C.CString(gui.icons[IconApp])
	defer C.free(unsafe.Pointer(icon))
	C.dt_show_window(html, 1280, 860, icon)
}

//export goWindowClosed
func goWindowClosed() {
	if !gui.hasTray {
		C.gtk_main_quit() // nowhere to live without a tray: closing the window quits
	}
}

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// message shows a small dialog. Call it from a goroutine, not the GTK thread.
func message(text string) {
	onMain(func() {
		c := C.CString(text)
		C.dt_message(c)
		C.free(unsafe.Pointer(c))
	})
}

// confirm asks a yes/no question. Call it from a goroutine, not the GTK thread.
func confirm(text string) bool {
	yes := false
	onMain(func() {
		c := C.CString(text)
		yes = C.dt_confirm(c) == 1
		C.free(unsafe.Pointer(c))
	})
	return yes
}
