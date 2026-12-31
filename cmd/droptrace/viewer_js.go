// SPDX-License-Identifier: GPL-3.0-or-later

//go:build js && webviewer

package main

import (
	"mime"
	"os"
	"syscall/js"
	"time"
	_ "time/tzdata" // the browser has no time zone files

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The Viewer in the browser (#164): the same dashboard, answered in this
// worker (web/viewer/worker.js) instead of over a connection. dtView.open
// opens a file already in the in-memory file system (web/viewer/memfs.js);
// dtView.request answers one of the page's requests. Both answer with a
// message: they can't wait for the work in the call itself.
func main() {
	analyser.LimitViewer(viewerWebDays, viewerWebBytes, "use the DropTrace Viewer for Windows or Linux, or export a shorter period")
	analyser.Progress = func(n, of int) {
		post(map[string]any{"event": "progress", "n": n, "of": of})
	}
	web.Desktop.CanPick = func() bool { return true } // "Open another file…": the page answers it
	var app *web.App
	js.Global().Set("dtView", js.ValueOf(map[string]any{
		"version": about.Version,
		"open": js.FuncOf(func(_ js.Value, a []js.Value) any {
			file := a[0].String()
			go func() {
				src, err := analyser.OpenViewerSource(file)
				os.Remove(file) // it's unpacked, or refused
				if err != nil {
					post(map[string]any{"event": "opened", "error": err.Error()})
					return
				}
				human.ClockNow = func() time.Time { return src.AsAt }
				app = &web.App{Fixed: true, ReadOnly: true, Viewer: src}
				post(map[string]any{"event": "opened"})
			}()
			return nil
		}),
		"request": js.FuncOf(func(_ js.Value, a []js.Value) any {
			id, method, path, body := a[0].Int(), a[1].String(), a[2].String(), a[3].String()
			go func() {
				status, h, out := 503, map[string][]string(nil), []byte("no file is open")
				if app != nil {
					status, h, out = web.ServeInProcess(app.Routes(), method, path, []byte(body))
				}
				b := js.Global().Get("Uint8Array").New(len(out))
				js.CopyBytesToJS(b, out)
				m := map[string]any{"event": "answer", "id": id, "status": status, "body": b, "type": "", "name": "droptrace"}
				if t := h["Content-Type"]; len(t) > 0 {
					m["type"] = t[0]
				}
				if d := h["Content-Disposition"]; len(d) > 0 {
					if _, p, err := mime.ParseMediaType(d[0]); err == nil && p["filename"] != "" {
						m["name"] = p["filename"]
					}
				}
				post(m, b.Get("buffer"))
			}()
			return nil
		}),
	}))
	js.Global().Call("dtViewReady")
	select {} // keep answering
}

// What the browser version opens at most: its memory is limited, and it does
// one thing at a time.
const (
	viewerWebDays  = 31
	viewerWebBytes = 1 << 30 // unpacked; the page stops at a 100 MB file
)

// post sends the page a message, handing over (not copying) the buffers in give.
func post(m map[string]any, give ...any) {
	if len(give) == 0 {
		js.Global().Call("postMessage", m)
		return
	}
	js.Global().Call("postMessage", m, give)
}
