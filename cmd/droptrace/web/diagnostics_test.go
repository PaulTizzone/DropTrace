// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func diagServer(t *testing.T, settings, login bool) (*engine.Monitor, http.Handler) {
	t.Helper()
	m, _, _, _ := engine.FakeMonitor(t)
	store, err := logstore.NewStore(m.Cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m.Store = store
	m.Cfg.WebSettings, m.Cfg.WebNoLogin = settings, !login
	if login {
		m.Cfg.WebUser, m.Cfg.WebPassHash = "paul", testPasswordHash(t, "s3cret")
	}
	a := NewApp("")
	a.mon, a.ReadOnly, a.hideService = m, true, !login
	a.diagWhy = diagWebOff(m.Cfg)
	return m, webGuard(a.Routes(), false, a.diagPosts()...)
}

func diagPost(h http.Handler, body string, sameSite bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/app/diagnostics", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if sameSite {
		r.Header.Set("X-DropTrace", "1")
	}
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	return rw
}

func diagGet(t *testing.T, h http.Handler) diagList {
	t.Helper()
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, httptest.NewRequest("GET", "/api/diagnostics", nil))
	var l diagList
	if rw.Code != 200 || json.Unmarshal(rw.Body.Bytes(), &l) != nil {
		t.Fatalf("GET: %d %s", rw.Code, rw.Body)
	}
	return l
}

// #100: the web page changes entries when it may save (WEB_SETTINGS and its
// login), straight through the monitor, without the root helper; the
// change is in the raw log as from the web page.
func TestWebDiagnostics(t *testing.T) {
	m, h := diagServer(t, true, true)
	if l := diagGet(t, h); !l.CanEdit || len(l.Entries) != 0 || len(l.Choices.By) != 2 || len(l.Choices.Devices) != len(analyser.DiagDevices) || len(l.Choices.Devices[0].Events) == 0 {
		t.Fatalf("empty: %+v", l)
	}
	if rw := diagPost(h, `{"op":"add","entry":{"conditions":["rain"]},"when_at":"2026-11-14 09:30"}`, false); rw.Code != http.StatusForbidden {
		t.Errorf("a POST from elsewhere: %d", rw.Code)
	}
	if rw := diagPost(h, `{"op":"add","entry":{"conditions":["meteor"]}}`, true); rw.Code != 400 {
		t.Errorf("an unknown choice: %d %s", rw.Code, rw.Body)
	}
	if rw := diagPost(h, `{"op":"add","entry":{"conditions":["rain"],"notes":"pouring"},"when_at":"2026-11-14 09:30"}`, true); rw.Code != 200 {
		t.Fatalf("add: %d %s", rw.Code, rw.Body)
	}
	l := diagGet(t, h)
	if len(l.Entries) != 1 || l.Entries[0].WhenAt != "2026-11-14T09:30" || l.Entries[0].Summary != "Rain; pouring" {
		t.Errorf("listed: %+v", l.Entries)
	}
	raw, _ := os.ReadFile(m.Store.Dir + "/" + logstore.FilePrefix + time.Now().Format("2006-01-02") + logstore.RawExt)
	if !bytes.Contains(raw, []byte("DIAGNOSTICS added entry 1 (from the web page)")) || bytes.Contains(raw, []byte("pouring")) {
		t.Errorf("raw log:\n%s", raw)
	}
	// The report and the evidence ZIP carry it.
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, httptest.NewRequest("GET", "/export/logs.zip?from=2026-11-14&to=2026-11-15", nil))
	zr, err := zip.NewReader(bytes.NewReader(rw.Body.Bytes()), int64(rw.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range zr.File {
		found = found || f.Name == "logs/diagnostics.json"
	}
	if !found {
		t.Error("the evidence ZIP lacks logs/diagnostics.json")
	}
	if rw := diagPost(h, `{"op":"delete","id":1}`, true); rw.Code != 200 {
		t.Errorf("delete: %d %s", rw.Code, rw.Body)
	}
}

// WEB_SETTINGS off: read-only, and the POST is refused before it's read.
func TestWebDiagnosticsReadOnly(t *testing.T) {
	m, h := diagServer(t, false, true)
	analyser.SaveDiagnostics(m.Cfg.LogDir, &analyser.DiagFile{Next: 2, Entries: []analyser.DiagEntry{{ID: 1, When: time.Now().Unix(), Notes: "kept"}}})
	l := diagGet(t, h)
	if l.CanEdit || !strings.Contains(l.Why, "WEB_SETTINGS") || len(l.Entries) != 1 {
		t.Errorf("read-only: %+v", l)
	}
	if rw := diagPost(h, `{"op":"delete","id":1}`, true); rw.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST with WEB_SETTINGS off: %d", rw.Code)
	}
}

