// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && gui && cgo

package window

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1 ayatana-appindicator3-0.1
#cgo CFLAGS: -Wno-deprecated-declarations
#include <stdlib.h>
#include <gtk/gtk.h>
#include "gui_linux.h"
*/
import "C"

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The Linux desktop app: a tray icon (StatusNotifierItem, through Ayatana
// AppIndicator) and a window showing the dashboard in WebKitGTK. All the
// logic is in linux_desktop.go; this file is only the GTK side. GTK runs on
// the program's main thread; other goroutines hand it work through onMain.
//
// Built with -tags gui (CGO_ENABLED=1) on a machine with the development
// packages for GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator (see
// docs/building.md). Runs with the matching runtime libraries.

const (
	menuStatus = 1 + iota
	menuOpen
	menuSettings
	menuPDF
	menuZIP
	menuLogs
	menuService
	menuStart
	menuRestart
	menuStop
	menuUpdate
	menuQuit
	menuCheckUpdate
	menuProfiles
	menuProfileBase = 100 // + the profile's place in gui.profiles
)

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

func fileDialog(mode int, title, suggested string) (string, bool) {
	var out string
	var ok bool
	onMain(func() {
		ct, cs := C.CString(title), C.CString(suggested)
		defer C.free(unsafe.Pointer(ct))
		defer C.free(unsafe.Pointer(cs))
		if r := C.dt_file_dialog(C.int(mode), ct, cs); r != nil {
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

// ---- the tray ----

func refreshTray() {
	s, cfg := gui.d.app.TrayStatus()
	svc := gui.d.serviceState()
	state, tip := trayView(s, svc)
	profs, active := trayProfiles(gui.d.app)
	var title, body string
	var notifyNow bool
	if cfg != nil {
		title, body, notifyNow = gui.d.watch.toNotify(s, cfg.NotifySeverity)
	}
	postMain(func() {
		if notifyNow {
			notifyDesktop(title, body)
		}
		if state != gui.state || tip != gui.tip {
			gui.state, gui.tip = state, tip
			ci, ct := C.CString(gui.icons[state]), C.CString(tip)
			C.dt_set_tray(ci, ct)
			C.free(unsafe.Pointer(ci))
			C.free(unsafe.Pointer(ct))
		}
		what := "Service: "
		if platform.UserMode() && !gui.d.viewer {
			what = "Monitor: "
		}
		label := C.CString(what + svc)
		C.dt_set_label(menuService, label)
		C.free(unsafe.Pointer(label))
		running := svc == "running"
		C.dt_set_visible(menuStart, cbool(!running && svc != "not installed"))
		C.dt_set_visible(menuRestart, cbool(running))
		C.dt_set_visible(menuStop, cbool(running))
		if key := strings.Join(profs, "\n") + "\x00" + active; key != gui.profKey {
			gui.profKey, gui.profiles = key, profs
			C.dt_profiles_clear()
			for i, p := range profs {
				l := C.CString(p)
				C.dt_profiles_add(C.int(menuProfileBase+i), l, cbool(p == active))
				C.free(unsafe.Pointer(l))
			}
			C.dt_set_visible(menuProfiles, cbool(len(profs) > 0))
		}
		up := gui.d.update.Load()
		C.dt_set_visible(menuUpdate, cbool(up != nil))
		C.dt_set_visible(menuCheckUpdate, cbool(up == nil))
		if up != nil {
			l := C.CString("Update available: " + up.Version + "...")
			C.dt_set_label(menuUpdate, l)
			C.free(unsafe.Pointer(l))
		}
	})
}

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

//export goMenu
func goMenu(id C.int) {
	switch int(id) {
	case menuOpen:
		openDashboard("")
	case menuSettings:
		openDashboard("settings")
	case menuPDF:
		go quickExport("/export/report.pdf?range=24h")
	case menuZIP:
		go quickExport("/export/logs.zip?range=7d")
	case menuLogs:
		cfg, _ := gui.d.app.Config()
		openPath(cfg.LogDir)
	case menuStart, menuRestart, menuStop:
		action := map[int]string{menuStart: "start", menuRestart: "restart", menuStop: "stop"}[int(id)]
		if platform.UserMode() {
			go func() {
				if err := gui.d.inAppControl(action); err != nil {
					message("The monitor didn't " + action + ": " + err.Error())
				}
				refreshTray()
			}()
			break
		}
		go func() {
			code, err := gui.d.asAdmin("service-control", action)
			if err != web.ErrCancelled && (err != nil || code != 0) {
				message("The service didn't " + action + ". See: journalctl -u droptrace")
			}
			refreshTray()
		}()
	case menuUpdate:
		if canInstallUpdates() {
			go installUpdateFlow()
			break
		}
		u := "https://github.com/PaulTizzone/droptrace/releases/latest"
		if up := gui.d.update.Load(); up != nil && up.URL != "" {
			u = up.URL
		}
		openPath(u)
	case menuCheckUpdate:
		go checkUpdateMenu()
	case menuQuit:
		C.gtk_main_quit()
	default:
		if i := int(id) - menuProfileBase; i >= 0 && i < len(gui.profiles) {
			name := gui.profiles[i]
			go func() {
				if name != config.ActiveProfile() {
					if p := trayUseProfile(gui.d.app, name, platform.UserMode(), gui.d.asAdmin, func() error { return gui.d.inAppControl("restart") }); p != "" {
						message(p)
					}
				}
				postMain(func() { gui.profKey = "" }) // tick the right one again, even after a cancel
				refreshTray()
			}()
		}
	}
}

func quickExport(path string) {
	if _, err := gui.d.saveExport(path); err != nil && err != web.ErrCancelled {
		message("Saving the export failed: " + err.Error())
	}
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

// ---- updates ----

var updating atomic.Bool

// installUpdateFlow is Install update (the tray menu, Check for updates now
// and Settings → Updates): it asks first, then runs `droptrace update --yes`
// as root through pkexec, which downloads the release, checks it against the
// signed SHA256SUMS and installs it as `sudo droptrace update` does. This
// app is then the old program, so it opens the new one and quits. Call it
// from a goroutine.
func installUpdateFlow() {
	up := gui.d.update.Load()
	if up == nil || !updating.CompareAndSwap(false, true) {
		return
	}
	defer updating.Store(false)
	if !confirm("Install DropTrace " + up.Version + "? (You have " + about.Version + ".)\n\nYou'll be asked for an administrator's password. The monitor pauses for a few seconds while it updates, then DropTrace opens again on the new version.") {
		return
	}
	// Each step goes in the system log: started and a cancelled prompt from
	// here, the rest from `update` itself (as root), and whether it installed
	// when the service starts again.
	reportUpdateStep("started", up.Version, "")
	notifyDesktop("Updating DropTrace", "Downloading "+up.Version+" and checking its signature.")
	code, out, err := gui.d.asAdminOut("update", "--yes")
	switch {
	case errors.Is(err, web.ErrCancelled):
		reportUpdateStep("cancelled", up.Version, "")
		return
	case err != nil:
		reportUpdateStep("failed", up.Version, "admin")
		message("The update didn't install: " + err.Error())
		return
	case code != 0:
		message("The update didn't install, so DropTrace is still " + about.Version + ".\n\n" + LastLines(out, 6))
		return
	}
	restartApp(up.Version)
}

// restartApp opens the newly installed desktop app and quits this one. The
// single-instance socket is closed first, so the new copy takes over rather
// than handing its window to this one.
func restartApp(version string) {
	exe, err := os.Executable() // the path, even though the file there is now the new program
	if err == nil {
		exe = strings.TrimSuffix(exe, " (deleted)")
		if gui.ln != nil {
			gui.ln.Close()
			gui.ln = nil
		}
		err = exec.Command(exe).Start() // #nosec G204 -- this app's own installed path, no arguments, no shell
	}
	if err != nil {
		message("Updated to DropTrace " + version + ". Quit DropTrace from the tray menu and open it again to use it.")
		return
	}
	postMain(func() { C.gtk_main_quit() })
}

// ---- one app per person ----

// The first copy listens on a socket; later copies ask it to open the window
// (or Settings) and exit. The socket sits in $XDG_RUNTIME_DIR, which only this
// user can reach, so no one else can take its name first; without one, an
// abstract socket (which anyone could take, so it's checked from both ends).
func singleInstance(tab string, background bool) (net.Listener, bool) {
	addr := singleInstanceAddr()
	if c, err := net.DialTimeout("unix", addr, time.Second); err == nil {
		if !sameUser(c) { // someone else holds the name: run on our own
			c.Close()
			return nil, true
		}
		if !background {
			fmt.Fprintf(c, "open %s\n", tab)
		}
		c.Close()
		return nil, false
	}
	if !strings.HasPrefix(addr, "@") {
		os.Remove(addr) // left by a copy that didn't exit cleanly (nothing answered on it)
	}
	ln, err := net.Listen("unix", addr)
	if err != nil {
		return nil, true // can't tell: carry on as the only copy
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			// An abstract socket has no file permissions, so anyone on the
			// machine could connect: only this user's own copies count.
			if !sameUser(c) {
				c.Close()
				continue
			}
			c.SetReadDeadline(time.Now().Add(2 * time.Second))
			line, _ := bufio.NewReader(io.LimitReader(c, 256)).ReadString('\n')
			c.Close()
			if f := strings.Fields(line); len(f) > 0 && f[0] == "open" {
				tab := ""
				if len(f) > 1 && web.DashTabs[f[1]] {
					tab = f[1]
				}
				postMain(func() { openDashboard(tab) })
			}
		}
	}()
	return ln, true
}

// CmdTray is the desktop app: droptrace-gui runs it by default.
//
//	--background   start in the tray only (autostart uses this)
//	--settings     open on the Settings page
func CmdTray(cfgPath string, opts []string) int {
	background, tab := false, ""
	for _, o := range opts {
		switch o {
		case "--background":
			background = true
		case "--settings":
			tab = "settings"
		}
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		fmt.Fprintln(os.Stderr, about.Name+": the desktop app needs a graphical session (no DISPLAY or WAYLAND_DISPLAY)")
		return 1
	}
	ln, first := singleInstance(tab, background)
	if !first {
		return 0
	}
	if ln != nil {
		defer ln.Close()
	}
	gui.ln = ln
	installUpdateUI = installUpdateFlow
	cid := C.CString(platform.AppID)
	C.dt_set_app_id(cid)
	C.free(unsafe.Pointer(cid))
	C.gtk_init(nil, nil)
	icons, err := trayIconFiles()
	if err != nil {
		fmt.Fprintln(os.Stderr, about.Name+": "+err.Error())
		return 1
	}
	gui.icons, gui.state = icons, -1
	gui.d = newLinuxDesktop(cfgPath, gtkUI{})
	if platform.UserMode() {
		if err := gui.d.startUserMode(); err != nil {
			// GTK's main loop isn't running yet, so message() (which waits for
			// it) would hang: queue the message to show once it starts.
			text := "DropTrace couldn't start monitoring: " + err.Error()
			go message(text)
		}
		defer gui.d.stopInApp()
	}
	gui.hasTray = C.dt_has_tray() != 0
	if gui.hasTray {
		ci := C.CString(icons[IconStopped])
		C.dt_tray(ci)
		C.free(unsafe.Pointer(ci))
	} else {
		background = false // no tray to wait in, so show the window
	}

	stop := make(chan struct{})
	go func() {
		refreshTray()
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		upd := time.NewTimer(20 * time.Second)
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				refreshTray()
			case <-upd.C:
				gui.d.backgroundUpdateCheck()
				upd.Reset(6 * time.Hour)
			}
		}
	}()
	if !background {
		openDashboard(tab)
	}
	C.gtk_main()
	close(stop)
	return 0
}

// checkUpdateMenu is the tray's "Check for updates now": it answers either
// way (#11), and a newer version goes straight to the install question, or
// its release page where this app can't install it.
func checkUpdateMenu() {
	a := gui.d.checkUpdateNow()
	refreshTray()
	if a.Newer && canInstallUpdates() {
		installUpdateFlow()
		return
	}
	if a.Newer && a.Info.URL != "" {
		message(a.Text + " Its release page opens in your browser.")
		openPath(a.Info.URL)
		return
	}
	message(a.Text)
}
