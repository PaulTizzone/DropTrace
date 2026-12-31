// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// inDocker makes this the Docker image's build, with these DT_ variables.
func inDocker(t *testing.T, env map[string]string) *config.Config {
	t.Helper()
	was := platform.Packaging
	t.Cleanup(func() { platform.Packaging = was })
	platform.Packaging = "docker"
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.BuildConfig(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg.LogDir = t.TempDir()
	return cfg
}

// In Docker the web page is read-only until DT_WEB_SETTINGS is set to on,
// and never opens without a login (#176).
func TestDockerPageOptIn(t *testing.T) {
	login := map[string]string{"DT_WEB_PORT": "8443", "DT_WEB_USER": "me", "DT_WEB_PASSWORD": "hunter2"}
	cfg := inDocker(t, login)
	if s := webSaveState(cfg); s.On || s.Print || !strings.Contains(s.Why, "DT_WEB_SETTINGS") {
		t.Errorf("not asked for: %+v", s)
	}
	// A droptrace.conf in /config lists every setting: that isn't asking.
	fromFile, err := config.BuildConfig(map[string]string{"WEB_SETTINGS": "on"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if s := webSaveState(fromFile); s.On {
		t.Errorf("on in a file only: %+v", s)
	}
	for v, on := range map[string]bool{"on": true, "off": false} {
		t.Setenv("DT_WEB_SETTINGS", v)
		cfg, _ := config.BuildConfig(nil, true)
		if s := webSaveState(cfg); s.On != on || s.Print != on {
			t.Errorf("DT_WEB_SETTINGS=%s: %+v", v, s)
		}
	}
	t.Setenv("DT_WEB_SETTINGS", "on")
	t.Setenv("DT_WEB_NO_LOGIN", "yes")
	noLogin, _ := config.BuildConfig(nil, true)
	if s := webSaveState(noLogin); s.On {
		t.Errorf("with no login: %+v", s)
	}
}

// Docker's Settings shows what the container runs with, never a secret, and
// prints the lines to copy; it saves nothing (#176).
func TestDockerPagePrintsSettings(t *testing.T) {
	cfg := inDocker(t, map[string]string{"DT_WEB_PORT": "8443", "DT_WEB_USER": "me", "DT_WEB_PASSWORD": "hunter2", "DT_WEB_SETTINGS": "on",
		"DT_KEEP_DAYS": "30", "DT_ALERT_1_TYPE": "ntfy", "DT_ALERT_1_URL": "https://ntfy.sh/hunter2"})
	m, _, _, _ := engine.FakeMonitor(t)
	m.Cfg = cfg
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m.Store = store
	a := NewApp(filepath.Join(t.TempDir(), "droptrace.conf"))
	a.mon, a.ReadOnly, a.webLogin = m, true, true
	a.webSave = webSaveState(cfg)
	a.Native = &webSaver{a: a, user: "me"}
	h := webGuard(a.Routes(), a.webSave.On)
	do := func(method, path string, body any) (int, string) {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
		r.Header.Set("X-DropTrace", "1")
		r.Header.Set("Content-Type", "application/json")
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		if strings.Contains(rw.Body.String(), "hunter2") {
			t.Errorf("%s holds a secret", path)
		}
		return rw.Code, rw.Body.String()
	}

	var p SettingsPayload
	code, body := do("GET", "/app/settings", nil)
	if err := json.Unmarshal([]byte(body), &p); code != 200 || err != nil {
		t.Fatalf("settings: %d %v", code, err)
	}
	if p.Values["KEEP_DAYS"] != "30" || p.Values["ALERT_1_TYPE"] != "ntfy" || p.Web == nil || !p.Web.Print || len(p.Env) != 0 {
		t.Errorf("not what the container runs with: %+v", p)
	}
	if p.Secrets["WEB_PASSWORD_HASH"] != "set" || p.Secrets["ALERT_1_URL"] != "set" || p.Secrets["ALERT_1_TOKEN"] != "not set" {
		t.Errorf("secrets: %v", p.Secrets)
	}

	_, body = do("POST", "/app/settings/check", map[string]any{"values": map[string]string{"KEEP_DAYS": "30", "DISK_MIN_FREE": "lots"}})
	if !strings.Contains(body, `"ok":false`) || strings.Contains(body, `"KEEP_DAYS"`) {
		t.Errorf("check: %s", body)
	}

	var out struct {
		OK     bool              `json:"ok"`
		Errors map[string]string `json:"errors"`
		Lines  []config.EnvLine  `json:"lines"`
	}
	_, body = do("POST", "/app/native/print-settings", map[string]any{"values": map[string]string{"KEEP_DAYS": "60", "WEB_PASSWORD": "hunter2"}})
	json.Unmarshal([]byte(body), &out)
	if !out.OK || len(out.Lines) != 1 || out.Lines[0].Compose != `DT_KEEP_DAYS: "60"` || out.Lines[0].Action != "replace" {
		t.Errorf("lines: %s", body)
	}
	_, body = do("POST", "/app/native/print-settings", map[string]any{"values": map[string]string{"KEEP_DAYS": "many"}})
	if !strings.Contains(body, `"errors"`) || strings.Contains(body, `"lines"`) {
		t.Errorf("a bad value was printed: %s", body)
	}

	for _, what := range []string{"save-settings", "profile", "mfa-start", "mfa-save", "mfa-off", "cleanup"} {
		if code, _ := do("POST", "/app/native/"+what, map[string]any{}); code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", what, code)
		}
	}
	if code, _ := do("GET", "/app/speedtest/providers", nil); code != 200 {
		t.Errorf("the speed test card's providers: %d", code)
	}
}

// Everywhere else, Settings saves, and there's nothing to print.
func TestOnlyDockerPrints(t *testing.T) {
	s := &webSaver{a: NewApp(filepath.Join(t.TempDir(), "droptrace.conf")), user: "me", lock: &lockout{}}
	rw := httptest.NewRecorder()
	s.ServeHTTP(rw, httptest.NewRequest("POST", "/app/native/print-settings", strings.NewReader("{}")))
	if rw.Code != http.StatusNotFound {
		t.Errorf("got %d, want 404", rw.Code)
	}
}
