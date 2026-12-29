// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// confAsk asks the Configurator's page one thing, past the guard.
func confAsk(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:5000"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	var out map[string]any
	json.Unmarshal(rw.Body.Bytes(), &out)
	return rw.Code, out
}

func TestConfiguratorGuard(t *testing.T) {
	var last atomic.Int64
	const addr = "127.0.0.1:5000"
	h := ConfiguratorGuard(ConfiguratorRoutes(""), addr, "k123", &last)
	do := func(method, target, host, cookieName, ctype string) int {
		r := httptest.NewRequest(method, target, strings.NewReader("{}"))
		r.Host = host
		if cookieName != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: "k123"})
		}
		r.Header.Set("Content-Type", ctype)
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		return rw.Code
	}
	mine := localCookie("droptrace_configurator", addr)
	for _, c := range []struct {
		what, method, target, host, cookie, ctype string
		want                                      int
	}{
		{"no cookie", "GET", "/", addr, "", "", 403},
		{"another host name", "GET", "/", "evil.example:5000", mine, "", 403},
		{"the Viewer's cookie", "GET", "/", addr, localCookie(viewerCookie, addr), "", 403},
		{"another port's cookie", "GET", "/", addr, localCookie("droptrace_configurator", "127.0.0.1:5001"), "", 403},
		{"a wrong key", "GET", "/?key=nope", addr, "", "", 403},
		{"the key", "GET", "/?key=k123", addr, "", "", 303},
		{"the page", "GET", "/", addr, mine, "", 200},
		{"a call", "POST", "/conf/alive", addr, mine, "application/json", 200},
		{"a form's POST", "POST", "/conf/load", addr, mine, "text/plain", 405},
		{"a POST elsewhere", "POST", "/", addr, mine, "application/json", 405},
		{"the dashboard's page", "GET", "/app.js", addr, mine, "", 404},
		{"a path out", "GET", "/../viewer.go", addr, mine, "", 404},
	} {
		if got := do(c.method, c.target, c.host, c.cookie, c.ctype); got != c.want {
			t.Errorf("%s: %d, want %d", c.what, got, c.want)
		}
	}
}

// A profile opened from this computer never brings its secrets, wherever
// they were put.
func TestConfiguratorOpensAProfile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("APPDATA", root)
	dir := filepath.Dir(config.ProfileConfigPath("office"))
	if !strings.HasPrefix(dir, root) {
		t.Skip("the profiles folder can't be moved here: " + dir)
	}
	os.MkdirAll(dir, 0o755)
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("droptrace.conf", "CONFIG_VERSION=\"1\"\r\n# mine\r\nKEEP_DAYS=\"77\"\r\nWEB_PASSWORD=\"hunter2\"\r\nALERT_1_URL=\"https://example.com/hook\"\r\n")
	write("secrets.conf", "CONFIG_VERSION=\"1\"\nALERT_1_TOKEN=\"sekrit\"\n")
	h := ConfiguratorRoutes("office")

	if _, p := confAsk(t, h, "POST", "/conf/profiles", "{}"); p["start"] != "office" || len(p["profiles"].([]any)) != 2 {
		t.Errorf("profiles: %v", p)
	}
	code, out := confAsk(t, h, "POST", "/conf/open", `{"name":"office"}`)
	if code != 200 || out["error"] != nil {
		t.Fatalf("open: %d %v", code, out)
	}
	all, _ := json.Marshal(out)
	for _, s := range []string{"hunter2", "example.com/hook", "sekrit"} {
		if bytes.Contains(all, []byte(s)) {
			t.Errorf("the secret %q reached the page", s)
		}
	}
	if !bytes.Contains(all, []byte("leaves out")) {
		t.Error("nothing says a secret was left out")
	}
	loaded := out["loaded"].(map[string]any)
	if out["crlf"] != true || loaded["values"].(map[string]any)["KEEP_DAYS"] != "77" || !strings.Contains(loaded["text"].(map[string]any)["droptrace.conf"].(string), "# mine") {
		t.Errorf("the profile's settings: crlf %v, %v", out["crlf"], loaded["text"])
	}
	for _, bad := range []string{"nope", "../office", "", "office/../office"} {
		b, _ := json.Marshal(map[string]string{"name": bad})
		if _, out := confAsk(t, h, "POST", "/conf/open", string(b)); out["error"] == nil {
			t.Errorf("profile %q opened", bad)
		}
	}
}

func TestConfiguratorOutput(t *testing.T) {
	h := ConfiguratorRoutes("")
	_, out := confAsk(t, h, "POST", "/conf/output", `{"files":{},"values":{"KEEP_DAYS":"30"},"profile":"office"}`)
	if out["linux"] != "/etc/droptrace/profiles/office" || out["windows"] != `C:\ProgramData\DropTrace\profiles\office` || len(out["files"].([]any)) != 4 {
		t.Errorf("output: %v", out)
	}
	for _, bad := range []string{`{"profile":"a b"}`, `{"profile":"$(id)"}`, `{"profile":"..\/x"}`, `not json`} {
		if _, out := confAsk(t, h, "POST", "/conf/output", bad); out["error"] == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	if _, out := confAsk(t, h, "POST", "/conf/nothing", "{}"); out["error"] == nil {
		t.Error("an unknown call was answered")
	}
	if code, _ := confAsk(t, h, "POST", "/conf/load", strings.Repeat("x", maxConfCall+1)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("too much at once: %d", code)
	}
}

// --out writes a whole page, and never among someone's other files.
func TestSaveConfigurator(t *testing.T) {
	was := savedParts
	defer func() { savedParts = was }()
	savedParts = nil
	dir := filepath.Join(t.TempDir(), "conf")
	if err := SaveConfigurator(dir); err == nil {
		t.Error("saved without the WebAssembly")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("made the folder although nothing could be saved")
	}
	var gz bytes.Buffer
	z := gzip.NewWriter(&gz)
	z.Write([]byte("wasm"))
	z.Close()
	savedParts = fstest.MapFS{"configurator-saved/droptrace.wasm.gz": {Data: gz.Bytes()}, "configurator-saved/wasm_exec.js": {Data: []byte("// go")}}
	for range 2 { // again, over the first
		if err := SaveConfigurator(dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"index.html", "configurator.js", "configurator.css", "backend.js", "app.css", "settings.js", "wasm_exec.js", "droptrace.wasm"} {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err != nil || len(b) == 0 {
			t.Errorf("%s: %v", f, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "backend.js")); !bytes.Contains(b, []byte("wasm_exec.js")) {
		t.Error("a saved page has the local page's backend")
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "index.html"), []byte("mine"), 0o644)
	if err := SaveConfigurator(other); err == nil {
		t.Error("saved among other files")
	}
	if b, _ := os.ReadFile(filepath.Join(other, "index.html")); string(b) != "mine" {
		t.Error("someone's file was replaced")
	}
}
