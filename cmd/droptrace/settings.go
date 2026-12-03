package main

import (
	"encoding/json"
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
	File         string            `json:"file"`
	Exists       bool              `json:"exists"`
	Modified     int64             `json:"modified"`
	Values       map[string]string `json:"values"`   // what the file says, or the default
	InFile       map[string]bool   `json:"in_file"`  // keys set in the file
	Defaults     map[string]string `json:"defaults"` //
	Help         map[string]string `json:"help"`
	Env          map[string]string `json:"env,omitempty"` // DT_ variables that override the file
	Errors       map[string]string `json:"errors"`
	Warnings     []string          `json:"warnings"`
	Adapters     []adapterInfo     `json:"adapters"`
	Gateway      string            `json:"gateway,omitempty"` // detected now
	WebhookKinds []string          `json:"webhook_kinds"`
	CanSave      bool              `json:"can_save"`
	LogBytes     int64             `json:"log_bytes"`
	DiskFree     int64             `json:"disk_free"`
	DiskTotal    int64             `json:"disk_total"`
	Version      string            `json:"version"`
	OS           string            `json:"os"`
	LogDirAuto   string            `json:"log_dir_auto"` // where logs go when LOG_DIR is empty
}

// fileValues reads the config file's settings (not the environment).
func fileValues(path string) (vals map[string]string, exists bool, warnings []string) {
	vals, warnings, err := readConfigFile(path)
	return vals, err == nil, warnings
}

func (a *app) settingsGet(rw http.ResponseWriter, r *http.Request) {
	p := settingsPayload{File: a.cfgPath, Values: map[string]string{}, InFile: map[string]bool{}, Defaults: map[string]string{},
		Help: map[string]string{}, Errors: map[string]string{}, Version: version, CanSave: a.native != nil, WebhookKinds: webhookEventKinds,
		OS: runtime.GOOS, LogDirAuto: defaultLogDir()}
	vals, exists, warns := fileValues(a.cfgPath)
	p.Exists, p.Warnings = exists, warns
	if fi, err := os.Stat(a.cfgPath); err == nil {
		p.Modified = fi.ModTime().UnixMilli()
	}
	for _, d := range settingDefs {
		p.Defaults[d.Key] = d.Default
		p.Help[d.Key] = d.Help
		p.Values[d.Key] = d.Default
		if v, ok := vals[d.Key]; ok {
			p.Values[d.Key] = v
			p.InFile[d.Key] = true
		}
		if v, ok := os.LookupEnv(envPrefix + d.Key); ok {
			if p.Env == nil {
				p.Env = map[string]string{}
			}
			p.Env[d.Key] = v
		}
	}
	if _, err := buildConfig(vals, false); err != nil {
		p.Errors = errorsByKey(err)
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

// settingsCheck validates a full set of values without saving anything.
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
	cur, _, _ := fileValues(a.cfgPath)
	out.Changes = settingsChanges(cur, req.Values)
	if _, err := buildConfig(mergeValues(cur, out.Changes), false); err != nil {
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
func settingsChanges(file, values map[string]string) map[string]string {
	ch := map[string]string{}
	for _, d := range settingDefs {
		v, ok := values[d.Key]
		if !ok {
			continue
		}
		v = cleanValue(v)
		cur, inFile := file[d.Key]
		if !inFile {
			cur = d.Default
		}
		if v != cur {
			ch[d.Key] = v
		}
	}
	return ch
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

// applySettings is what the elevated helper does: check the changes, write
// them into the config file (keeping everything else), and report what it did.
func applySettings(path string, changes map[string]string) error {
	raw, err := os.ReadFile(path)
	text := ""
	if err == nil {
		text = decodeText(raw)
	} else if !os.IsNotExist(err) {
		return err
	} else {
		text = defaultConfigText(nil)
	}
	cur, _, _ := fileValues(path)
	if _, err := buildConfig(mergeValues(cur, changes), false); err != nil {
		return err
	}
	out := updateConfigText(text, changes)
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(out), 0o644); err != nil {
		return err
	}
	return replaceFile(tmp, path)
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
