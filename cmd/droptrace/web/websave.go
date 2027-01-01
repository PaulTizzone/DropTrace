// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// Saving from the web page (#80, dev-docs/design/web-page.md). The page's
// Settings, Profiles, speed test and Re-measure send the same requests as in
// the desktop app; on the web page they come here, in the service. Nothing
// here writes a setting: settings and profiles go to the root helper as a
// request (system.SubmitWebSave), after the same checks the desktop app
// makes and the web page's fences (config.WebSaveCheck), which the helper
// makes again. The speed test and Re-measure run in the service itself, and
// the baseline is saved in its own log folder.
//
// In Docker nothing can be saved: the settings are the container's
// environment. There the page is off until DT_WEB_SETTINGS=on, and Settings
// prints the lines to copy into docker-compose.yml instead (#176).

// webSaveMaxBody is the most a request from the page may send.
const webSaveMaxBody = 64 << 10

// WebSaveState is whether the web page may save, and why not, for the page.
type WebSaveState struct {
	On    bool   `json:"on"`
	Why   string `json:"why,omitempty"`   // why it can't, when WEB_SETTINGS is on
	Print bool   `json:"print,omitempty"` // in Docker: Settings prints lines to copy, and nothing is saved
}

// dockerOptIn says DT_WEB_SETTINGS is set to on: WEB_SETTINGS is on by
// default, but in Docker the page stays read-only until it's asked for
// (Paul, 2026-12-31). A droptrace.conf in /config lists every setting with
// its default, so only the environment counts.
func dockerOptIn(cfg *config.Config) bool {
	return cfg.WebSettings && strings.HasPrefix(cfg.Sources["WEB_SETTINGS"], "environment")
}

// webSaveState says whether this web page may save: WEB_SETTINGS on, a
// login, and the helper installed.
func webSaveState(cfg *config.Config) WebSaveState {
	switch {
	case !cfg.WebSettings:
		return WebSaveState{}
	case cfg.WebNoLogin || !cfg.WebHasLogin():
		return WebSaveState{Why: "saving from the web page needs its login"}
	}
	if platform.Docker() {
		if !dockerOptIn(cfg) {
			return WebSaveState{Why: "in Docker they come from docker-compose.yml. DT_WEB_SETTINGS: \"on\" in it turns on speed tests, Re-measure and Settings here"}
		}
		return WebSaveState{On: true, Print: true}
	}
	if ok, why := system.WebSaveAvailable(); !ok {
		return WebSaveState{Why: why}
	}
	return WebSaveState{On: true}
}

// sameSite says a POST came from this page itself: the page always sends
// X-DropTrace and JSON, which another site can't without a CORS preflight
// (never answered), and a browser's Origin and Sec-Fetch-Site, when sent,
// must be this page's.
func sameSite(r *http.Request) bool {
	if r.Header.Get("X-DropTrace") != "1" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return false
	}
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

// webPostAllowed: the page's POST routes the web page answers while it may
// save; any other POST is refused.
func webPostAllowed(path string) bool {
	switch path {
	case "/app/settings/check", "/app/settings/rule", "/app/settings/ookla", "/app/remeasure", "/app/speedtest":
		return true
	}
	return strings.HasPrefix(path, "/app/native/")
}

// webSaver is the web page's /app/native/ handler.
type webSaver struct {
	a    *App
	user string // WEB_USER, for the change notes
	lock *lockout
	mu   sync.Mutex // one save at a time

	// Two-step sign-in's setup (#109, mfasetup.go).
	cfg    *config.Config
	creds  *webCredentials
	sess   *sessions
	mfa    *mfa // nil while it's off
	setups mfaSetups
}

