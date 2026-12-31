// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// One dashboard, three ways to see it. This handler serves the page and its
// API (status, report, logs, exports, settings) and every edition uses it:
//   - the server edition serves it over HTTP, read-only, with live data
//     straight from the running monitor (server.go)
//   - the Windows desktop app passes each request from its WebView2 window to
//     this handler inside its own process (window/webview_windows.go)
//   - the Linux desktop app does the same from its WebKitGTK window (window/gui_linux.go)
// The desktop apps listen on nothing: they read the log folder and the status
// file the service keeps up to date.

//go:embed index.html *.css *.js
var webFiles embed.FS

// PreviewService stands in for the service's state in the test preview.
var PreviewService string

type App struct {
	cfgPath string // the droptrace.conf being shown
	Fixed   bool   `json:"-"` // cfgPath stays put; otherwise it follows the profiles (desktop apps)
	view    string // the profile picked in the window; "" follows the active one

	Mu     sync.Mutex `json:"-"`
	cfg    *config.Config
	cfgErr error
	cfgMod time.Time
	store  *logstore.Store
	cache  map[string]cachedReport

	Native http.Handler `json:"-"` // things only the desktop app can do: dialogs, elevation, service control

	measureJob job // Re-measure in the app

	// The speed test: run by the service (or this app's own monitor in user
	// mode), never by the window itself (#36).
	RequestsDir string    `json:"-"` // where the service takes requests (config.RequestsDir)
	speedFollow string    // the test this window is showing: its request, or one seen running
	speedAsked  time.Time // when this window asked, until the service takes it up

	mon         *engine.Monitor // the running monitor, when this process runs it (the service, or the app in user mode)
	ReadOnly    bool            `json:"-"` // the server's web page: no Settings page unless webSave.On
	hideService bool            // leave report.conf's details out (a web page with no login)
	webLogin    bool            // the web page asks for WEB_USER and a password
	webSave     WebSaveState    // the web page may save settings and profiles (#80)
	diagWhy     string          // why the web page can't change Diagnostics entries, or "" (#100)
	mfa         *mfa            // the web page's two-step sign-in, nil when it's off (#109)

	importFile string // the export picked for Import… (#32)

	// UpdateReady says the desktop app can install the newer release now
	// (its Install update would run): the banner then has the button (#81).
	UpdateReady func() bool `json:"-"`

	Viewer *analyser.ViewerSource `json:"-"` // the Viewer: a file's logs, not this machine's (analyser/viewer.go)

	viewerOnce sync.Once
	viewerNow  analyser.LiveState // the Viewer's logs as they end
}

type cachedReport struct {
	until time.Time
	rep   *analyser.Report
}

// monitor is the monitor running in this process, if any. The desktop app in
// user mode starts and restarts its own, so it's read under the lock.
// It's only given when the window shows the profile it's monitoring.
func (a *App) monitor() *engine.Monitor {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return a.monLocked()
}

func (a *App) monLocked() *engine.Monitor {
	if a.mon != nil && (a.Fixed || a.mon.Cfg.Path == a.pathLocked()) {
		return a.mon
	}
	return nil
}

// SetMonitor swaps the monitor (nil when it stops), and with it the settings
// shown, which are the ones it's actually using.
func (a *App) SetMonitor(m *engine.Monitor) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.mon, a.cfg, a.cache = m, nil, map[string]cachedReport{}
	if a.monLocked() != nil {
		a.cfg, a.store = m.Cfg, m.Store
	}
}

func NewApp(cfgPath string) *App {
	return &App{cfgPath: cfgPath, Fixed: true, cache: map[string]cachedReport{}, RequestsDir: config.RequestsDir()}
}

// Path is the droptrace.conf the window shows: the profile picked in it, or
// else the active one. Switching clears what was read from the old one.
func (a *App) Path() string {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return a.pathLocked()
}

