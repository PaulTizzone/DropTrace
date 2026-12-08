package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"
)

// The Settings page. It reads the config file, checks changes with exactly
// the same rules the service uses, and (in the tray app) saves them through
// an elevated helper. The page itself never writes anything.

type adapterInfo struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // ethernet, wifi, other
	Up   bool   `json:"up"`
	Desc string `json:"desc,omitempty"`
}

type settingsPayload struct {
	File       string              `json:"file"`
	Exists     bool                `json:"exists"`
	Modified   int64               `json:"modified"`
	Values     map[string]string   `json:"values"`   // what the file says, or the default
	InFile     map[string]bool     `json:"in_file"`  // keys set in the file
	Defaults   map[string]string   `json:"defaults"` //
	Help       map[string]string   `json:"help"`
	Env        map[string]string   `json:"env,omitempty"` // DT_ variables that override the file
	Errors     map[string]string   `json:"errors"`
	Warnings   []string            `json:"warnings"`
	Adapters   []adapterInfo       `json:"adapters"`
	Gateway    string              `json:"gateway,omitempty"` // detected now
	Files      map[string]string   `json:"files"`             // file name -> path
	FileOf     map[string]string   `json:"file_of"`           // key -> file it's written to
	Severities []string            `json:"severities"`
	Rules      map[string]RuleInfo `json:"rules"`      // every EVENT_ setting, as the page shows it
	Watches    []string            `json:"watches"`    // for the rule dialog
	Conditions map[string][]string `json:"conditions"` // condition kind -> watches it works with
	CanSave    bool                `json:"can_save"`
	LogBytes   int64               `json:"log_bytes"`
	DiskFree   int64               `json:"disk_free"`
	DiskTotal  int64               `json:"disk_total"`
	Version    string              `json:"version"`
	OS         string              `json:"os"`
	LogDirAuto string              `json:"log_dir_auto"`      // where logs go when LOG_DIR is empty
	Profile    string              `json:"profile,omitempty"` // the profile shown (see profile.go)
	// secrets.conf's settings, never their values: "set", "not set", or
	// "unknown" when this user can't read the file and the service hasn't said.
	Secrets map[string]string `json:"secrets"`
	Active  string            `json:"active_profile,omitempty"` // the one being monitored
	// The web page as saved (the desktop apps' Web page section, #29): off,
	// on (WebURL is its address) or login (on, but off for want of a login).
	// UserMode (the Flatpak) has no service, so no web page.
	WebState string `json:"web_state"`
	WebURL   string `json:"web_url,omitempty"`
	UserMode bool   `json:"user_mode,omitempty"`
}

// fileValues reads the config files' settings (not the environment): all
// three files together.
func fileValues(path string) (vals map[string]string, exists bool, warnings []string) {
	set, err := readConfigSet(path)
	if err != nil {
		return map[string]string{}, false, []string{err.Error()}
	}
	return set.All, set.exists(fileCore), set.Warnings
}

