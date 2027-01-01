// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// The Settings page. It reads the config file, checks changes with exactly
// the same rules the service uses, and (in the tray app) saves them through
// an elevated helper. The page itself never writes anything.

type SettingsPayload struct {
	File     string            `json:"file"`
	Exists   bool              `json:"exists"`
	Modified int64             `json:"modified"`
	Values   map[string]string `json:"values"`   // what the file says, or the default
	InFile   map[string]bool   `json:"in_file"`  // keys set in the file
	Defaults map[string]string `json:"defaults"` //
	Help     map[string]string `json:"help"`
	Env      map[string]string `json:"env,omitempty"` // DT_ variables that override the file
	Errors   map[string]string `json:"errors"`
	Warnings []string          `json:"warnings"`
	Removed  []string          `json:"removed,omitempty"` // removed settings with lines in the files (#107)
	// The removed settings that hold the person's own dates and words, shown
	// before they're taken out (#134).
	RemovedNotes []config.RemovedNote       `json:"removed_notes,omitempty"`
	Adapters     []engine.AdapterInfo       `json:"adapters"`
	Gateway      string                     `json:"gateway,omitempty"` // detected now
	Files        map[string]string          `json:"files"`             // file name -> path
	FileOf       map[string]string          `json:"file_of"`           // key -> file it's written to
	Severities   []string                   `json:"severities"`
	Rules        map[string]config.RuleInfo `json:"rules"`      // every EVENT_ setting, as the page shows it
	Watches      []string                   `json:"watches"`    // for the rule dialog
	Conditions   map[string][]string        `json:"conditions"` // condition kind -> watches it works with
	CanSave      bool                       `json:"can_save"`
	LogBytes     int64                      `json:"log_bytes"`
	DiskFree     int64                      `json:"disk_free"`
	DiskTotal    int64                      `json:"disk_total"`
	Version      string                     `json:"version"`
	OS           string                     `json:"os"`
	LogDirAuto   string                     `json:"log_dir_auto"`      // where logs go when LOG_DIR is empty
	Profile      string                     `json:"profile,omitempty"` // the profile shown (see config/profile.go)
	// Secrets.conf's settings, never their values: "set", "not set", or
	// "unknown" when this user can't read the file and the service hasn't said.
	Secrets map[string]string `json:"secrets"`
	Active  string            `json:"active_profile,omitempty"` // the one being monitored
	// The web page as saved (the desktop apps' Web page section, #29): off,
	// on (WebURL is its address) or login (on, but off for want of a login).
	// UserMode (the Flatpak) has no service, so no web page.
	WebState string `json:"web_state"`
	WebURL   string `json:"web_url,omitempty"`
	UserMode bool   `json:"user_mode,omitempty"`
	// The system's time zone (#41), shown beside TIMEZONE: "Australia/Sydney
	// (AEDT, UTC+11:00)" or "UTC". Not in the Configurator.
	SystemZone string `json:"system_zone,omitempty"`
	// Ookla's Speedtest CLI (#54): found, or why it can't be used. Not in
	// the Configurator.
	Ookla *engine.OoklaInfo `json:"ookla,omitempty"`
	// Saving from the service's web page (#80): what it can't change, and
	// whether secrets can be (only over HTTPS). Nil in the desktop apps.
	Web *WebSavePayload `json:"web,omitempty"`
	// Automatic updates (#148): whether this install can have them, why not,
	// and what they're doing. Not in the Configurator.
	Auto *AutoPayload `json:"auto,omitempty"`
}

// AutoPayload is what the Settings page shows of automatic updates.
type AutoPayload struct {
	Available bool   `json:"available"`
	Why       string `json:"why,omitempty"`  // why they aren't, and what does the updating instead
	Text      string `json:"text,omitempty"` // what's next, as saved
}

// autoPayload is AutoPayload for the settings saved in path. The updater
// goes by the monitored profile's.
func autoPayload(path string, saved *config.Config) *AutoPayload {
	p := &AutoPayload{}
	if PreviewAuto != nil {
		return PreviewAuto
	}
	if p.Available, p.Why = update.AutoAvailable(); !p.Available || saved == nil || !saved.AutoUpdate.On() {
		return p
	}
	if !config.IsActiveConfig(path) {
		p.Text = "The monitored profile's settings are the ones used: these start when this profile is monitored."
		return p
	}
	p.Text = update.AutoText(saved.AutoUpdate, update.ReadAutoState(), about.Version, time.Now())
	return p
}

// PreviewAuto is what `preview` shows instead (no install to ask).
var PreviewAuto *AutoPayload

