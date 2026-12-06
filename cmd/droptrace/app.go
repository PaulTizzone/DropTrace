package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// One dashboard, three ways to see it. This handler serves the page and its
// API (status, report, logs, exports, settings) and every edition uses it:
//   - the server edition serves it over HTTP, read-only, with live data
//     straight from the running monitor (web_server.go)
//   - the Windows desktop app passes each request from its WebView2 window to
//     this handler inside its own process (webview_windows.go)
//   - the Linux desktop app does the same from its WebKitGTK window (gui_linux.go)
// The desktop apps listen on nothing: they read the log folder and the status
// file the service keeps up to date.

//go:embed web
var webFiles embed.FS

// previewService stands in for the service's state in the test preview.
var previewService string

type app struct {
	cfgPath string // the droptrace.conf being shown
	fixed   bool   // cfgPath stays put; otherwise it follows the profiles (desktop apps)
	view    string // the profile picked in the window; "" follows the active one

	mu     sync.Mutex
	cfg    *Config
	cfgErr error
	cfgMod time.Time
	store  *Store
	cache  map[string]cachedReport

	native http.Handler // things only the desktop app can do: dialogs, elevation, service control

	measureJob job // Re-measure in the app
	speedJob   job // a speed test run from the app

	mon         *Monitor // the running monitor, when this process runs it (the service, or the app in user mode)
	readOnly    bool     // no Settings page at all (the server's web page)
	hideService bool     // leave report.conf's details out (a web page with no login)
	webLogin    bool     // the web page asks for WEB_USER and a password

	viewer *viewerSource // the Viewer: a file's logs, not this machine's (viewer.go)
}

type cachedReport struct {
	at  time.Time
	rep *Report
}

// monitor is the monitor running in this process, if any. The desktop app in
// user mode starts and restarts its own, so it's read under the lock.
// It's only given when the window shows the profile it's monitoring.
func (a *app) monitor() *Monitor {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.monLocked()
}

func (a *app) monLocked() *Monitor {
	if a.mon != nil && (a.fixed || a.mon.cfg.Path == a.pathLocked()) {
		return a.mon
	}
	return nil
}

// setMonitor swaps the monitor (nil when it stops), and with it the settings
// shown, which are the ones it's actually using.
func (a *app) setMonitor(m *Monitor) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.mon, a.cfg, a.cache = m, nil, map[string]cachedReport{}
	if a.monLocked() != nil {
		a.cfg, a.store = m.cfg, m.store
	}
}

func newApp(cfgPath string) *app {
	return &app{cfgPath: cfgPath, fixed: true, cache: map[string]cachedReport{}}
}

// path is the droptrace.conf the window shows: the profile picked in it, or
// else the active one. Switching clears what was read from the old one.
func (a *app) path() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pathLocked()
}

func (a *app) pathLocked() string {
	if a.fixed {
		return a.cfgPath
	}
	name := activeProfile()
	if a.view != "" {
		if p := findProfile(configRoot(), a.view); p != "" {
			name = p
		} else {
			a.view = "" // deleted or renamed elsewhere
		}
	}
	if p := profileConfigPath(name); p != a.cfgPath {
		a.cfgPath, a.cfg, a.cfgMod, a.cache = p, nil, time.Time{}, map[string]cachedReport{}
	}
	return a.cfgPath
}

// viewProfile picks the profile the window shows ("" for the active one).
func (a *app) viewProfile(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.view = name
	a.pathLocked()
}