func (a *app) settingsGet(rw http.ResponseWriter, r *http.Request) {
	path := a.path()
	logAuto := defaultLogDir()
	if prof := profileOf(path); prof != "" {
		logAuto = profileLogDir(prof)
	}
	p := settingsPayload{File: path, Values: map[string]string{}, InFile: map[string]bool{}, Defaults: map[string]string{},
		Help: map[string]string{}, Errors: map[string]string{}, Version: version, CanSave: a.native != nil, Severities: append([]string{"off"}, severityNames...),
		Files: configPaths(path), FileOf: map[string]string{},
		Rules: map[string]RuleInfo{}, Watches: watchKinds, Conditions: ruleConditions(),
		OS: runtime.GOOS, LogDirAuto: logAuto}
	if p.Profile = profileOf(path); p.Profile != "" {
		p.Active = activeProfile()
	}
	set, err := readConfigSet(path)
	var warns []string
	vals, exists := map[string]string{}, false
	if err != nil {
		warns = []string{err.Error()}
	} else {
		vals, exists, warns = set.All, set.exists(fileCore), set.Warnings
	}
	p.Exists, p.Warnings = exists, warns
	p.Secrets = map[string]string{}
	var known map[string]bool // what the service says, when it's monitoring this profile
	if set != nil && set.SecretsHidden && isActiveConfig(path) {
		if s, _ := a.live(); s != nil && !s.Stale {
			known = s.Secrets
		}
	}
	for _, d := range secretDefs {
		switch v, ok := known[d.Key]; {
		case set == nil || !set.SecretsHidden:
			p.Secrets[d.Key] = map[bool]string{true: "set", false: "not set"}[strings.TrimSpace(vals[d.Key]) != ""]
		case ok:
			p.Secrets[d.Key] = map[bool]string{true: "set", false: "not set"}[v]
		default:
			p.Secrets[d.Key] = "unknown"
		}
	}
	if fi, err := os.Stat(path); err == nil {
		p.Modified = fi.ModTime().UnixMilli()
	}
	keys := []string{}
	for _, d := range settingDefs {
		keys = append(keys, d.Key)
		p.Defaults[d.Key] = d.Default
		p.Help[d.Key] = d.Help
	}
	for _, k := range sortedKeys(vals) {
		if !hasDefault(k) { // the person's own rules
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		p.FileOf[k] = keyFile(k)
		if isSecretKey(k) { // never sent to the page; Secrets says whether it's set
			if _, ok := os.LookupEnv(envPrefix + k); ok {
				if p.Env == nil {
					p.Env = map[string]string{}
				}
				p.Env[k] = "(set, hidden)"
			}
			continue
		}
		p.Values[k] = settingDefault(k)
		if v, ok := vals[k]; ok {
			p.Values[k] = v
			p.InFile[k] = true
		}
		if isEventKey(k) {
			p.Rules[k] = ruleInfo(k, p.Values[k])
		}
		if v, ok := os.LookupEnv(envPrefix + k); ok {
			if p.Env == nil {
				p.Env = map[string]string{}
			}
			p.Env[k] = v
		}
	}
	_, check := pendingSettings(path, nil)
	saved, err := buildConfig(check, false)
	if err != nil {
		p.Errors = errorsByKey(err)
	}
	p.UserMode, p.WebState = userMode() && !previewWebPage, "off"
	if saved != nil && saved.WebPort != 0 {
		p.WebState = "on"
		if webNeedsLogin(saved) {
			p.WebState = "login"
		} else if !p.UserMode {
			p.WebURL = webPageURL(saved)
		}
	}
	p.Adapters = platformAdapters()
	if gw := defaultGateway(""); gw != nil {
		p.Gateway = gw.String()
	}
	cfg, store := a.config()
	for _, d := range store.Days() {
		p.LogBytes += d.Size
	}
	p.DiskFree, p.DiskTotal, _ = diskSpace(cfg.LogDir)
	writeJSON(rw, p)
}

// previewWebPage lets `preview` (which runs in user mode for its profiles)
// show the desktop Web page section.
var previewWebPage bool

// settingsCheck validates a full set of values without saving anything.
// ruleCheck is POST /app/settings/rule {key, value}: one rule as the edit
// dialog shows it (its parts, canonical line and sentence, or its problem).
func (a *app) ruleCheck(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(rw, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct{ Key, Value string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(rw, err.Error(), 400)
		return
	}
	if !isEventKey(req.Key) {
		writeJSON(rw, RuleInfo{Error: "the name can only use letters, digits and _ (it becomes EVENT_NAME)"})
		return
	}
	writeJSON(rw, ruleInfo(req.Key, req.Value))
}

func (a *app) settingsCheck(rw http.ResponseWriter, r *http.Request) {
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
		Format  string            `json:"webhook_format,omitempty"`
	}{Errors: map[string]string{}}
	changes, check := pendingSettings(a.path(), req.Values)
	out.Changes = changes
	if _, err := buildConfig(check, false); err != nil {
		out.Errors = errorsByKey(err)
	}
	out.OK = len(out.Errors) == 0
	if u := strings.TrimSpace(req.Values["WEBHOOK_URL"]); u != "" {
		out.Format = detectWebhookFormat(u)
	}
	writeJSON(rw, out)
}

// settingsChanges lists the keys whose new value differs from what's in
// effect now (the file's value, or the default when the file doesn't say).
// The page sends a secret only when one is typed in (or "" to remove it);
// when secrets.conf can't be read here (hidden), any secret sent is a change.
func settingsChanges(file, values map[string]string, hidden bool) map[string]string {
	ch := map[string]string{}
	for k, v := range values {
		if !isKnownKey(k) {
			continue
		}
		v = oneLine(v)
		cur, inFile := file[k]
		if !inFile {
			cur = settingDefault(k)
		}
		if v != cur || (hidden && isSecretKey(k)) {
			ch[k] = v
		}
	}
	return ch
}

// pendingSettings is what saving the page's values would change, and the
// values to check them with. When secrets.conf can't be read (the desktop app
// as a normal user), a password is assumed to be there while WEB_USER is set;
// the elevated save checks again with the real values.
func pendingSettings(path string, values map[string]string) (changes, check map[string]string) {
	set, err := readConfigSet(path)
	cur := map[string]string{}
	hidden := false
	if err == nil {
		cur, hidden = set.All, set.SecretsHidden
	}
	changes = settingsChanges(cur, values, hidden)
	check = mergeValues(cur, changes)
	if _, given := changes["WEB_PASSWORD_HASH"]; hidden && !given && strings.TrimSpace(check["WEB_USER"]) != "" {
		check["WEB_PASSWORD_HASH"] = hiddenValue
	}
	return changes, check
}

func mergeValues(file, changes map[string]string) map[string]string {
	m := map[string]string{}
	for k, v := range file {
		m[k] = v
	}
	for k, v := range changes {
		m[k] = v
	}
	return m
}

// errorsByKey turns "KEY: message" lines into a map for the form.
func errorsByKey(err error) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(err.Error(), "\n") {
		k, msg, ok := strings.Cut(line, ": ")
		if !ok || !isKnownKey(k) {
			out["_"] = strings.TrimSpace(out["_"] + " " + line)
			continue
		}
		if out[k] != "" {
			out[k] += "; " + msg
		} else {
			out[k] = msg
		}
	}
	return out
}