func (s *webSaver) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	what := strings.TrimPrefix(r.URL.Path, "/app/native/")
	var in map[string]any
	json.NewDecoder(io.LimitReader(r.Body, webSaveMaxBody)).Decode(&in)
	str := func(k string) string { v, _ := in[k].(string); return strings.TrimSpace(v) }
	by := s.user + " from " + s.lock.client(r)
	out := map[string]any{}
	// Docker's page prints its settings and saves none; no other page prints.
	allowed := what != "print-settings"
	if s.a.webSave.Print {
		allowed = what == "print-settings" || printNative(what)
	}
	if !allowed {
		http.Error(rw, "the web page can't do that here", http.StatusNotFound)
		return
	}
	switch what {
	case "print-settings":
		out = s.printSettings(in)
	case "save-settings":
		out = s.saveSettings(r, in, by)
	case "profile":
		out = s.profile(r.Context(), in, by)
	case "mfa-start", "mfa-verify", "mfa-codes", "mfa-save", "mfa-off":
		out = s.mfaStep(r, what, in)
	case "save-baseline", "keep-baseline":
		out = SaveRecordNative(what, in, s.a.Path(), true, false, nil)
	case "test-ping":
		ip := net.ParseIP(strings.Trim(str("ip"), "[] "))
		if ip == nil {
			out["error"] = "not an IP address"
			break
		}
		p, err := netprobe.NewPinger("", ip.To4() == nil)
		if err != nil {
			out["error"] = err.Error()
			break
		}
		best := -1.0
		for i := 0; i < 3; i++ {
			if r, ok, _ := p.Probe(ip, 0, 2*time.Second); ok && r.Kind == netprobe.KindEcho {
				if ms := float64(r.RTT.Microseconds()) / 1000; best < 0 || ms < best {
					best = ms
				}
			}
		}
		p.Close()
		if best >= 0 {
			out["ok"], out["ms"] = true, human.Round1(best)
		} else {
			out["error"] = "no reply"
		}
	case "test-dns":
		name := str("name")
		if name == "" {
			name = "google.com"
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		start := time.Now()
		_, err := engine.ResolverFor(str("server"), "").LookupIP(ctx, "ip4", name)
		cancel()
		if err != nil {
			out["error"] = engine.ShortErr(err)
		} else {
			out["ok"], out["ms"] = true, human.Round1(float64(time.Since(start).Microseconds())/1000)
		}
	case "test-tcp":
		res := engine.RunTCPChecks([]string{str("hostport")}, "")
		if res[0].OK {
			out["ok"], out["ms"] = true, res[0].Ms
		} else {
			out["error"] = res[0].Err
		}
	case "test-tls":
		if ms, why := engine.TestTLS(str("hostport")); why == "" {
			out["ok"], out["ms"] = true, ms
		} else {
			out["error"] = why
		}
	case "test-alert":
		n, vals := TestAlertArgs(in)
		if vals == nil { // the saved one: the service can read it
			if cfg, _ := s.a.Config(); cfg != nil {
				vals = cfg.Raw
			}
		}
		if err := analyser.TestChannel(n, vals); err != nil {
			out["error"] = err.Error()
		} else {
			out["ok"] = true
		}
	case "test-publicip":
		ip, err := engine.FetchPublicIP([]string{str("url")}, "")
		if err != nil {
			out["error"] = engine.ShortErr(err)
		} else {
			out["ok"], out["ip"] = true, ip
		}
	default:
		http.Error(rw, "the web page can't do that: use the desktop app, or droptrace on the computer itself", http.StatusNotFound)
		return
	}
	WriteJSON(rw, out)
}

// printNative: what the page may ask for besides saving settings, in Docker
// as anywhere: the tests, and Re-measure's baseline (or keeping the one there is), which
// the service saves in its own log folder.
func printNative(what string) bool {
	return what == "save-baseline" || what == "keep-baseline" || strings.HasPrefix(what, "test-")
}

// pageValues are the Settings page's values in a request.
func pageValues(in map[string]any) map[string]string {
	values := map[string]string{}
	if m, ok := in["values"].(map[string]any); ok {
		for k, v := range m {
			if v, ok := v.(string); ok {
				values[k] = v
			}
		}
	}
	return values
}

// printSettings checks the Settings page's values with the program's own
// rules and answers with the environment variables that make the changes
// (#176). Nothing is saved, and no secret is in them.
func (s *webSaver) printSettings(in map[string]any) map[string]any {
	cfg, _ := s.a.Config()
	if cfg == nil {
		return map[string]any{"error": "the settings can't be read"}
	}
	changes, check := cfg.RunningChanges(pageValues(in))
	if _, err := config.BuildConfig(check, false); err != nil {
		return map[string]any{"errors": config.ErrorsByKey(err)}
	}
	files, _, _ := config.FileValues(s.a.Path())
	return map[string]any{"ok": true, "lines": cfg.EnvLines(changes, files)}
}

