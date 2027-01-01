// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// viewerStatus is the dashboard's status for the Viewer: where the logs came
// from, and the connection as the analyser reads it at their end, worked out
// once (the logs don't change).
func (a *App) viewerStatus() *engine.StatusSnapshot {
	v := a.Viewer
	info := v.Info
	info.CanOpen = desktopCanPick()
	zone, _ := v.AsAt.In(time.Local).Zone()
	host := info.Host
	if host == "" {
		host = "unknown computer"
	}
	bl, _ := analyser.LoadBaseline(v.LogDir)
	a.viewerOnce.Do(func() { a.viewerNow = analyser.StateAt(v.Cfg, v.AsAt) })
	an := a.viewerNow
	return &engine.StatusSnapshot{Version: about.Version, Host: host, Profile: v.Cfg.Profile, Now: v.AsAt.Unix(), TZ: zone,
		Internet: an.Internet, IPv6On: slices.ContainsFunc(an.Probes, func(p analyser.ProbeLive) bool { return p.Kind == "target6" }), IPv6: an.IPv6, Probes: an.Probes,
		Ongoing: an.Open, Incidents: an.Incidents, Recent: an.Recent, LastTrace: an.LastTrace, DNS: an.DNS, TCP: an.TCP,
		PublicIP: an.PublicIP, PublicIPAt: an.PublicIPAt, CGNAT: an.CGNAT, CGNATDetail: an.CGNATDetail, Clock: an.Clock, ClockWhy: an.ClockWhy,
		Settings: map[string]string{"ping_every": human.Secs(v.Cfg.PingEvery)}, OS: runtime.GOOS, Edition: "viewer", Service: "viewer", Viewer: &info, Baseline: bl.At(v.AsAt.Unix()).Alone()}
}

// viewerRoutes are the Viewer's only actions: open another file (in a new
// Viewer), and in its own window, open a web link in the browser.
func (a *App) viewerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/viewer/open", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(rw, "POST only", http.StatusMethodNotAllowed)
			return
		}
		out := map[string]any{}
		if file, ok := desktopPickFile(); !ok {
			out["cancelled"] = true
		} else if err := startViewer(file); err != nil {
			out["error"] = err.Error()
		} else {
			out["ok"] = true
		}
		WriteJSON(rw, out)
	})
	if desktopInWindow() {
		mux.HandleFunc("/app/native/open-url", func(rw http.ResponseWriter, r *http.Request) {
			var in struct {
				URL string `json:"url"`
			}
			json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in)
			if strings.HasPrefix(in.URL, "https://") || strings.HasPrefix(in.URL, "http://") {
				Desktop.OpenURL(in.URL)
			}
			WriteJSON(rw, map[string]any{"ok": true})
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
	cmd := exec.Command(self, "viewer", file) // #nosec G204 G702 -- this program, with a file the person picked
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

const viewerCookie = "droptrace_viewer"

// ViewerGuard lets only this person's browser in to the Viewer, which is
// read-only but for the JSON POST that opens a file.
func ViewerGuard(next http.Handler, addr, key string, last *atomic.Int64) http.Handler {
	return localGuard(next, addr, key, last, localPage{name: "Viewer", cookie: viewerCookie,
		post: func(p string) bool { return p == "/viewer/open" }})
}

// localPage is a page this program serves to this person's own browser, on
// 127.0.0.1 only: the Viewer or the Configurator.
type localPage struct {
	name   string
	cookie string                 // its cookie's name, before the port
	post   func(path string) bool // the only paths that take a POST, as JSON
}

// localCookie is a page's cookie name. Browsers share cookies between every
// port of 127.0.0.1, so it has the port: two pages open at once each keep
// their own.
func localCookie(name, addr string) string {
	return name + "_" + addr[strings.LastIndexByte(addr, ':')+1:]
}

// localGuard lets only this person's browser in: the address must be the
// one listened on (no other host name, so a web page can't reach it through
// DNS tricks), and the one-time key, given once in the address the program
// opened, must come back as a cookie. It also adds the usual security
// headers and allows only GET and HEAD, plus the page's own JSON POSTs.
func localGuard(next http.Handler, addr, key string, last *atomic.Int64, page localPage) http.Handler {
	cookie := localCookie(page.cookie, addr)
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
				http.Error(rw, "That isn't this "+page.name+"'s address. Open the one it printed.", http.StatusForbidden)
				return
			}
			http.SetCookie(rw, &http.Cookie{Name: cookie, Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}) // #nosec G124 -- the page is plain http on 127.0.0.1, so the cookie can't be Secure
			// The key leaves the address bar.
			http.Redirect(rw, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(cookie)
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(key)) != 1 {
			http.Error(rw, "Open the address the DropTrace "+page.name+" printed (it has a one-time key).", http.StatusForbidden)
			return
		}
		switch {
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
		case r.Method == http.MethodPost && page.post(r.URL.Path) && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"):
		default:
			h.Set("Allow", "GET, HEAD")
			http.Error(rw, "The "+page.name+" doesn't take that.", http.StatusMethodNotAllowed)
			return
		}
		last.Store(time.Now().Unix())
		next.ServeHTTP(rw, r)
	})
}