// config returns the current settings, re-reading the file when it changes,
// so the window follows edits made by the Settings page, scripts or Notepad.
func (a *app) config() (*Config, *Store) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.viewer != nil {
		if a.store == nil {
			a.cfg, a.store, a.cache = a.viewer.cfg, &Store{dir: a.viewer.logDir}, map[string]cachedReport{}
		}
		return a.cfg, a.store
	}
	path := a.pathLocked()
	// The newest change to any of the config files (events.conf and
	// report.conf count too).
	var mod time.Time
	for _, p := range configPaths(path) {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(mod) {
			mod = fi.ModTime()
		}
	}
	if mon := a.monLocked(); mon != nil {
		// Serving the running monitor: show the settings it's actually using.
		if a.cfg == nil {
			a.cfg, a.store = mon.cfg, mon.store
		}
		return a.cfg, a.store
	}
	if a.cfg == nil || !mod.Equal(a.cfgMod) {
		cfg, _, err := LoadConfig(path)
		if cfg == nil {
			cfg, _ = buildConfig(nil, true)
		}
		applyTimezone(cfg)
		a.cfg, a.cfgErr, a.cfgMod = cfg, err, mod
		a.store = &Store{dir: cfg.LogDir} // read-only use: never opened for writing
		a.cache = map[string]cachedReport{}
	}
	return a.cfg, a.store
}

// live is the running monitor's own state (server), or else the service's
// status file (desktop apps).
func (a *app) live() (*StatusSnapshot, LiveView) {
	if a.viewer != nil {
		return a.viewerStatus(), nil
	}
	if mon := a.monitor(); mon != nil {
		s := mon.Snapshot()
		s.Service = "running"
		return &s, mon
	}
	cfg, _ := a.config()
	s, fresh := readStatus(cfg.LogDir)
	if s == nil {
		host, _ := os.Hostname()
		zone, _ := time.Now().Zone()
		s = &StatusSnapshot{Version: version, Host: host, Now: time.Now().Unix(), TZ: zone, Clock: -1, Stale: true, Settings: map[string]string{}, OS: runtime.GOOS,
			NoAccess: logsLocked(cfg.LogDir)}
		return s, nil
	}
	if !fresh {
		s.Stale = true
		return s, nil
	}
	return s, statusLive{s}
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFiles, "web")
	static := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(rw, r)
			return
		}
		b, _ := webFiles.ReadFile("web/index.html")
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-cache")
		rw.Write(b)
	})
	mux.Handle("/static/", http.StripPrefix("/static/", static))
	mux.HandleFunc("/api/status", func(rw http.ResponseWriter, r *http.Request) {
		s, live := a.live()
		if a.viewer != nil {
			// History only: nothing live, no service.
		} else if a.monitor() == nil { // a monitor in this process reports on itself; the desktop app asks the system
			s.Service = serviceStateText()
		}
		if previewService != "" {
			s.Service = previewService
		}
		s.WebPage = a.readOnly && a.viewer == nil
		s.WebLogin = a.webLogin
		if !a.fixed {
			s.Profile, s.ActiveProfile, s.Profiles = profileOf(a.path()), activeProfile(), listProfiles()
			if s.Profile != s.ActiveProfile {
				s.Stale = true // not being monitored: its status file is history
				s.Service = "not monitored"
			}
		}
		if s.Stale {
			// Old live data would be misleading: keep who and where, drop the rest.
			s.Probes, s.Ongoing, s.DNS, s.TCP = nil, nil, nil, nil
			s.Internet = GroupLive{}
		}
		now := clockNow()
		if rep := a.report(startOfDay(now), now, 20*time.Second, live); rep != nil {
			s.Today = DaySoFar{Dropouts: rep.Totals.Dropouts, DownSec: rep.Totals.DownSec, UptimePct: rep.Totals.UptimePct}
		}
		writeJSON(rw, s)
	})
	mux.HandleFunc("/api/report", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		_, live := a.live()
		writeJSON(rw, a.report(from, to, 15*time.Second, live))
	})
	mux.HandleFunc("/api/logs", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		_, store := a.config()
		limit := 2000
		if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l <= 20000 {
			limit = l
		}
		match := logMatcher(r.URL.Query().Get("kind"), r.URL.Query().Get("q"))
		// Newest entries are the most useful when there are too many: keep
		// the last ones.
		entries, truncated := store.ReadLog(from, to, match, -limit)
		type line struct {
			T    int64  `json:"t"`
			Text string `json:"text"`
		}
		out := struct {
			Lines     []line `json:"lines"`
			Total     int    `json:"total"`
			Truncated bool   `json:"truncated"`
		}{Truncated: truncated}
		for _, e := range entries {
			out.Lines = append(out.Lines, line{e.T.Unix(), e.Text})
		}
		out.Total = len(out.Lines)
		writeJSON(rw, out)
	})
	mux.HandleFunc("/export/report.pdf", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.config()
		_, live := a.live()
		rep := a.buildFor(cfg, store, from, to, live)
		rw.Header().Set("Content-Type", "application/pdf")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+exportName("report", from, to)+`.pdf"`)
		rw.Write(renderPDF(rep)) // #nosec G705 -- a PDF sent as application/pdf, not HTML
	})
	mux.HandleFunc("/export/log.txt", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		_, store := a.config()
		match := logMatcher(r.URL.Query().Get("kind"), r.URL.Query().Get("q"))
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		ext := "log"
		if r.URL.Query().Get("format") == "txt" {
			ext = "txt"
		}
		rw.Header().Set("Content-Disposition", `attachment; filename="`+exportName("log", from, to)+"."+ext+`"`)
		writeLogText(rw, store, from, to, match)
	})
	mux.HandleFunc("/export/summary.txt", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.config()
		_, live := a.live()
		rep := a.buildFor(cfg, store, from, to, live)
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+exportName("summary", from, to)+`.txt"`)
		rw.Write([]byte(summaryText(rep)))
	})
	mux.HandleFunc("/export/table.csv", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		table := r.URL.Query().Get("table")
		if table == "" {
			table = "incidents"
		}
		cfg, store := a.config()
		_, live := a.live()
		rep := a.buildFor(cfg, store, from, to, live)
		var buf bytes.Buffer
		if err := writeCSV(&buf, table, rep, store); err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		rw.Header().Set("Content-Type", "text/csv; charset=utf-8")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+exportName(table, from, to)+`.csv"`)
		rw.Write(buf.Bytes())
	})
	mux.HandleFunc("/export/logs.zip", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.config()
		_, live := a.live()
		rep := a.buildFor(cfg, store, from, to, live)
		rw.Header().Set("Content-Type", "application/zip")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+exportName("evidence", from, to)+`.zip"`)
		writeZip(rw, cfg, store, rep)
	})
	mux.HandleFunc("/export/viewer.zip", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.config()
		rw.Header().Set("Content-Type", "application/zip")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+exportName("viewer", from, to)+`.zip"`)
		writeViewerExport(rw, cfg, store, from, to, a.hideService)
	})
	mux.HandleFunc("/api/speedtests", func(rw http.ResponseWriter, r *http.Request) {
		cfg, _ := a.config()
		list := loadSpeedTests(cfg.LogDir)
		if list == nil {
			list = []*SpeedResult{}
		}
		writeJSON(rw, list)
	})
	if a.viewer != nil {
		a.viewerRoutes(mux)
		return mux
	}
	if a.readOnly {
		return mux
	}
	a.jobRoutes(mux)
	mux.HandleFunc("/app/profile/view", a.profileView)
	mux.HandleFunc("/app/settings", a.settingsGet)
	mux.HandleFunc("/app/settings/check", a.settingsCheck)
	mux.HandleFunc("/app/settings/rule", a.ruleCheck)
	if a.native != nil {
		mux.Handle("/app/native/", a.native)
	}
	return mux
}