func (a *App) pathLocked() string {
	if a.Fixed {
		return a.cfgPath
	}
	name := config.ActiveProfile()
	if a.view != "" {
		if p := config.FindProfile(config.ConfigRoot(), a.view); p != "" {
			name = p
		} else {
			a.view = "" // deleted or renamed elsewhere
		}
	}
	if p := config.ProfileConfigPath(name); p != a.cfgPath {
		a.cfgPath, a.cfg, a.cfgMod, a.cache = p, nil, time.Time{}, map[string]cachedReport{}
	}
	return a.cfgPath
}

// viewProfile picks the profile the window shows ("" for the active one).
func (a *App) viewProfile(name string) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.view = name
	a.pathLocked()
}

// Config returns the current settings, re-reading the file when it changes,
// so the window follows edits made by the Settings page, scripts or Notepad.
func (a *App) Config() (*config.Config, *logstore.Store) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if a.Viewer != nil {
		if a.store == nil {
			a.cfg, a.store, a.cache = a.Viewer.Cfg, &logstore.Store{Dir: a.Viewer.LogDir}, map[string]cachedReport{}
		}
		return a.cfg, a.store
	}
	path := a.pathLocked()
	// The newest change to any of the config files (events.conf and
	// report.conf count too).
	var mod time.Time
	for _, p := range config.ConfigPaths(path) {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(mod) {
			mod = fi.ModTime()
		}
	}
	if mon := a.monLocked(); mon != nil {
		// Serving the running monitor: show the settings it's actually using.
		if a.cfg == nil {
			a.cfg, a.store = mon.Cfg, mon.Store
		}
		return a.cfg, a.store
	}
	if a.cfg == nil || !mod.Equal(a.cfgMod) {
		cfg, _, err := config.LoadConfig(path)
		if cfg == nil {
			// Unreadable (LOGS_READABLE_BY=admins makes the profile's
			// settings root's): the defaults, but still this profile's, so
			// the page looks in its log folder and can tell why it's locked.
			cfg, _ = config.BuildConfig(nil, true)
			cfg.Path, cfg.Profile = path, config.ProfileOf(path)
			if cfg.Profile != "" && strings.TrimSpace(cfg.Raw["LOG_DIR"]) == "" {
				cfg.LogDir = config.ProfileLogDir(cfg.Profile)
			}
		}
		config.ApplyTimezone(cfg)
		a.cfg, a.cfgErr, a.cfgMod = cfg, err, mod
		a.store = &logstore.Store{Dir: cfg.LogDir} // read-only use: never opened for writing
		a.cache = map[string]cachedReport{}
	}
	return a.cfg, a.store
}

// live is the running monitor's own state (server), or else the service's
// status file (desktop apps).
func (a *App) live() (*engine.StatusSnapshot, analyser.LiveView) {
	if a.Viewer != nil {
		return a.viewerStatus(), nil
	}
	if mon := a.monitor(); mon != nil {
		s := mon.Snapshot()
		s.Service = "running"
		return &s, mon
	}
	cfg, _ := a.Config()
	s, fresh := engine.ReadStatus(cfg.LogDir)
	if s == nil {
		host, _ := os.Hostname()
		zone, _ := time.Now().Zone()
		s = &engine.StatusSnapshot{Version: about.Version, Host: host, Now: time.Now().Unix(), TZ: zone, Clock: -1, Stale: true, Settings: map[string]string{}, OS: runtime.GOOS}
		noAccess(s, cfg)
		return s, nil
	}
	if !fresh {
		s.Stale = true
		return s, nil
	}
	return s, engine.StatusLive{Snap: s}
}

