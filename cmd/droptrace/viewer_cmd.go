// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/window"
)

// viewerIdle is how long the browser page may go quiet before the Viewer
// quits. Browsers slow the page's timers down to once a minute in a hidden
// tab, so this is well over that.
var viewerIdle = 4 * time.Minute

func viewerUsage() {
	name := about.Name + " viewer"
	if about.DefaultCommand == "viewer" {
		name = "droptrace-viewer"
	}
	fmt.Fprintf(os.Stderr, `DropTrace Viewer %s: shows DropTrace logs from another computer, read-only.

Usage: %s [FILE] [--browser] [--no-open]

  FILE        a DropTrace Viewer export or evidence ZIP, a ZIP or .tar.gz of logs
              (the scripts' collect makes one), or a folder of logs. Without it,
              the Viewer asks for one.
  --browser   use your web browser even where the Viewer has its own window
  --no-open   don't open a browser; just print the address (e.g. over SSH)

More: https://github.com/PaulTizzone/droptrace/blob/main/docs/viewer.md
`, about.Version, name)
}

func cmdViewer(opts []string) int {
	file, browser, noOpen := "", false, false
	for _, o := range opts {
		switch o {
		case "--browser":
			browser = true
		case "--no-open":
			noOpen, browser = true, true
		case "-h", "--help", "help":
			viewerUsage()
			return 0
		default:
			if strings.HasPrefix(o, "-") || file != "" {
				viewerUsage()
				return 1
			}
			file = o
		}
	}
	if file == "" {
		var ok bool
		if file, ok = window.PickViewerFile(); !ok {
			if !window.ViewerCanPick() {
				viewerUsage()
				return 1
			}
			return 0 // cancelled
		}
	}
	src, err := analyser.OpenViewerSource(file)
	if err != nil {
		viewerFail(fmt.Sprintf("Can't open %s: %v", filepath.Base(file), err))
		return 1
	}
	defer src.Close()
	a := &web.App{Fixed: true, ReadOnly: true, Viewer: src}
	human.ClockNow = func() time.Time { return src.AsAt }
	if !browser && window.ViewerWindow(a, src) {
		return 0
	}
	return serveViewerBrowser(a, !noOpen)
}

// viewerFail tells the person something went wrong: in a message box where
// there's no terminal to read (Windows), and on stderr.
func viewerFail(msg string) {
	fmt.Fprintln(os.Stderr, about.Name+": "+msg)
	window.ViewerMessage(msg)
}

// serveViewerBrowser serves the dashboard to the browser on 127.0.0.1.
func serveViewerBrowser(a *web.App, open bool) int {
	return serveLocal(localServe{name: "Viewer", open: open, idle: viewerIdle, after: "a few minutes",
		about: fmt.Sprintf("DropTrace Viewer: %s (%s)", a.Viewer.Info.File, a.Viewer.Info.Kind),
		guard: func(addr, key string, last *atomic.Int64) http.Handler {
			return web.ViewerGuard(a.Routes(), addr, key, last)
		}})
}

// localServe is a page served to this person's own browser: the Viewer, or
// the Configurator.
type localServe struct {
	name  string // "Viewer"
	about string // the first line printed
	open  bool   // open the browser
	idle  time.Duration
	after string // idle, in words
	guard func(addr, key string, last *atomic.Int64) http.Handler
}

// serveLocal serves a page on 127.0.0.1, on a port of the system's choosing
// and behind a one-time key, until the page has been closed for a while.
func serveLocal(p localServe) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		viewerFail("Can't start the " + p.name + "'s page: " + err.Error())
		return 1
	}
	keyB := make([]byte, 24)
	if _, err := rand.Read(keyB); err != nil {
		viewerFail(err.Error())
		return 1
	}
	key := hex.EncodeToString(keyB)
	addr := ln.Addr().String()
	var last atomic.Int64
	last.Store(time.Now().Unix())
	srv := &http.Server{Handler: p.guard(addr, key, &last), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	go srv.Serve(ln)

	url := "http://" + addr + "/?key=" + key
	fmt.Printf("%s\nOpen: %s\nIt stops when you close the page (after %s) or with Ctrl+C.\n", p.about, url, p.after)
	if p.open {
		if err := window.OpenURL(url); err != nil {
			fmt.Fprintln(os.Stderr, "Couldn't open the browser ("+err.Error()+"): open the address above yourself.")
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			srv.Close()
			return 0
		case <-tick.C:
			if time.Since(time.Unix(last.Load(), 0)) > p.idle {
				srv.Close()
				return 0
			}
		}
	}
}