func writeJSON(rw http.ResponseWriter, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(rw).Encode(v)
}

// buildFor builds a report and applies the web page's privacy rule: no
// service details without a login. Every report the page serves (the
// dashboard's and every download) goes through here.
func (a *app) buildFor(cfg *Config, store *Store, from, to time.Time, live LiveView) *Report {
	rep := buildReport(cfg, store, from, to, live)
	if a.hideService && rep != nil {
		rep.Service, rep.ServiceHidden = ServiceDetails{}, true
	}
	return rep
}

func (a *app) report(from, to time.Time, ttl time.Duration, live LiveView) *Report {
	cfg, store := a.config()
	key := fmt.Sprint(from.Unix(), "-", to.Unix()/15)
	a.mu.Lock()
	c, ok := a.cache[key]
	a.mu.Unlock()
	if ok && time.Since(c.at) < ttl {
		return c.rep
	}
	rep := a.buildFor(cfg, store, from, to, live)
	a.mu.Lock()
	if len(a.cache) > 20 {
		a.cache = map[string]cachedReport{}
	}
	a.cache[key] = cachedReport{time.Now(), rep}
	a.mu.Unlock()
	return rep
}

// dashTabs are the dashboard's tabs, the only values a start tab may take.
var dashTabs = map[string]bool{"overview": true, "details": true, "logs": true, "export": true, "settings": true}