func (a *App) Routes() http.Handler {
	mux := http.NewServeMux()
	static := http.FileServer(http.FS(webFiles))
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(rw, r)
			return
		}
		b, _ := webFiles.ReadFile("index.html")
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-cache")
		rw.Write(b)
	})
	mux.Handle("/static/", http.StripPrefix("/static/", static))
	mux.HandleFunc("/api/status", func(rw http.ResponseWriter, r *http.Request) {
		s, live := a.live()
		if a.Viewer != nil {
			// History only: nothing live, no service.
		} else if a.monitor() == nil { // a monitor in this process reports on itself; the desktop app asks the system
			s.Service = platform.ServiceStateText()
		}
		if PreviewService != "" {
			s.Service = PreviewService
		}
		s.WebPage = a.ReadOnly && a.Viewer == nil
		s.WebLogin = a.webLogin
		s.WebSettings, s.WebSettingsNo, s.WebPrint = a.webSave.On, a.webSave.Why, a.webSave.Print
		if !a.Fixed || (a.webSave.On && !a.webSave.Print && !config.CfgExplicit) {
			s.Profile, s.ActiveProfile, s.Profiles = config.ProfileOf(a.Path()), config.ActiveProfile(), config.ListProfiles()
			if s.Profile != s.ActiveProfile {
				s.Stale = true // not being monitored: its status file is history
				s.Service = "not monitored"
			}
		}
		if s.Stale {
			// Old live data would be misleading: keep who and where, drop the rest.
			s.Probes, s.Ongoing, s.DNS, s.TCP = nil, nil, nil, nil
			s.Internet = analyser.GroupLive{}
		}
		now := human.ClockNow()
		s.Day = now.In(time.Local).Format(human.DayFormat)
		s.Zones = zoneOffsets(time.Local, now)
		if rep := a.report(human.StartOfDay(now), now, 20*time.Second, live); rep != nil {
			s.Today = engine.DaySoFar{Dropouts: rep.Totals.Dropouts, DownSec: rep.Totals.DownSec, UptimePct: rep.Totals.UptimePct}
		}
		WriteJSON(rw, s)
	})
	mux.HandleFunc("/api/report", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		_, live := a.live()
		WriteJSON(rw, a.report(from, to, 15*time.Second, live))
	})
	mux.HandleFunc("/api/logs", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		_, store := a.Config()
		limit := 2000
		if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l <= 20000 {
			limit = l
		}
		match := analyser.LogMatcher(r.URL.Query().Get("kind"), r.URL.Query().Get("q"))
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
		WriteJSON(rw, out)
	})
	mux.HandleFunc("/export/report.pdf", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.Config()
		_, live := a.live()
		rep := a.forDownload(cfg, store, from, to, live)
		rw.Header().Set("Content-Type", "application/pdf")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+analyser.ExportName("report", from, to)+`.pdf"`)
		rw.Write(analyser.RenderPDF(rep)) // #nosec G705 -- a PDF sent as application/pdf, not HTML
	})
	mux.HandleFunc("/export/log.txt", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		_, store := a.Config()
		match := analyser.LogMatcher(r.URL.Query().Get("kind"), r.URL.Query().Get("q"))
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		ext := "log"
		if r.URL.Query().Get("format") == "txt" {
			ext = "txt"
		}
		rw.Header().Set("Content-Disposition", `attachment; filename="`+analyser.ExportName("log", from, to)+"."+ext+`"`)
		analyser.WriteLogText(rw, store, from, to, match)
	})
	mux.HandleFunc("/export/summary.txt", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.Config()
		_, live := a.live()
		rep := a.forDownload(cfg, store, from, to, live)
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+analyser.ExportName("summary", from, to)+`.txt"`)
		rw.Write([]byte(analyser.SummaryText(rep))) // #nosec G705 -- plain text, sent with nosniff, as a download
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
		cfg, store := a.Config()
		_, live := a.live()
		rep := a.forDownload(cfg, store, from, to, live)
		var buf bytes.Buffer
		if err := analyser.WriteCSV(&buf, table, rep, cfg, store); err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		rw.Header().Set("Content-Type", "text/csv; charset=utf-8")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+analyser.ExportName(table, from, to)+`.csv"`)
		rw.Write(buf.Bytes())
	})
	mux.HandleFunc("/export/logs.zip", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.Config()
		_, live := a.live()
		rep := a.forDownload(cfg, store, from, to, live)
		rw.Header().Set("Content-Type", "application/zip")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+analyser.ExportName("evidence", from, to)+`.zip"`)
		analyser.WriteZip(rw, cfg, store, rep)
	})
	mux.HandleFunc("/export/ai.zip", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.Config()
		_, live := a.live()
		rep := a.forDownload(cfg, store, from, to, live)
		rw.Header().Set("Content-Type", "application/zip")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+analyser.ExportName("ai", from, to)+`.zip"`)
		analyser.WriteAIExport(rw, cfg, store, rep)
	})
	mux.HandleFunc("/export/viewer.zip", func(rw http.ResponseWriter, r *http.Request) {
		from, to, err := parseRange(r)
		if err != nil {
			http.Error(rw, err.Error(), 400)
			return
		}
		cfg, store := a.Config()
		rw.Header().Set("Content-Type", "application/zip")
		rw.Header().Set("Content-Disposition", `attachment; filename="`+analyser.ExportName("viewer", from, to)+`.zip"`)
		analyser.WriteViewerExport(rw, cfg, store, from, to, a.hideService)
	})
	mux.HandleFunc("/api/diagnostics", a.diagnosticsList)
	mux.HandleFunc("/api/diagnostics/photo", a.diagnosticsPhoto)
	mux.HandleFunc("/api/diagnostics/compare", a.diagnosticsCompare)
	mux.HandleFunc("/api/speedtests", func(rw http.ResponseWriter, r *http.Request) {
		cfg, _ := a.Config()
		var list []*logstore.SpeedResult
		if a.Viewer != nil {
			list = a.Viewer.SpeedTests()
		} else {
			list = analyser.LoadSpeedTests(cfg.LogDir)
		}
		if list == nil {
			list = []*logstore.SpeedResult{}
		}
		WriteJSON(rw, list)
	})
	if a.Viewer != nil {
		a.viewerRoutes(mux)
		return mux
	}
	mux.HandleFunc("/app/update", a.updateBanner)
	if !a.ReadOnly || a.diagWhy == "" {
		mux.HandleFunc("/app/diagnostics", a.diagnosticsChange)
	}
	if a.ReadOnly {
		if a.webSave.On { // the service's web page, saving through the root helper (#80), or printing in Docker (#176)
			a.measureRoutes(mux)
			mux.HandleFunc("/app/settings", a.settingsGet)
			mux.HandleFunc("/app/settings/check", a.settingsCheck)
			mux.HandleFunc("/app/settings/rule", a.ruleCheck)
			mux.HandleFunc("/app/settings/ookla", a.ooklaRecheck)
			mux.Handle("/app/native/", a.Native)
		}
		return mux
	}
	a.jobRoutes(mux)
	a.measureRoutes(mux)
	mux.HandleFunc("/app/profile/view", a.profileView)
	mux.HandleFunc("/app/settings", a.settingsGet)
	mux.HandleFunc("/app/settings/check", a.settingsCheck)
	mux.HandleFunc("/app/settings/rule", a.ruleCheck)
	mux.HandleFunc("/app/settings/ookla", a.ooklaRecheck)
	if a.Native != nil {
		mux.Handle("/app/native/", a.Native)
	}
	return mux
}