// No login: the entries are left out, like the service details, and can't
// be changed.
func TestWebDiagnosticsNoLogin(t *testing.T) {
	m, h := diagServer(t, true, false)
	analyser.SaveDiagnostics(m.Cfg.LogDir, &analyser.DiagFile{Next: 2, Entries: []analyser.DiagEntry{{ID: 1, When: time.Now().Unix(), Notes: "private words"}}})
	if l := diagGet(t, h); !l.Hidden || l.CanEdit || len(l.Entries) != 0 {
		t.Errorf("no login: %+v", l)
	}
	if rw := diagPost(h, `{"op":"delete","id":1}`, true); rw.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST with no login: %d", rw.Code)
	}
	for _, path := range []string{"/export/summary.txt", "/export/logs.zip", "/api/report?range=24h", "/export/viewer.zip", "/export/ai.zip"} {
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, httptest.NewRequest("GET", path, nil))
		body := rw.Body.Bytes()
		if zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body))); err == nil {
			for _, f := range zr.File {
				rc, _ := f.Open()
				b, _ := io.ReadAll(rc)
				rc.Close()
				if bytes.Contains(b, []byte("private words")) {
					t.Errorf("%s: %s holds the entry", path, f.Name)
				}
			}
		} else if bytes.Contains(body, []byte("private words")) {
			t.Errorf("%s holds the entry", path)
		}
	}
}

// The desktop app with LOGS_READABLE_BY=admins, as a standard user: the
// logs can't be read, so the tab says so instead of an error, and a save goes
// to the admin prompt rather than "the monitor isn't running". Settings the
// account can't read still give this profile's path, not the defaults'.
func TestWebDiagnosticsLocked(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions and a standard user")
	}
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	os.MkdirAll(logs, 0o755)
	cfgPath := filepath.Join(dir, "droptrace.conf")
	if err := config.SaveConfigSet(cfgPath, map[string]string{"LOG_DIR": logs}, true); err != nil {
		t.Fatal(err)
	}
	os.Chmod(logs, 0)
	t.Cleanup(func() { os.Chmod(logs, 0o755) })
	a := NewApp(cfgPath)
	a.Fixed, a.RequestsDir = true, filepath.Join(dir, "requests")
	h := a.Routes()
	if l := diagGet(t, h); l.Locked == "" || l.Error != "" || !l.CanEdit {
		t.Errorf("locked logs: %+v", l)
	}
	code, _, b := ServeInProcess(h, "POST", "/app/diagnostics", []byte(`{"op":"add","entry":{"notes":"x"}}`))
	if code != 200 || !strings.Contains(string(b), `"needs_admin":true`) {
		t.Errorf("a save with locked logs: %d %s", code, b)
	}

	os.Chmod(cfgPath, 0)
	t.Cleanup(func() { os.Chmod(cfgPath, 0o644) })
	if cfg, _ := NewApp(cfgPath).Config(); cfg.Path != cfgPath {
		t.Errorf("unreadable settings: path %q", cfg.Path)
	}
}