// applySettings is what the elevated helper (and `set`) does: check the
// changes, write them into the config files (keeping everything else), and
// create a missing events.conf or report.conf only if a change goes there.
func applySettings(path string, changes map[string]string) error {
	return saveConfigSet(path, changes, false)
}

// saveConfigSet writes changes into droptrace.conf and the files beside it.
// With create, missing files are written from the defaults even with nothing
// to change in them (install). With changes, the whole result is checked
// first, and nothing is written if it has problems.
func saveConfigSet(main string, changes map[string]string, create bool) error {
	// Files an older version wrote are upgraded first; files a newer one
	// wrote are never written (migrate.go).
	if _, err := upgradeConfigSet(main); err != nil {
		return err
	}
	set, err := readConfigSet(main)
	if err != nil {
		return err
	}
	// A secret found in a file anyone can read moves to secrets.conf with
	// any save (or install).
	for k := range changes {
		if !validKeyName(k) {
			return settingsError{fmt.Errorf("%q isn't a setting name (letters, numbers and _ only)", k)}
		}
	}
	changes = mergeValues(nil, changes)
	for _, name := range configFileNames {
		for k, v := range set.Vals[name] {
			if _, given := changes[k]; name != fileSecrets && isSecretKey(k) && !given {
				changes[k] = v
			}
		}
	}
	// A password given in the clear is saved as its hash (password.go).
	pw, dropPlain := changes[plainPasswordKey]
	if dropPlain {
		delete(changes, plainPasswordKey)
		if strings.TrimSpace(pw) == "" {
			changes["WEB_PASSWORD_HASH"] = ""
		} else {
			h, err := hashPassword(pw)
			if err != nil {
				return err
			}
			changes["WEB_PASSWORD_HASH"] = h
		}
	}
	all := mergeValues(set.All, changes)
	for k, v := range all {
		if removable(k, v) {
			delete(all, k)
		}
	}
	if len(changes) > 0 {
		if _, err := buildConfig(all, false); err != nil {
			return settingsError{err}
		}
	}
	// Which file each change goes to.
	// A key is changed in every file it's in (so whichever one wins when
	// reading has the new value), or else added to its home file.
	per := map[string]map[string]string{}
	add := func(f, k, v string) {
		if per[f] == nil {
			per[f] = map[string]string{}
		}
		per[f][k] = v
	}
	for k, v := range changes {
		if isSecretKey(k) {
			// Secrets always go to secrets.conf, and leave any other file.
			add(fileSecrets, k, v)
			for _, name := range configFileNames {
				if _, ok := set.Vals[name][k]; ok && name != fileSecrets {
					add(name, k, dropKey)
				}
			}
			continue
		}
		found := false
		for _, name := range configFileNames {
			if _, ok := set.Vals[name][k]; ok {
				add(name, k, v)
				found = true
			}
		}
		if !found {
			add(keyFile(k), k, v)
		}
	}
	if dropPlain { // and any old line with it in the clear goes
		for _, name := range configFileNames {
			if hasKeyLine(set.Text[name], plainPasswordKey) {
				add(name, plainPasswordKey, dropKey)
			}
		}
	}
	type write struct{ path, text string }
	var writes []write
	if set.SecretsHidden {
		return fmt.Errorf("can't read %s: saving needs an administrator", set.Paths[fileSecrets])
	}
	for _, f := range configFileNames {
		ch := per[f]
		text, exists := set.Text[f]
		if !exists && !create && len(ch) == 0 {
			continue
		}
		if exists && len(ch) == 0 {
			continue
		}
		if !exists {
			text = defaultConfigText(f, nil)
		}
		writes = append(writes, write{set.Paths[f], updateConfigText(text, ch)})
	}
	for _, w := range writes {
		if err := writeConfigFile(w.path, w.text); err != nil {
			return err
		}
	}
	return nil
}