// withStartTab opens the bundled page on a tab. Anything that isn't one of
// the dashboard's tabs is ignored, and the value is JSON-encoded, so it can
// never become script.
func withStartTab(page, tab string) string {
	if !dashTabs[tab] {
		return page
	}
	lit, _ := json.Marshal(tab)
	return strings.Replace(page, "<head>", "<head><script>window.NT_START_TAB="+string(lit)+"</script>", 1)
}

// bundledPage is the dashboard as one HTML document with the stylesheet and
// scripts inlined, for the window to show without fetching anything.
func bundledPage() string {
	html, _ := webFiles.ReadFile("web/index.html")
	css, _ := webFiles.ReadFile("web/app.css")
	page := string(html)
	page = strings.Replace(page, `<link rel="stylesheet" href="/static/app.css">`, "<style>\n"+string(css)+"\n</style>", 1)
	for _, js := range []string{"bridge.js", "app.js", "setup.js", "settings.js", "profiles.js"} {
		b, _ := webFiles.ReadFile("web/" + js)
		tag := `<script src="/static/` + js + `"></script>`
		// A literal </script> inside a script would end it early.
		page = strings.Replace(page, tag, "<script>\n"+strings.ReplaceAll(string(b), "</script", `<\/script`)+"\n</script>", 1)
	}
	return page
}

// serveInProcess runs one request through the handler and returns the result,
// the way the window's bridge does. No network is involved.
func serveInProcess(h http.Handler, method, path string, body []byte) (status int, header http.Header, out []byte) {
	req, err := http.NewRequest(method, "http://app"+path, bytes.NewReader(body))
	if err != nil {
		return 400, http.Header{}, []byte(err.Error())
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := &recorder{header: http.Header{}, status: 200}
	h.ServeHTTP(rec, req)
	return rec.status, rec.header, rec.buf.Bytes()
}

// recorder is a minimal http.ResponseWriter that keeps the response in memory.
type recorder struct {
	header http.Header
	status int
	wrote  bool
	buf    bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }
func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.status, r.wrote = code, true
	}
}
func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.buf.Write(b)
}

// parseRange reads ?range=24h|7d|today|yesterday|... or ?from=&to= (unix seconds or YYYY-MM-DD).
func parseRange(r *http.Request) (time.Time, time.Time, error) {
	q := r.URL.Query()
	now := clockNow()
	if fs, ts := q.Get("from"), q.Get("to"); fs != "" {
		from, err := parseWhen(fs, false)
		if err != nil {
			return now, now, err
		}
		to := now
		if ts != "" {
			if to, err = parseWhen(ts, true); err != nil {
				return now, now, err
			}
		}
		if !to.After(from) {
			return now, now, fmt.Errorf("the end must be after the start")
		}
		return from, to, nil
	}
	switch rg := q.Get("range"); rg {
	case "", "24h":
		return now.Add(-24 * time.Hour), now, nil
	case "1h":
		return now.Add(-time.Hour), now, nil
	case "6h":
		return now.Add(-6 * time.Hour), now, nil
	case "today":
		return startOfDay(now), now, nil
	case "yesterday":
		s := startOfDay(now)
		return s.AddDate(0, 0, -1), s, nil
	default:
		if strings.HasSuffix(rg, "d") {
			n, err := strconv.Atoi(strings.TrimSuffix(rg, "d"))
			if err == nil && n > 0 && n <= 3660 {
				return startOfDay(now).AddDate(0, 0, -(n - 1)), now, nil
			}
		}
		return now, now, fmt.Errorf("unknown range %q", rg)
	}
}