// zonesFrom is the first day the page needs the time zone's offsets for:
// before any DropTrace log.
var zonesFrom = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// zoneOffsets lists loc's offsets from UTC in seconds, each with the unix time
// it started, from zonesFrom to a year after now. The page shows its times
// with them (#119).
func zoneOffsets(loc *time.Location, now time.Time) [][2]int64 {
	var out [][2]int64
	for t := zonesFrom.In(loc); ; {
		_, off := t.Zone()
		out = append(out, [2]int64{t.Unix(), int64(off)})
		_, end := t.ZoneBounds()
		if end.IsZero() || end.After(now.AddDate(1, 0, 0)) {
			return out
		}
		t = end
	}
}

func WriteJSON(rw http.ResponseWriter, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(rw).Encode(v)
}

// buildFor builds a report and applies the web page's privacy rule: no
// service details without a login. Every report the page serves (the
// dashboard's and every download) goes through here.
func (a *App) buildFor(cfg *config.Config, store *logstore.Store, from, to time.Time, live analyser.LiveView) *analyser.Report {
	rep := analyser.BuildReport(cfg, store, from, to, live)
	if a.hideService && rep != nil {
		rep.Service, rep.ServiceHidden, rep.Diagnostics = config.ServiceDetails{}, true, []analyser.DiagEntry{}
	}
	return rep
}