// settingsError is a save refused because the settings have problems (not
// because writing failed): apply-config's exit code tells the two apart.
type settingsError struct{ error }

func (e settingsError) Unwrap() error { return e.error }

func isInvalidSettings(err error) bool {
	var e settingsError
	return errors.As(err, &e)
}

// replaceFile moves src over dst, retrying briefly in case a reader (the tray
// app, Notepad) has dst open at that instant.
func replaceFile(src, dst string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	os.Remove(src)
	return err
}

// listAdapters names the network adapters for the Settings page's adapter list.
func listAdapters() []adapterInfo {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []adapterInfo
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		kind := adapterKind(i.Name)
		out = append(out, adapterInfo{Name: i.Name, Kind: kind, Up: i.Flags&net.FlagUp != 0})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Up && !out[b].Up })
	return out
}

func adapterKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "wi-fi"), strings.Contains(n, "wifi"), strings.Contains(n, "wireless"), strings.Contains(n, "wlan"):
		return "wifi"
	case strings.Contains(n, "ethernet"), strings.HasPrefix(n, "eth"), strings.HasPrefix(n, "en"):
		return "ethernet"
	}
	return "other"
}

// validKeyName is a name a setting can have in a file: a letter, then
// letters, numbers and _. Anything else (a space, a newline, "=") could
// write a second setting into the file without it being checked.
func validKeyName(k string) bool {
	if k == "" || !(k[0] >= 'A' && k[0] <= 'Z' || k[0] >= 'a' && k[0] <= 'z') {
		return false
	}
	for _, c := range k {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// setArgs turns `set`'s arguments into changes. "--stdin" (or "-") also reads
// KEY=value lines from standard input (blank lines and # comments skipped), so
// secrets like WEB_PASSWORD needn't go on a command line, which other programs
// and EDR process logs can see. A secret given on the command line still
// works, with a warning on stderr.
func setArgs(opts []string, stdin io.Reader, stderr io.Writer) (map[string]string, error) {
	changes := map[string]string{}
	add := func(o string, fromCmdLine bool) error {
		k, v, ok := strings.Cut(o, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !ok || !isKnownKey(k) {
			return fmt.Errorf("%q isn't KEY=value with a known setting (see default-config)", strings.TrimSpace(strings.SplitN(o, "=", 2)[0])+"=…")
		}
		if fromCmdLine && isSecretKey(k) && strings.TrimSpace(v) != "" {
			fmt.Fprintf(stderr, "Note: %s on the command line can be seen by other programs and process logs; next time pipe it in with `set --stdin`.\n", k)
		}
		changes[k] = strings.TrimSpace(v)
		return nil
	}
	for _, o := range opts {
		if o == "--stdin" || o == "-" {
			b, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
			if err != nil {
				return nil, fmt.Errorf("reading standard input: %v", err)
			}
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				if err := add(line, false); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := add(o, true); err != nil {
			return nil, err
		}
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("usage: set KEY=value [KEY=value ...] [--stdin]")
	}
	return changes, nil
}