func parseWhen(s string, end bool) (time.Time, error) {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(n, 0), nil
	}
	if t, err := time.ParseInLocation(dayFormat, s, time.Local); err == nil {
		if end {
			return t.AddDate(0, 0, 1), nil
		}
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("can't read the time %q (use YYYY-MM-DD or unix seconds)", s)
}

func exportName(what string, from, to time.Time) string {
	f, t := from.Format(dayFormat), to.Add(-time.Second).Format(dayFormat)
	if f == t {
		return "droptrace-" + what + "-" + f
	}
	return "droptrace-" + what + "-" + f + "-to-" + t
}

// logMatcher filters log entries by kind and free text.
func logMatcher(kind, q string) func(string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	var kinds []string
	switch kind {
	case "", "all":
	case "events":
		kinds = []string{"***", "VERDICT", "TARGET ", "GATEWAY", "DEGRADED", "RESTORED", "ENDED", "PUBLIC IP", "ROUTE", "CGNAT", "MONITOR", "CLEANUP", "WARNING", "DNS FAIL", "TCP FAIL", "FAILING", "ADAPTER", "WIFI", "SYSTEM SLEEP", "SYSTEM RESUMED"}
	case "dropouts":
		kinds = []string{"DROPOUT", "CONNECTION RESTORED", "IPV6 RESTORED", "VERDICT"}
	case "missed":
		kinds = []string{"MISSED", "TARGET DOWN", "TARGET UP"}
	case "summary":
		kinds = []string{"SUMMARY"}
	case "traceroute":
		kinds = []string{"TRACEROUTE"}
	case "dns":
		kinds = []string{"DNS"}
	case "tcp":
		kinds = []string{"TCP"}
	case "adapter":
		kinds = []string{"ADAPTER", "WIFI", "SYSTEM SLEEP", "SYSTEM RESUMED"}
	default:
		kinds = []string{strings.ToUpper(kind)}
	}
	return func(text string) bool {
		if len(kinds) > 0 {
			body := text
			if len(body) > 28 {
				body = body[28:]
			}
			hit := false
			for _, k := range kinds {
				if strings.Contains(body, k) {
					hit = true
					break
				}
			}
			if !hit {
				return false
			}
		}
		return q == "" || strings.Contains(strings.ToLower(text), q)
	}
}

// trayStatus is the monitored profile's live status and settings, for the
// tray icon and notifications, whichever profile the window is showing.
func (a *app) trayStatus() (*StatusSnapshot, *Config) {
	a.mu.Lock()
	viewing := !a.fixed && a.view != ""
	mon := a.mon
	a.mu.Unlock()
	if !viewing {
		s, _ := a.live()
		cfg, _ := a.config()
		return s, cfg
	}
	path := profileConfigPath(activeProfile())
	if mon != nil && mon.cfg.Path == path {
		s := mon.Snapshot()
		s.Service = "running"
		return &s, mon.cfg
	}
	cfg, _, _ := LoadConfig(path)
	if cfg == nil {
		cfg, _ = buildConfig(nil, true)
	}
	s, fresh := readStatus(cfg.LogDir)
	if s == nil {
		s = &StatusSnapshot{Stale: true, NoAccess: logsLocked(cfg.LogDir)}
	} else if !fresh {
		s.Stale = true
	}
	return s, cfg
}

// openableFolder says whether the window may open a folder for the person:
// only DropTrace's own (a log folder, the logs' root, the data folder), never
// a network path. The window's page could be tricked into asking for others
// if it ever had a bug, and opening a \\server\share sends the person's
// Windows login to that server.
func openableFolder(p string, cfg *Config) bool {
	if p == "" || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return false
	}
	clean := filepath.Clean(p)
	ok := []string{logRoot(), dataDir()}
	if cfg != nil {
		ok = append(ok, cfg.LogDir)
	}
	for _, name := range listProfiles() {
		ok = append(ok, profileLogDir(name))
	}
	for _, d := range ok {
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		if clean == d || (runtime.GOOS == "windows" && strings.EqualFold(clean, d)) {
			return true
		}
	}
	return false
}