func (a *App) report(from, to time.Time, ttl time.Duration, live analyser.LiveView) *analyser.Report {
	cfg, store := a.Config()
	// A dropout starting or ending changes the key, so the tiles and the
	// banner's "today" don't show the time before it for up to 15 s (#76).
	key := fmt.Sprint(from.Unix(), "-", to.Unix()/15)
	if live != nil {
		for _, e := range live.OpenEvents(time.Now()) {
			if e.Type == "dropout" || e.Type == "ipv6" {
				key += " " + e.ID
			}
		}
	}
	a.Mu.Lock()
	a.dropOldReports()
	c, ok := a.cache[key]
	a.Mu.Unlock()
	if ok {
		return c.rep
	}
	rep := a.buildFor(cfg, store, from, to, live)
	a.Mu.Lock()
	a.cache[key] = cachedReport{time.Now().Add(ttl), rep}
	a.Mu.Unlock()
	time.AfterFunc(ttl+time.Second, func() {
		a.Mu.Lock()
		a.dropOldReports()
		a.Mu.Unlock()
	})
	return rep
}

// dropOldReports lets go of the reports kept past their time: a long
// period's can take more memory than a container has to spare (#141). a.Mu
// is held. time.Until, not time.Now: a timer calls this, and time.Now reads
// time.Local, which a test can be putting back just then.
func (a *App) dropOldReports() {
	for k, c := range a.cache {
		if time.Until(c.until) <= 0 {
			delete(a.cache, k)
		}
	}
}

// forDownload builds a report for a download, letting go of the ones kept for
// the page first, so two long ones aren't in memory at once (#141).
func (a *App) forDownload(cfg *config.Config, store *logstore.Store, from, to time.Time, live analyser.LiveView) *analyser.Report {
	a.Mu.Lock()
	clear(a.cache)
	a.Mu.Unlock()
	rep := a.buildFor(cfg, store, from, to, live)
	analyser.AddBeforeSince(cfg, store, rep, live) // none without a login: the entries are left out
	return rep
}

// DashTabs are the dashboard's tabs, the only values a start tab may take.
var DashTabs = map[string]bool{"overview": true, "details": true, "logs": true, "export": true, "settings": true}

// WithStartTab opens the bundled page on a tab. Anything that isn't one of
// the dashboard's tabs is ignored, and the value is JSON-encoded, so it can
// never become script.
func WithStartTab(page, tab string) string {
	if !DashTabs[tab] {
		return page
	}
	lit, _ := json.Marshal(tab)
	return strings.Replace(page, "<head>", "<head><script>window.NT_START_TAB="+string(lit)+"</script>", 1)
}

// BundledPage is the dashboard as one HTML document with the stylesheet and
// scripts inlined, for the window to show without fetching anything.
func BundledPage() string {
	html, _ := webFiles.ReadFile("index.html")
	css, _ := webFiles.ReadFile("app.css")
	page := string(html)
	page = strings.Replace(page, `<link rel="stylesheet" href="/static/app.css">`, "<style>\n"+string(css)+"\n</style>", 1)
	for _, js := range []string{"bridge.js", "app.js", "graphs.js", "setup.js", "settings.js", "profiles.js", "diagnostics.js"} {
		b, _ := webFiles.ReadFile(js)
		tag := `<script src="/static/` + js + `"></script>`
		// A literal </script> inside a script would end it early.
		page = strings.Replace(page, tag, "<script>\n"+strings.ReplaceAll(string(b), "</script", `<\/script`)+"\n</script>", 1)
	}
	return page
}

