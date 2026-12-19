// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && cgo && (gui || viewergui)

package window

/*
#include <stdlib.h>
#include <gtk/gtk.h>
#include "gui_linux.h"
*/
import "C"

import (
	"os"
	"sync/atomic"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The Viewer in its own GTK window (#112), as on Windows: the Flatpak's
// Viewer (-tags viewergui) and `droptrace-gui viewer`. The Open box and Save
// As are GTK's own, which in a Flatpak go through the desktop's file chooser
// portal, so the sandbox needs no access to the person's files. Without a
// graphical session it falls back to the browser.

// ViewerAppID names the Viewer's window, menu entry and Flatpak.
const ViewerAppID = platform.AppID + ".Viewer"

// ViewerInWindow is set while the Viewer's window is open.
var ViewerInWindow bool

var (
	gtkStarted bool        // gtk_init has run (main thread only)
	gtkLoop    atomic.Bool // gtk_main is running: dialogs go through onMain
)

// gtkInit starts GTK for the Viewer, named as the Viewer, on the main thread
// (the main package locks it), once.
func gtkInit() bool {
	if gtkStarted {
		return true
	}
	if !hasDisplay() {
		return false
	}
	id := C.CString(ViewerAppID)
	C.dt_set_app_id(id)
	C.free(unsafe.Pointer(id))
	if C.gtk_init_check(nil, nil) == 0 {
		return false
	}
	gtkStarted = true
	return true
}

// onGTK runs f on the GTK thread: through the main loop once it runs (from
// any goroutine), or straight away before it does (the main thread, as the
// Viewer starts). False when there's no GTK to run it on.
func onGTK(f func()) bool {
	if gtkLoop.Load() {
		onMain(f)
		return true
	}
	if !gtkInit() {
		return false
	}
	f()
	return true
}

func ViewerCanPick() bool { return hasDisplay() }

func PickViewerFile() (string, bool) {
	return openDialog("Open DropTrace logs", "DropTrace exports", "*.zip *.tar.gz *.tgz")
}

// PickImportFile is the Open box for the desktop app's Import… (#32): a
// Viewer export is a ZIP.
func PickImportFile() (string, bool) {
	return openDialog("Import a Viewer export", "Viewer exports", "*.zip")
}

func openDialog(title, kind, patterns string) (string, bool) {
	var file string
	var ok bool
	onGTK(func() {
		ct, ck, cp := C.CString(title), C.CString(kind), C.CString(patterns)
		defer C.free(unsafe.Pointer(ct))
		defer C.free(unsafe.Pointer(ck))
		defer C.free(unsafe.Pointer(cp))
		if r := C.dt_open_dialog(ct, ck, cp); r != nil {
			file, ok = C.GoString(r), true
			C.free(unsafe.Pointer(r))
		}
	})
	return file, ok
}

// ViewerMessage shows an error in a dialog when there's no terminal to read
// it in (started from the app menu or the file manager).
func ViewerMessage(msg string) {
	if fi, err := os.Stderr.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		return
	}
	onGTK(func() {
		c := C.CString(msg)
		C.dt_message(c)
		C.free(unsafe.Pointer(c))
	})
}

// ViewerWindow shows the dashboard in its own window until it's closed. It
// returns false when there's no graphical session, so the browser is used.
func ViewerWindow(a *web.App, src *analyser.ViewerSource) bool {
	if !gtkInit() {
		return false
	}
	icons, err := trayIconFiles()
	if err != nil {
		return false
	}
	gui.icons = icons
	gui.d = &linuxDesktop{app: a, ui: gtkUI{}} // the page, Save As and nothing else: no settings, service or admin steps
	ViewerInWindow = true
	defer func() { ViewerInWindow = false }()
	C.dt_set_ephemeral(1)
	openDashboard("")
	title := C.CString("DropTrace Viewer · " + src.Info.File)
	C.dt_set_title(title)
	C.free(unsafe.Pointer(title))
	gtkLoop.Store(true)
	C.gtk_main() // until the window closes (goWindowClosed: no tray)
	gtkLoop.Store(false)
	return true
}
