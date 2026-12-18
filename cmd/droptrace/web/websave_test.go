// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// While the web page may save (#80), it takes a POST only on the page's own
// routes, from the page itself: X-DropTrace and JSON (which another site
// can't send without a preflight), and a same-origin Origin and
// Sec-Fetch-Site when the browser sends them.
func TestWebGuardSaving(t *testing.T) {
	h := webGuard(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("ok")) }), true)
	post := func(path string, hdr map[string]string) int {
		r := httptest.NewRequest("POST", "https://dt.example:8443"+path, strings.NewReader("{}"))
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		return rw.Code
	}
	page := map[string]string{"X-DropTrace": "1", "Content-Type": "application/json"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range page {
			m[a] = b
		}
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}
	for _, c := range []struct {
		name string
		path string
		hdr  map[string]string
		want int
	}{
		{"the page", "/app/native/save-settings", page, 200},
		{"same origin", "/app/native/profile", with("Origin", "https://dt.example:8443"), 200},
		{"same-origin fetch", "/app/remeasure", with("Sec-Fetch-Site", "same-origin"), 200},
		{"no header", "/app/native/save-settings", with("X-DropTrace", ""), 403},
		{"a form", "/app/native/save-settings", with("Content-Type", "application/x-www-form-urlencoded"), 403},
		{"other origin", "/app/native/save-settings", with("Origin", "https://evil.example"), 403},
		{"other port", "/app/native/save-settings", with("Origin", "https://dt.example:9999"), 403},
		{"cross-site", "/app/speedtest", with("Sec-Fetch-Site", "cross-site"), 403},
		{"not a save", "/api/status", page, 405},
		{"the wizard", "/app/wizard", page, 405},
		{"a profile view", "/app/profile/view", page, 405},
	} {
		if got := post(c.path, c.hdr); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	// Off: nothing but GET and HEAD.
	off := webGuard(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {}), false)
	r := httptest.NewRequest("POST", "/app/native/save-settings", strings.NewReader("{}"))
	for k, v := range page {
		r.Header.Set(k, v)
	}
	rw := httptest.NewRecorder()
	off.ServeHTTP(rw, r)
	if rw.Code != 405 {
		t.Errorf("saving off: got %d, want 405", rw.Code)
	}
}

// What the service refuses before the helper is asked: secrets over plain
// HTTP, the fenced settings, deleting logs, and anything the desktop app
// alone does. None of these reach the helper (there's none in this test, so
// a request that did would fail differently).
func TestWebSaverRefuses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "droptrace.conf")
	os.WriteFile(path, []byte("WEB_PORT=8443\nWEB_USER=admin\n"), 0o600)
	a := NewApp(path)
	s := &webSaver{a: a, user: "admin"}
	call := func(what string, body any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/app/native/"+what, strings.NewReader(string(b)))
		r.RemoteAddr = "192.0.2.7:5000"
		rw := httptest.NewRecorder()
		s.ServeHTTP(rw, r)
		out := map[string]any{}
		json.Unmarshal(rw.Body.Bytes(), &out)
		return rw.Code, out
	}
	errsOf := func(out map[string]any) map[string]any { m, _ := out["errors"].(map[string]any); return m }

	_, out := call("save-settings", map[string]any{"values": map[string]string{"WEBHOOK_URL": "https://hooks.example/x"}})
	if e := errsOf(out); e == nil || !strings.Contains(e["WEBHOOK_URL"].(string), "HTTPS") {
		t.Errorf("a secret over HTTP: %v", out)
	}
	_, out = call("save-settings", map[string]any{"values": map[string]string{"WEB_PASSWORD": "new-password-1"}})
	if e := errsOf(out); e == nil || e["WEB_PASSWORD"] == nil {
		t.Errorf("the password over HTTP: %v", out)
	}
	for k, v := range map[string]string{"WEB_SETTINGS": "off", "WEB_NO_LOGIN": "yes", "WEB_TLS": "off", "LOG_DIR": "/etc"} {
		_, out = call("save-settings", map[string]any{"values": map[string]string{k: v}})
		if e := errsOf(out); e == nil || e[k] == nil {
			t.Errorf("%s=%s: %v", k, v, out)
		}
	}
	_, out = call("save-settings", map[string]any{"values": map[string]string{"WEB_CERT": "/etc/shadow", "WEB_KEY": "/etc/shadow"}})
	if e := errsOf(out); e == nil || e["WEB_CERT"] == nil {
		t.Errorf("WEB_CERT: %v", out)
	}
	_, out = call("save-settings", map[string]any{"values": map[string]string{"TARGETS": "8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9"}})
	if out["nothing"] != true {
		t.Errorf("no change: %v", out)
	}
	_, out = call("profile", map[string]any{"action": "delete", "name": "Work", "logs": true})
	if e, _ := out["error"].(string); !strings.Contains(e, "evidence") {
		t.Errorf("deleting logs: %v", out)
	}
	for _, act := range []string{"import", "remember", ""} {
		_, out = call("profile", map[string]any{"action": act, "name": "Work"})
		if out["error"] == nil {
			t.Errorf("profile %q: %v", act, out)
		}
	}
	_, out = call("profile", map[string]any{"action": "new", "name": "../etc"})
	if out["error"] == nil {
		t.Errorf("a bad name: %v", out)
	}
	for _, what := range []string{"cleanup", "service", "install-update", "pick-folder", "open-folder", "open-config", "import-pick", "save-rule"} {
		if code, _ := call(what, map[string]any{}); code != 404 {
			t.Errorf("%s: got %d, want 404", what, code)
		}
	}
}

// #88: profile changes from the web page, as the system log's PROFILES line
// words them.
func TestProfileChangeWording(t *testing.T) {
	t.Setenv("DT_USER_MODE", "1") // profiles in an empty folder, not this computer's
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, c := range []struct {
		req     system.WebSaveRequest
		restart bool
		want    string
	}{
		{system.WebSaveRequest{Action: "new", Name: "Home"}, false, "made Home (the standard settings, with this web page's)"},
		{system.WebSaveRequest{Action: "new", Name: "Home", Profile: "Work"}, false, "made Home (a copy of Work)"},
		{system.WebSaveRequest{Action: "rename", Name: "Home", NewName: "Flat"}, false, "renamed Home to Flat"},
		{system.WebSaveRequest{Action: "delete", Name: "Flat"}, false, "deleted Flat (its logs kept)"},
		{system.WebSaveRequest{Action: "use", Name: "default"}, false, ""}, // already monitored: nothing changed
	} {
		if got := profileChange(c.req, c.restart); got != c.want {
			t.Errorf("%+v: %q, want %q", c.req, got, c.want)
		}
	}
}