// ServeInProcess runs one request through the handler and returns the result,
// the way the window's bridge does. No network is involved.
func ServeInProcess(h http.Handler, method, path string, body []byte) (status int, header http.Header, out []byte) {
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

// parseRange reads ?range=24h|7d|today|yesterday|... or ?from=&to= (unix seconds,
// YYYY-MM-DD or YYYY-MM-DDTHH:MM in the logs' time zone: analyser.ParseWhen).
func parseRange(r *http.Request) (time.Time, time.Time, error) {
	q := r.URL.Query()
	now := human.ClockNow()
	if fs, ts := q.Get("from"), q.Get("to"); fs != "" {
		from, err := analyser.ParseWhen(fs, false)
		if err != nil {
			return now, now, err
		}
		to := now
		if ts != "" {
			if to, err = analyser.ParseWhen(ts, true); err != nil {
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
		return human.StartOfDay(now), now, nil
	case "yesterday":
		s := human.StartOfDay(now)
		return s.AddDate(0, 0, -1), s, nil
	default:
		if strings.HasSuffix(rg, "d") {
			n, err := strconv.Atoi(strings.TrimSuffix(rg, "d"))
			if err == nil && n > 0 && n <= 3660 {
				return human.StartOfDay(now).AddDate(0, 0, -(n - 1)), now, nil
			}
		}
		return now, now, fmt.Errorf("unknown range %q", rg)
	}
}

// noAccess says whether this account is refused the logs, and why (#77).
func noAccess(s *engine.StatusSnapshot, cfg *config.Config) {
	if s.NoAccess = engine.LogsLocked(cfg.LogDir); s.NoAccess {
		s.NoAccessWhy = engine.LogsLockedWhy(cfg)
		if u, err := user.Current(); err == nil {
			s.User = u.Username
		}
	}
}

// TrayStatus is the monitored profile's live status and settings, for the
// tray icon and notifications, whichever profile the window is showing.
func (a *App) TrayStatus() (*engine.StatusSnapshot, *config.Config) {
	a.Mu.Lock()
	viewing := !a.Fixed && a.view != ""
	mon := a.mon
	a.Mu.Unlock()
	if !viewing {
		s, _ := a.live()
		cfg, _ := a.Config()
		return s, cfg
	}
	path := config.ProfileConfigPath(config.ActiveProfile())
	if mon != nil && mon.Cfg.Path == path {
		s := mon.Snapshot()
		s.Service = "running"
		return &s, mon.Cfg
	}
	cfg, _, _ := config.LoadConfig(path)
	if cfg == nil {
		cfg, _ = config.BuildConfig(nil, true)
	}
	s, fresh := engine.ReadStatus(cfg.LogDir)
	if s == nil {
		s = &engine.StatusSnapshot{Stale: true}
		noAccess(s, cfg)
	} else if !fresh {
		s.Stale = true
	}
	return s, cfg
}

// OpenableFolder says whether the window may open a folder for the person:
// only DropTrace's own (a log folder, the logs' root, the data folder), never
// a network path. The window's page could be tricked into asking for others
// if it ever had a bug, and opening a \\server\share sends the person's
// Windows login to that server.
func OpenableFolder(p string, cfg *config.Config) bool {
	if p == "" || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return false
	}
	clean := filepath.Clean(p)
	ok := []string{config.LogRoot(), config.DataDir()}
	if cfg != nil {
		ok = append(ok, cfg.LogDir)
	}
	for _, name := range config.ListProfiles() {
		ok = append(ok, config.ProfileLogDir(name))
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