// WebSavePayload is what the Settings page needs to know on the web page.
type WebSavePayload struct {
	Fixed   map[string]string `json:"fixed"`    // settings it can't change, and why
	Secrets bool              `json:"secrets"`  // secrets can be changed: the page is HTTPS
	Print   bool              `json:"print"`    // in Docker: nothing is saved, the changes are printed to copy (#176)
	LogRoot string            `json:"log_root"` // LOG_DIR may only be a folder directly inside it
	MFA     *MFAState         `json:"mfa"`      // two-step sign-in (#109)
}

func (a *App) settingsGet(rw http.ResponseWriter, r *http.Request) {
	path := a.Path()
	logAuto := config.DefaultLogDir()
	if prof := config.ProfileOf(path); prof != "" {
		logAuto = config.ProfileLogDir(prof)
	}
	p := SettingsPayload{File: path, Values: map[string]string{}, InFile: map[string]bool{}, Defaults: map[string]string{},
		Help: map[string]string{}, Errors: map[string]string{}, Version: about.Version, CanSave: a.Native != nil, Severities: append([]string{"off"}, config.SeverityNames...),
		Files: config.ConfigPaths(path), FileOf: map[string]string{},
		Rules: map[string]config.RuleInfo{}, Watches: config.WatchKinds, Conditions: config.RuleConditions(),
		OS: runtime.GOOS, LogDirAuto: logAuto, SystemZone: systemZone()}
	if p.Profile = config.ProfileOf(path); p.Profile != "" {
		p.Active = config.ActiveProfile()
	}
	set, err := config.ReadConfigSet(path)
	var warns []string
	vals, exists := map[string]string{}, false
	if err != nil {
		warns = []string{err.Error()}
	} else {
		vals, exists, warns = set.All, set.Exists(config.FileCore), set.Warnings
		p.Removed, p.RemovedNotes = set.Removed(), set.RemovedNotes()
	}
	p.Exists, p.Warnings = exists, warns
	p.Secrets = map[string]string{}
	var known map[string]bool // what the service says, when it's monitoring this profile
	if set != nil && set.SecretsHidden && config.IsActiveConfig(path) {
		if s, _ := a.live(); s != nil && !s.Stale {
			known = s.Secrets
		}
	}
	for _, k := range config.SecretKeys() {
		switch v, ok := known[k]; {
		case set == nil || !set.SecretsHidden:
			p.Secrets[k] = map[bool]string{true: "set", false: "not set"}[strings.TrimSpace(vals[k]) != ""]
		case ok:
			p.Secrets[k] = map[bool]string{true: "set", false: "not set"}[v]
		default:
			p.Secrets[k] = "unknown"
		}
	}
	if fi, err := os.Stat(path); err == nil {
		p.Modified = fi.ModTime().UnixMilli()
	}
	keys := []string{}
	for _, d := range config.SettingDefs {
		keys = append(keys, d.Key)
		p.Defaults[d.Key] = d.Default
		p.Help[d.Key] = d.Help
	}
	for _, k := range human.SortedKeys(vals) {
		if !config.HasDefault(k) { // the person's own rules
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		p.FileOf[k] = config.KeyFile(k)
		if config.IsSecretKey(k) { // never sent to the page; Secrets says whether it's set
			if _, ok := os.LookupEnv(platform.EnvPrefix + k); ok {
				if p.Env == nil {
					p.Env = map[string]string{}
				}
				p.Env[k] = "(set, hidden)"
			}
			continue
		}
		p.Values[k] = config.SettingDefault(k)
		if v, ok := vals[k]; ok {
			p.Values[k] = v
			p.InFile[k] = true
		}
		if config.IsEventKey(k) {
			p.Rules[k] = config.RuleInfoOf(k, p.Values[k])
		}
		if v, ok := os.LookupEnv(platform.EnvPrefix + k); ok {
			if p.Env == nil {
				p.Env = map[string]string{}
			}
			p.Env[k] = v
		}
	}
	_, check := config.PendingSettings(path, nil)
	saved, err := config.BuildConfig(check, false)
	if err != nil {
		p.Errors = config.ErrorsByKey(err)
	}
	p.UserMode, p.WebState = platform.UserMode() && !PreviewWebPage, "off"
	if saved != nil && saved.WebPort != 0 {
		p.WebState = "on"
		if WebNeedsLogin(saved) {
			p.WebState = "login"
		} else if !p.UserMode {
			p.WebURL = WebPageURL(saved)
		}
	}
	p.Auto = autoPayload(path, saved)
	p.Adapters = engine.PlatformAdapters()
	o := ooklaInfo()
	p.Ookla = &o
	if gw := netprobe.DefaultGateway(""); gw != nil {
		p.Gateway = gw.String()
	}
	cfg, store := a.Config()
	for _, d := range store.Days() {
		p.LogBytes += d.Size
	}
	p.DiskFree, p.DiskTotal, _ = platform.DiskSpace(cfg.LogDir)
	if a.ReadOnly {
		p.Web = &WebSavePayload{Fixed: config.WebFixed(), Secrets: r.TLS != nil, LogRoot: config.LogRoot(), MFA: a.mfaState()}
		// What config.WebSaveCheck allows only one way (it's that way here).
		p.Web.Fixed["WEB_NO_LOGIN"] = "the login can be turned off only on the computer itself"
	}
	if a.webSave.Print {
		p.running(cfg)
	}
	WriteJSON(rw, p)
}

// printFixed are the settings Docker's Settings page doesn't print, and why.
var printFixed = map[string]string{
	"LOG_DIR":         "in Docker the logs are always in /data, in the profile's own folder",
	"WEB_FIREWALL":    "in Docker the host's firewall is left to you",
	"SPEEDTEST_OOKLA": "Ookla's program isn't in the Docker image (its licence doesn't allow it)",
}

// running shows the settings the monitor is running with, from the
// environment and any files together: in Docker those are what the printed
// lines change (#176). Never a secret, only whether it's set.
func (p *SettingsPayload) running(cfg *config.Config) {
	p.Values, p.InFile, p.Env, p.Errors = map[string]string{}, map[string]bool{}, nil, map[string]string{}
	p.Removed, p.RemovedNotes = nil, nil
	p.Rules = map[string]config.RuleInfo{}
	for k, v := range cfg.Raw {
		if !config.IsKnownKey(k) || config.IsSecretKey(k) {
			continue
		}
		p.Values[k], p.FileOf[k] = v, config.KeyFile(k)
		if config.IsEventKey(k) {
			p.Rules[k] = config.RuleInfoOf(k, v)
		}
	}
	for _, k := range config.SecretKeys() {
		p.Secrets[k] = map[bool]string{true: "set", false: "not set"}[strings.TrimSpace(cfg.Raw[k]) != ""]
	}
	if cfg.WebHasLogin() { // DT_WEB_PASSWORD is hashed in memory
		p.Secrets["WEB_PASSWORD_HASH"] = "set"
	}
	p.WebState, p.WebURL = "on", WebPageURL(cfg)
	p.Web = &WebSavePayload{Fixed: printFixed, Print: true}
}

// PreviewWebPage lets `preview` (which runs in user mode for its profiles)
// show the desktop Web page section.
var PreviewWebPage bool

// settingsCheck validates a full set of values without saving anything.
// ruleCheck is POST /app/settings/rule {key, value}: one rule as the edit
// dialog shows it (its parts, canonical line and sentence, or its problem).
func (a *App) ruleCheck(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(rw, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct{ Key, Value string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(rw, err.Error(), 400)
		return
	}
	if !config.IsEventKey(req.Key) {
		WriteJSON(rw, config.RuleInfo{Error: "the name can only use letters, digits and _ (it becomes EVENT_NAME)"})
		return
	}
	WriteJSON(rw, config.RuleInfoOf(req.Key, req.Value))
}

func (a *App) settingsCheck(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(rw, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Values map[string]string `json:"values"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(rw, err.Error(), 400)
		return
	}
	out := struct {
		OK      bool              `json:"ok"`
		Errors  map[string]string `json:"errors"`
		Changes map[string]string `json:"changes"`
	}{Errors: map[string]string{}}
	changes, check := config.PendingSettings(a.Path(), req.Values)
	if cfg, _ := a.Config(); a.webSave.Print && cfg != nil {
		changes, check = cfg.RunningChanges(req.Values)
	}
	out.Changes = changes
	if _, err := config.BuildConfig(check, false); err != nil {
		out.Errors = config.ErrorsByKey(err)
	}
	out.OK = len(out.Errors) == 0
	WriteJSON(rw, out)
}

// TestAlertArgs reads a Settings page's Test of an alert channel: its number,
// and the values typed in, or nil to test the saved channel.
func TestAlertArgs(in map[string]any) (int, map[string]string) {
	n := 0
	if f, ok := in["n"].(float64); ok && f >= 1 && f <= config.MaxAlertChannels {
		n = int(f)
	}
	m, ok := in["values"].(map[string]any)
	if !ok {
		return n, nil
	}
	vals := map[string]string{}
	for k, v := range m {
		if s, ok := v.(string); ok {
			vals[k] = s
		}
	}
	return n, config.ChannelValues(n, vals)
}

// systemZone names the system's time zone for the Settings page.
func systemZone() string {
	text := config.SystemZoneText()
	if name := logstore.ZoneIANA(nil); name != "" && text != "UTC" {
		return name + " (" + text + ")"
	}
	return text
}
