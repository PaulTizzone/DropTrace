// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"compress/gzip"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The Configurator from the program itself (#155): `droptrace configurator`
// serves its page to this person's browser, with this program giving the
// answers (config.ConfCall), and --out saves the page as files, answered by
// the WebAssembly build as the website is. It never changes any settings.

//go:embed configurator
var confPage embed.FS

// savedParts are what only a saved page needs: DropTrace built for
// WebAssembly and Go's loader for it. nil in a build without them
// (configurator_saved.go).
var savedParts fs.FS

// confPageFiles are the page's files, by the name the browser asks for.
// backend.js is what answers the page: this program, or the WebAssembly.
func confPageFiles(backend string) map[string]func() ([]byte, error) {
	own := func(name string) func() ([]byte, error) {
		return func() ([]byte, error) { return confPage.ReadFile("configurator/" + name) }
	}
	shared := func(name string) func() ([]byte, error) {
		return func() ([]byte, error) { return webFiles.ReadFile(name) }
	}
	return map[string]func() ([]byte, error){
		"index.html": own("index.html"), "configurator.js": own("configurator.js"), "configurator.css": own("configurator.css"),
		"backend.js": own(backend), "app.css": shared("app.css"), "settings.js": shared("settings.js"),
	}
}

// confTypes are set here rather than asked of the system: Windows' registry
// can call .js something a browser then refuses.
var confTypes = map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8"}

// maxConfCall is the most one call may send: the three files and the values.
const maxConfCall = 8 << 20

// ConfiguratorRoutes is the page for this computer's browser. start is the
// profile to open first, or "".
func ConfiguratorRoutes(start string) http.Handler {
	files := confPageFiles("backend-local.js")
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if call, ok := strings.CutPrefix(r.URL.Path, "/conf/"); ok {
			confAnswer(rw, r, call, start)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		read, ok := files[name]
		if !ok {
			http.NotFound(rw, r)
			return
		}
		b, err := read()
		if err != nil {
			http.Error(rw, err.Error(), http.StatusInternalServerError)
			return
		}
		rw.Header().Set("Content-Type", confTypes[path.Ext(name)])
		rw.Write(b)
	})
}

func confAnswer(rw http.ResponseWriter, r *http.Request, call, start string) {
	if r.Method != http.MethodPost {
		http.Error(rw, "POST only", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxConfCall))
	if err != nil {
		http.Error(rw, "too much at once", http.StatusRequestEntityTooLarge)
		return
	}
	switch call {
	case "alive": // the page is still open (ConfiguratorGuard notes the time)
		WriteJSON(rw, map[string]any{"ok": true})
	case "profiles":
		WriteJSON(rw, map[string]any{"profiles": config.ListProfiles(), "active": config.ActiveProfile(), "start": start})
	case "open":
		var in struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(body, &in)
		files, err := confProfileFiles(in.Name)
		var s *config.ConfSession
		if err == nil {
			s, err = config.ConfLoad(files) // takes any secrets out, and says so
		}
		if err != nil {
			WriteJSON(rw, map[string]string{"error": err.Error()})
			return
		}
		crlf := false
		for _, text := range files {
			crlf = crlf || strings.Contains(text, "\r\n")
		}
		WriteJSON(rw, map[string]any{"loaded": s.Payload(), "crlf": crlf})
	default:
		WriteJSON(rw, config.ConfCall(call, body))
	}
}

// confProfileFiles reads one of this computer's profiles. secrets.conf is
// never opened. A file that isn't there is left
// out: the defaults are in use.
func confProfileFiles(name string) (map[string]string, error) {
	p := config.FindProfile(config.ConfigRoot(), name)
	if p == "" {
		return nil, fmt.Errorf("there's no profile called %s on this computer", name)
	}
	dir := filepath.Dir(config.ProfileConfigPath(p))
	files := map[string]string{}
	for _, f := range []string{config.FileCore, config.FileEvents, config.FileReport} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case errors.Is(err, fs.ErrPermission):
			return nil, fmt.Errorf("this account can't read %s: run droptrace configurator as an administrator, or open a copy of the file", filepath.Join(dir, f))
		case err != nil:
			return nil, err
		default:
			files[f] = string(b)
		}
	}
	return files, nil
}

// ConfiguratorGuard is ViewerGuard for the Configurator's page: only this
// person's browser, with the page's own calls as its only POSTs.
func ConfiguratorGuard(next http.Handler, addr, key string, last *atomic.Int64) http.Handler {
	return localGuard(next, addr, key, last, localPage{name: "Configurator", cookie: "droptrace_configurator",
		post: func(p string) bool { return strings.HasPrefix(p, "/conf/") }})
}

// SaveConfigurator writes the page into dir as files for any web server. It
// only writes into a folder that's new, empty, or already a saved
// Configurator, so it can't mix with or replace anything else.
func SaveConfigurator(dir string) error {
	if savedParts == nil {
		return errors.New("this build of DropTrace doesn't carry the part a saved page needs (the releases' programs do). Without --out, the Configurator opens from the program itself")
	}
	const wasm = "droptrace.wasm"
	have, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(have) > 0 {
		if _, err := os.Stat(filepath.Join(dir, wasm)); err != nil {
			return fmt.Errorf("%s has other files in it: name a new or empty folder, or one with a saved Configurator to replace", dir)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- a web page for anyone to read, no secrets in it
		return err
	}
	files := confPageFiles("backend-wasm.js")
	files["wasm_exec.js"] = func() ([]byte, error) { return fs.ReadFile(savedParts, "configurator-saved/wasm_exec.js") }
	files[wasm] = func() ([]byte, error) {
		f, err := savedParts.Open("configurator-saved/" + wasm + ".gz")
		if err != nil {
			return nil, err
		}
		defer f.Close()
		z, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		return io.ReadAll(z) // #nosec G110 -- this program's own embedded file
	}
	for name, read := range files {
		b, err := read()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