// saveSettings checks the Settings page's values as the desktop app does,
// then with the web page's fences, and has the helper save them.
func (s *webSaver) saveSettings(r *http.Request, in map[string]any, by string) map[string]any {
	out := map[string]any{}
	path := s.a.Path()
	changes, check := config.PendingSettings(path, pageValues(in))
	if len(changes) == 0 {
		out["ok"], out["nothing"] = true, true
		return out
	}
	if r.TLS == nil {
		for k := range changes {
			if config.IsSecretKey(k) {
				out["errors"] = map[string]string{k: "secrets can be changed from the web page only over HTTPS"}
				return out
			}
		}
	}
	if _, err := config.BuildConfig(check, false); err != nil {
		out["errors"] = config.ErrorsByKey(err)
		return out
	}
	vals, _, _ := config.FileValues(path)
	if bad := config.WebSaveCheck(changes, vals); len(bad) > 0 {
		out["errors"] = bad
		return out
	}
	res, err := s.submit(r.Context(), system.WebSaveRequest{Kind: system.WebSaveSettings, Profile: config.ProfileOf(path), Changes: changes, By: by})
	switch {
	case err != nil:
		out["error"] = err.Error()
	case len(res.Errors) > 0:
		out["errors"] = res.Errors
	case !res.OK:
		out["error"] = res.Error
	default:
		out["ok"], out["changed"], out["restarting"] = true, len(changes), res.Restart
	}
	return out
}

// profile makes, renames, deletes or monitors a profile through the helper.
// Not Import… (an upload).
func (s *webSaver) profile(ctx context.Context, in map[string]any, by string) map[string]any {
	str := func(k string) string { v, _ := in[k].(string); return strings.TrimSpace(v) }
	out := map[string]any{}
	req := system.WebSaveRequest{Kind: system.WebSaveProfile, Action: str("action"), Name: str("name"), By: by}
	var check error
	switch req.Action {
	case "new":
		check = config.ValidProfileName(req.Name)
		if check == nil && config.FindProfile(config.ConfigRoot(), req.Name) != "" {
			check = fmt.Errorf("there's already a profile called %s", config.FindProfile(config.ConfigRoot(), req.Name))
		}
		req.Profile = str("from")
	case "rename":
		req.NewName = str("to")
		check = config.ValidProfileName(req.NewName)
	case "delete":
		if b, _ := in["logs"].(bool); b {
			check = errors.New("a profile's logs are evidence: they can be deleted only on the computer itself (droptrace profile delete NAME --logs)")
		}
	case "use":
	default:
		check = errors.New("the web page can't do that: use the desktop app, or droptrace profile on the computer itself")
	}
	if check != nil {
		out["error"] = check.Error()
		return out
	}
	res, err := s.submit(ctx, req)
	switch {
	case err != nil:
		out["error"] = err.Error()
	case !res.OK:
		out["error"] = res.Error
	default:
		out["ok"], out["profile"], out["active"], out["restarting"] = true, config.ActiveProfile(), config.ActiveProfile(), res.Restart
		if m := s.a.monitor(); m != nil {
			if what := profileChange(req, res.Restart); what != "" {
				m.WebProfileChanged(time.Now(), what, by)
			}
		}
	}
	return out
}

// profileChange words a profile change from the web page for the system log
// (#88), or "" when nothing changed.
func profileChange(req system.WebSaveRequest, restart bool) string {
	name := func(n string) string {
		if p := config.FindProfile(config.ConfigRoot(), n); p != "" {
			return p
		}
		return n
	}
	switch req.Action {
	case "new":
		if req.Profile == "" {
			return "made " + name(req.Name) + " (the standard settings, with this web page's)"
		}
		return "made " + name(req.Name) + " (a copy of " + name(req.Profile) + ")"
	case "rename":
		return "renamed " + req.Name + " to " + name(req.NewName)
	case "delete":
		return "deleted " + req.Name + " (its logs kept)"
	case "use":
		if restart {
			return "now monitoring " + config.ActiveProfile() + ": the service restarts on it"
		}
	}
	return ""
}

func (s *webSaver) submit(ctx context.Context, req system.WebSaveRequest) (*system.WebSaveResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return system.SubmitWebSave(ctx, req)
}