// #106: a photo is posted on its own, base64 in JSON, and read back as JSON
// (so it comes through the desktop app's bridge too); not with no login.
func TestWebDiagnosticsPhotos(t *testing.T) {
	m, h := diagServer(t, true, true)
	img := image.NewGray(image.Rect(0, 0, 30, 20))
	var jb bytes.Buffer
	jpeg.Encode(&jb, img, nil)
	photo := base64.StdEncoding.EncodeToString(jb.Bytes())
	if rw := diagPost(h, `{"op":"add","entry":{},"photo":"`+photo+`","caption":"The pit"}`, true); rw.Code != 200 {
		t.Fatalf("add with a photo: %d %s", rw.Code, rw.Body)
	}
	if rw := diagPost(h, `{"op":"photo","id":1,"photo":"`+base64.StdEncoding.EncodeToString([]byte("not a photo"))+`"}`, true); rw.Code != http.StatusConflict || !strings.Contains(rw.Body.String(), "only JPEG and PNG") {
		t.Errorf("not a photo: %d %s", rw.Code, rw.Body)
	}
	// Bigger than the usual 64 KB a save may be, but within a photo's.
	var jb2 bytes.Buffer
	jpeg.Encode(&jb2, image.NewGray(image.Rect(0, 0, 20, 30)), nil)
	pad := base64.StdEncoding.EncodeToString(append(jb2.Bytes(), make([]byte, 200<<10)...))
	if rw := diagPost(h, `{"op":"photo","id":1,"photo":"`+pad+`"}`, true); rw.Code != 200 {
		t.Errorf("a larger photo: %d %s", rw.Code, rw.Body)
	}
	l := diagGet(t, h)
	if len(l.Entries) != 1 || len(l.Entries[0].Photos) != 2 || l.Entries[0].Photos[0].Caption != "The pit" {
		t.Fatalf("listed: %+v", l.Entries)
	}
	hash := l.Entries[0].Photos[0].SHA256
	get := func(h http.Handler, q string) *httptest.ResponseRecorder {
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, httptest.NewRequest("GET", "/api/diagnostics/photo?h="+q, nil))
		return rw
	}
	rw := get(h, hash)
	var got struct{ JPEG []byte }
	if rw.Code != 200 || json.Unmarshal(rw.Body.Bytes(), &got) != nil || analyser.PhotoHash(got.JPEG) != hash {
		t.Errorf("the photo: %d %.80s", rw.Code, rw.Body)
	}
	for _, q := range []string{strings.Repeat("0", 64), "../../etc/passwd", ""} {
		if rw := get(h, q); rw.Code != 404 {
			t.Errorf("%q: %d", q, rw.Code)
		}
	}
	// With no login, left out.
	_, hidden := diagServer(t, true, false)
	analyser.SaveDiagPhoto(m.Cfg.LogDir, got.JPEG)
	if rw := get(hidden, hash); rw.Code != 404 {
		t.Errorf("no login: %d", rw.Code)
	}
}

// #138: a marked entry's figures, only for a marked entry, and not on a web
// page with no login.
func TestWebDiagnosticsCompare(t *testing.T) {
	get := func(h http.Handler, id string) (int, diagCompareView) {
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, httptest.NewRequest("GET", "/api/diagnostics/compare?id="+id, nil))
		var v diagCompareView
		json.Unmarshal(rw.Body.Bytes(), &v)
		return rw.Code, v
	}
	entries := func(m *engine.Monitor) {
		now := time.Now()
		if err := analyser.SaveDiagnostics(m.Cfg.LogDir, &analyser.DiagFile{Format: analyser.DiagFormat, Next: 4, Entries: []analyser.DiagEntry{
			{ID: 3, Layout: analyser.DiagLayout, When: now.Add(-time.Hour).Unix(), Notes: "today", Compare: true},
			{ID: 2, Layout: analyser.DiagLayout, When: now.Add(-50 * time.Hour).Unix(), Notes: "before", Compare: true},
			{ID: 1, Layout: analyser.DiagLayout, When: now.Add(-60 * time.Hour).Unix(), Notes: "not marked"}}}); err != nil {
			t.Fatal(err)
		}
	}
	m, h := diagServer(t, true, true)
	entries(m)
	if code, v := get(h, "3"); code != 200 || v.Wait == "" || v.Rows != nil {
		t.Errorf("too soon: %d %+v", code, v)
	}
	if code, v := get(h, "2"); code != 200 || len(v.Rows) < 6 || v.Note == "" {
		t.Errorf("two days on: %d %+v", code, v)
	}
	for _, id := range []string{"1", "9", "", "x"} {
		if code, _ := get(h, id); code != 404 {
			t.Errorf("entry %q: %d", id, code)
		}
	}
	m, h = diagServer(t, true, false)
	entries(m)
	if code, _ := get(h, "2"); code != 404 {
		t.Errorf("with no login: %d", code)
	}
}
