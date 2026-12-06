package main

// `droptrace viewer [FILE]` and the droptrace-viewer program (docs/viewer.md).
// On Windows the dashboard opens in its own window (WebView2), as in the
// desktop app. Elsewhere, or without WebView2, it's served to the person's own
// browser on 127.0.0.1 only, on a random port, behind a one-time key, and the
// Viewer quits a few minutes after the page stops asking for anything.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// viewerIdle is how long the browser page may go quiet before the Viewer
// quits. Browsers slow the page's timers down to once a minute in a hidden
// tab, so this is well over that.
var viewerIdle = 4 * time.Minute

func viewerUsage() {
	name := progName + " viewer"
	if defaultCommand == "viewer" {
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
`, version, name)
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
		if file, ok = pickViewerFile(); !ok {
			if !viewerCanPick() {
				viewerUsage()
				return 1
			}
			return 0 // cancelled
		}
	}
	src, err := openViewerSource(file)
	if err != nil {
		viewerFail(fmt.Sprintf("Can't open %s: %v", filepath.Base(file), err))
		return 1
	}
	defer src.Close()
	a := &app{fixed: true, readOnly: true, viewer: src}
	clockNow = func() time.Time { return src.asAt }
	if !browser && viewerWindow(a, src) {
		return 0
	}
	return serveViewerBrowser(a, !noOpen)
}

// viewerFail tells the person something went wrong: in a message box where
// there's no terminal to read (Windows), and on stderr.
func viewerFail(msg string) {
	fmt.Fprintln(os.Stderr, progName+": "+msg)
	viewerMessage(msg)
}

// viewerStatus is the dashboard's status for the Viewer: no live data, just
// where the logs came from.
func (a *app) viewerStatus() *StatusSnapshot {
	v := a.viewer
	info := v.info
	info.CanOpen = viewerCanPick()
	zone, _ := v.asAt.In(time.Local).Zone()
	host := info.Host
	if host == "" {
		host = "unknown computer"
	}
	bl, _ := loadBaseline(v.logDir)
	return &StatusSnapshot{Version: version, Host: host, Profile: v.cfg.Profile, Now: v.asAt.Unix(), TZ: zone, Clock: -1, Stale: true,
		Settings: map[string]string{}, OS: runtime.GOOS, Edition: "viewer", Service: "viewer", Viewer: &info, Baseline: bl}
}

// viewerRoutes are the Viewer's only actions: open another file (in a new
// Viewer), and in its own window, open a web link in the browser.
func (a *app) viewerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/viewer/open", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(rw, "POST only", http.StatusMethodNotAllowed)
			return
		}
		out := map[string]any{}
		if file, ok := pickViewerFile(); !ok {
			out["cancelled"] = true
		} else if err := startViewer(file); err != nil {
			out["error"] = err.Error()
		} else {
			out["ok"] = true
		}
		writeJSON(rw, out)
	})
	if viewerInWindow {
		mux.HandleFunc("/app/native/open-url", func(rw http.ResponseWriter, r *http.Request) {
			var in struct {
				URL string `json:"url"`
			}
			json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in)
			if strings.HasPrefix(in.URL, "https://") || strings.HasPrefix(in.URL, "http://") {
				openURL(in.URL)
			}
			writeJSON(rw, map[string]any{"ok": true})
		})
	}
}

// startViewer opens a file in a new Viewer of its own.
func startViewer(file string) error {
	self := os.Getenv("APPIMAGE") // inside an AppImage, the AppImage itself (its mount goes when this one quits)
	if self == "" {
		var err error
		if self, err = os.Executable(); err != nil {
			return err
		}
	}
	cmd := exec.Command(self, "viewer", file) // #nosec G204 -- this program, with a file the person picked
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// serveViewerBrowser serves the dashboard to the browser on 127.0.0.1.
func serveViewerBrowser(a *app, open bool) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		viewerFail("Can't start the Viewer's page: " + err.Error())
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
	srv := &http.Server{Handler: viewerGuard(a.routes(), addr, key, &last), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	go srv.Serve(ln)

	url := "http://" + addr + "/?key=" + key
	fmt.Printf("DropTrace Viewer: %s (%s)\nOpen: %s\nIt stops when you close the page (after a few minutes) or with Ctrl+C.\n", a.viewer.info.File, a.viewer.info.Kind, url)
	if open {
		if err := openURL(url); err != nil {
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
			if time.Since(time.Unix(last.Load(), 0)) > viewerIdle {
				srv.Close()
				return 0
			}
		}
	}
}

const viewerCookie = "droptrace_viewer"

// viewerGuard lets only this person's browser in: the address must be the
// one listened on (no other host name, so a web page can't reach it through
// DNS tricks), and the one-time key, given once in the address the Viewer
// opened, must come back as a cookie. It also adds the usual security
// headers and allows only GET and HEAD, plus the JSON POST to open a file.
func viewerGuard(next http.Handler, addr, key string, last *atomic.Int64) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Host != addr {
			http.Error(rw, "Wrong address.", http.StatusForbidden)
			return
		}
		if k := r.URL.Query().Get("key"); r.URL.Path == "/" && k != "" {
			if subtle.ConstantTimeCompare([]byte(k), []byte(key)) != 1 {
				http.Error(rw, "That isn't this Viewer's address. Open the one it printed.", http.StatusForbidden)
				return
			}
			http.SetCookie(rw, &http.Cookie{Name: viewerCookie, Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(rw, r, "/", http.StatusSeeOther) // the key leaves the address bar
			return
		}
		c, err := r.Cookie(viewerCookie)
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(key)) != 1 {
			http.Error(rw, "Open the address the DropTrace Viewer printed (it has a one-time key).", http.StatusForbidden)
			return
		}
		switch {
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
		case r.Method == http.MethodPost && r.URL.Path == "/viewer/open" && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"):
		default:
			h.Set("Allow", "GET, HEAD")
			http.Error(rw, "The Viewer is read-only.", http.StatusMethodNotAllowed)
			return
		}
		last.Store(time.Now().Unix())
		next.ServeHTTP(rw, r)
	})
}
