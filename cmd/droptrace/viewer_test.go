package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// keepZone puts time.Local back after a test (the Viewer sets it).
func keepZone(t *testing.T) {
	loc := time.Local
	t.Cleanup(func() { time.Local = loc })
}

// viewerTestData makes a profile-less config with a day of data: a dropout,
// minutes, a baseline, a speed test and service details.
func viewerTestData(t *testing.T) (*Config, *Store, time.Time) {
	t.Helper()
	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	os.MkdirAll(logDir, 0o755)
	cfgPath := filepath.Join(dir, "droptrace.conf")
	if err := saveConfigSet(cfgPath, map[string]string{"TARGETS": "8.8.8.8 Google, 1.1.1.1 Cloudflare", "LOG_DIR": logDir,
		"ISP_NAME": "Test ISP", "CUSTOMER_NAME": "Paul", "WEBHOOK_URL": "https://ntfy.sh/secret-topic", "WEB_USER": "admin", "WEB_PASSWORD": "a long test password"}, true); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := NewStore(cfg.LogDir)
	now := time.Now().Truncate(time.Minute)
	for i := 30; i > 0; i-- {
		at := now.Add(-time.Duration(i) * time.Minute)
		store.Data(at, Rec{K: "m", U: at.Unix(), I: &Stat{Sent: 60, Recv: 59, Avg: 12, Min: 10, Max: 20, Jit: 1}, P: map[string]Stat{"t:8.8.8.8": {Name: "Google", Sent: 60, Recv: 59, Avg: 12}}})
	}
	store.Data(now, Rec{K: "e", U: now.Unix(), Type: "dropout", ID: "d1", Start: now.Unix() - 600, End: now.Unix() - 558, Dur: 42,
		Layer: "line", Verdict: "the pings stopped between your router and the ISP", Evidence: "hop 2 answered 0 of 8 pings"})
	store.Log(now.Add(-time.Hour), startedLine(cfg, "app"))
	store.Close()
	saveBaseline(cfg.LogDir, &Baseline{Measured: now.Unix() - 86400, Connection: "wired"})
	return cfg, store, now
}

func writeTestZip(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, _ := zw.Create(name)
		io.WriteString(w, body)
	}
	zw.Close()
	f.Close()
	return p
}

func TestViewerExportRoundTrip(t *testing.T) {
	keepZone(t)
	cfg, store, now := viewerTestData(t)
	from, to := startOfDay(now).AddDate(0, 0, -1), now.Add(time.Minute)
	orig := buildReport(cfg, store, from, to, nil)

	out := filepath.Join(t.TempDir(), "viewer.zip")
	if err := writeOutput(out, func(w io.Writer) error { return writeViewerExport(w, cfg, store, from, to, false) }); err != nil {
		t.Fatal(err)
	}
	// No secrets or login in it.
	b, _ := os.ReadFile(out)
	zr, _ := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	for _, f := range zr.File {
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		for _, bad := range []string{"secret-topic", "WEB_USER=\"admin\"", "LOG_DIR=\"/"} {
			if bytes.Contains(body, []byte(bad)) {
				t.Errorf("%s holds %s", f.Name, bad)
			}
		}
	}

	src, err := openViewerSource(out)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.info.Kind != "Viewer export" || src.info.Depth != "full" || len(src.info.Problems) > 0 || src.info.Checked < 4 {
		t.Fatalf("info: %+v", src.info)
	}
	rep := buildReport(src.cfg, &Store{dir: src.logDir}, from, to, nil)
	if rep.Totals.Dropouts != orig.Totals.Dropouts || rep.Totals.DownSec != orig.Totals.DownSec || rep.Totals.UptimePct != orig.Totals.UptimePct {
		t.Errorf("totals differ: %+v vs %+v", rep.Totals, orig.Totals)
	}
	host, _ := os.Hostname()
	if rep.Host != host || rep.Service.ISP != "Test ISP" || rep.Baseline == nil || strings.Join(rep.Targets, ",") != strings.Join(orig.Targets, ",") {
		t.Errorf("report: host %q service %+v baseline %v targets %v", rep.Host, rep.Service, rep.Baseline, rep.Targets)
	}
	if rep.Method.Partial {
		t.Error("an export with its settings isn't partial")
	}
	// The Viewer can make every export again, its own included.
	if !bytes.HasPrefix(renderPDF(rep), []byte("%PDF")) {
		t.Error("no PDF")
	}
	var again bytes.Buffer
	if err := writeViewerExport(&again, src.cfg, &Store{dir: src.logDir}, from, to, false); err != nil || again.Len() < 200 {
		t.Errorf("re-export: %v", err)
	}

	// A file changed afterwards is reported.
	zf, _ := os.Open(out)
	defer zf.Close()
	files := map[string]string{}
	zr2, _ := zip.NewReader(zf, int64(len(b)))
	for _, f := range zr2.File {
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		if strings.HasSuffix(f.Name, ".jsonl") {
			body = append(body, []byte("{}\n")...)
		}
		files[f.Name] = string(body)
	}
	src2, err := openViewerSource(writeTestZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	defer src2.Close()
	if len(src2.info.Problems) != 1 || !strings.Contains(src2.info.Problems[0], "changed") {
		t.Errorf("tampering not reported: %v", src2.info.Problems)
	}
}

func TestViewerHidesServiceWithoutLogin(t *testing.T) {
	cfg, store, now := viewerTestData(t)
	var b bytes.Buffer
	writeViewerExport(&b, cfg, store, now.Add(-time.Hour), now, true)
	if bytes.Contains(b.Bytes(), []byte("Test ISP")) {
		t.Error("service details in an export from the web page without a login")
	}
}

func TestViewerEvidenceZip(t *testing.T) {
	keepZone(t)
	cfg, store, now := viewerTestData(t)
	from, to := now.Add(-2*time.Hour), now.Add(time.Minute)
	rep := buildReport(cfg, store, from, to, nil)
	out := filepath.Join(t.TempDir(), "evidence.zip")
	writeOutput(out, func(w io.Writer) error { return writeZip(w, cfg, store, rep) })
	src, err := openViewerSource(out)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.info.Kind != "evidence ZIP" || !src.cfg.Origin.Partial {
		t.Fatalf("info %+v partial %v", src.info, src.cfg.Origin.Partial)
	}
	got := buildReport(src.cfg, &Store{dir: src.logDir}, from, to, nil)
	if got.Totals.Dropouts != 1 || got.Service.ISP != "Test ISP" || got.Host != rep.Host {
		t.Errorf("dropouts %d service %+v host %q", got.Totals.Dropouts, got.Service, got.Host)
	}
	// The targets and timing come from the MONITOR STARTED line; the rest is blank.
	if len(got.Targets) != 2 {
		t.Errorf("targets %v", got.Targets)
	}
	if !got.Method.Partial || got.Method.DNSEvery != 0 || got.Method.Gateway != "" {
		t.Errorf("method %+v", got.Method)
	}
	if !bytes.Contains(renderPDF(got), []byte("not recorded in these logs")) {
		t.Error("the PDF doesn't say what wasn't recorded")
	}
}

const scriptsDay = `[2026-12-04 10:00:00 +1100] MONITOR STARTED (DropTrace v0.2.0, scripts, log format 2; targets 8.8.8.8 (Google); ping every 1s, timeout 1s; traceroute every 300s, 20 hops max; dropout after 3 missed in a row)
[2026-12-04 10:00:01 +1100] TRACEROUTE (startup) to 8.8.8.8, 20 hops max: reached the target
     1  192.168.1.1      0.4 ms
     2  *
     3  8.8.8.8          11.9 ms
[2026-12-04 10:01:00 +1100] SUMMARY 10:00 8.8.8.8 (Google) - sent 59, replies 59, lost 0 (0.0%), rtt min/avg/max 10.1/12.4/20.0 ms, jitter 1.2 ms
[2026-12-04 10:01:10 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:11 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:12 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:12 +1100] *** DROPOUT DETECTED *** (first missed ping at 10:01:09)
[2026-12-04 10:01:13 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:20 +1100] *** CONNECTION RESTORED *** (down for 11s)
[2026-12-04 10:02:00 +1100] SUMMARY 10:01 8.8.8.8 (Google) - sent 60, replies 56, lost 4 (6.7%), rtt min/avg/max 10.0/12.0/30.0 ms, jitter 2.0 ms
[2026-12-04 23:59:58 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 23:59:59 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-05 00:00:00 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-05 00:00:00 +1100] *** DROPOUT DETECTED *** (first missed ping at 23:59:57)
[2026-12-05 00:00:00 +1100] SUMMARY 23:59 8.8.8.8 (Google) - sent 60, replies 57, lost 3 (5.0%), rtt min/avg/max 10.0/12.0/30.0 ms, jitter 2.0 ms
`

const scriptsDay2 = `[2026-12-05 00:00:30 +1100] *** CONNECTION RESTORED *** (down for 33s)
[2026-12-05 00:01:00 +1100] SUMMARY 00:00 8.8.8.8 (Google) - sent 60, replies 30, lost 30 (50.0%), rtt min/avg/max 10.0/12.0/30.0 ms, jitter 2.0 ms
[2026-12-05 00:05:00 +1100] MONITOR STOPPED (ran for 14h 5m)
`

func TestViewerScriptsLogs(t *testing.T) {
	keepZone(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "droptrace-2026-12-04.log"), []byte(scriptsDay), 0o644)
	os.WriteFile(filepath.Join(dir, "droptrace-2026-12-05.log"), []byte(scriptsDay2), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o644)
	src, err := openViewerSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.info.Depth != "basic" || src.info.Edition != "scripts" || src.info.Days != 2 {
		t.Fatalf("info %+v", src.info)
	}
	if _, off := time.Now().In(time.Local).Zone(); off != 11*3600 {
		t.Errorf("zone offset %d", off)
	}
	from := time.Date(2026, 12, 4, 0, 0, 0, 0, time.Local)
	rep := buildReport(src.cfg, &Store{dir: src.logDir}, from, from.AddDate(0, 0, 2), nil)
	if rep.Totals.Dropouts != 2 {
		t.Fatalf("dropouts %d", rep.Totals.Dropouts)
	}
	if rep.Totals.DownSec < 11+33-2 || rep.Totals.DownSec > 11+33+2 {
		t.Errorf("down %v s", rep.Totals.DownSec)
	}
	if len(rep.Targets) != 1 || rep.Method.DropAfter != 3 || rep.Method.PingTimeout != 1 {
		t.Errorf("targets %v method %+v", rep.Targets, rep.Method)
	}
	if len(rep.Traces) != 1 || len(rep.Traces[0].Hops) != 3 || !rep.Traces[0].Hops[2].Reached || rep.Traces[0].Hops[1].IP != "" {
		t.Errorf("traces %+v", rep.Traces)
	}
	for _, e := range rep.Events {
		if e.Type == "dropout" && (e.Layer != "unknown" || e.Verdict != scriptsVerdict) {
			t.Errorf("dropout %+v", e)
		}
	}
	// Exported again, it's still the scripts' logs from that machine, without
	// the minute data the Viewer made.
	var again bytes.Buffer
	if err := writeViewerExport(&again, src.cfg, &Store{dir: src.logDir}, from, from.AddDate(0, 0, 2), false); err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(again.Bytes()), int64(again.Len()))
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if f.Name == viewerManifest {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			if !bytes.Contains(b, []byte(`"edition": "scripts"`)) || !bytes.Contains(b, []byte(`"version": "v0.2.0"`)) {
				t.Errorf("manifest: %s", b)
			}
		}
	}
	if list := strings.Join(names, " "); strings.Contains(list, ".jsonl") || strings.Contains(list, "config/droptrace.conf") {
		t.Errorf("the re-export should only hold the recorded logs: %s", list)
	}
	// Pings lost inside a dropout aren't counted as loss (they're downtime).
	mins, _ := (&Store{dir: src.logDir}).ReadRecs(from, from.AddDate(0, 0, 1), false)
	for _, m := range mins {
		if time.Unix(m.U, 0).Format("15:04") == "10:01" && (m.I == nil || m.I.Sent != 56 || m.Down < 10) {
			t.Errorf("10:01: %+v down %d", m.I, m.Down)
		}
	}
}

func TestViewerUnpackIsSafe(t *testing.T) {
	keepZone(t)
	day := "[2026-12-04 10:00:00 +1100] MONITOR STARTED (DropTrace v0.2.0, scripts, log format 2; targets 8.8.8.8; ping every 1s, timeout 1s; traceroute every 300s, 20 hops max; dropout after 3 missed in a row)\n"
	p := writeTestZip(t, map[string]string{
		"../../droptrace-2026-12-04.log": day,
		"x/../../evil.sh":                "rm -rf /",
		"logs/baseline.json":             "{}",
	})
	src, err := openViewerSource(p)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var found []string
	filepath.Walk(src.dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			rel, _ := filepath.Rel(src.dir, p)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	want := "logs/baseline.json logs/droptrace-2026-12-04.jsonl logs/droptrace-2026-12-04.log"
	if strings.Join(found, " ") != want {
		t.Errorf("unpacked %v", found)
	}
	// Too big, and not DropTrace at all.
	old := viewerMaxFile
	viewerMaxFile = 10
	_, err = openViewerSource(p)
	viewerMaxFile = old
	if err == nil || !strings.Contains(err.Error(), "too big") {
		t.Errorf("size limit: %v", err)
	}
	if _, err := openViewerSource(writeTestZip(t, map[string]string{"photo.jpg": "x"})); err == nil {
		t.Error("a ZIP without logs opened")
	}
	if _, err := openViewerSource(writeTestZip(t, map[string]string{viewerManifest: `{"kind":"droptrace-viewer-export","format":99,"version":"v9"}`, "logs/droptrace-2026-12-04.log": day})); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("newer format: %v", err)
	}
}

func TestParseStartedLine(t *testing.T) {
	s := parseStartedLine("[2026-12-04 10:15:02 +1100] MONITOR STARTED (DropTrace v1.0.0, app, log format 2; targets 8.8.8.8 (Google), 2606:4700:4700::1111 (Cloud, flare), 9.9.9.9; ping every 0.5s, timeout 2s; traceroute every 300s, 20 hops max; dropout after 2 missed in a row)")
	want := map[string]string{"TARGETS": "8.8.8.8 Google, 9.9.9.9", "PING_EVERY": "0.5", "PING_TIMEOUT": "2", "TRACE_EVERY": "300", "TRACE_MAX_HOPS": "20",
		"EVENT_DROPOUT": "high | all targets | 2 lost in a row"}
	for k, v := range want {
		if s.vals[k] != v {
			t.Errorf("%s = %q, want %q", k, s.vals[k], v)
		}
	}
	if _, ok := s.vals["TARGETS6"]; ok {
		t.Error("a label with a comma made it into the settings") // skipped: TARGETS can't hold it
	}
	if s.version != "v1.0.0" || s.edition != "app" {
		t.Errorf("version %q edition %q", s.version, s.edition)
	}
}

func TestViewerGuard(t *testing.T) {
	var last atomic.Int64
	ok := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte("page")) })
	h := viewerGuard(ok, "127.0.0.1:5000", "k123", &last)
	do := func(method, target, host, cookie, ctype string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		r.Host = host
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: viewerCookie, Value: cookie})
		}
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		return rw
	}
	if c := do("GET", "/", "evil.example:5000", "k123", "").Code; c != 403 {
		t.Errorf("other host: %d", c)
	}
	if c := do("GET", "/api/status", "127.0.0.1:5000", "", "").Code; c != 403 {
		t.Errorf("no cookie: %d", c)
	}
	if c := do("GET", "/?key=wrong", "127.0.0.1:5000", "", "").Code; c != 403 {
		t.Errorf("wrong key: %d", c)
	}
	rw := do("GET", "/?key=k123", "127.0.0.1:5000", "", "")
	if rw.Code != 303 || !strings.Contains(rw.Header().Get("Set-Cookie"), "HttpOnly") || !strings.Contains(rw.Header().Get("Set-Cookie"), "SameSite=Strict") {
		t.Errorf("key: %d %v", rw.Code, rw.Header())
	}
	if c := do("GET", "/api/status", "127.0.0.1:5000", "k123", "").Code; c != 200 {
		t.Errorf("with the cookie: %d", c)
	}
	if c := do("POST", "/viewer/open", "127.0.0.1:5000", "k123", "text/plain").Code; c != 405 {
		t.Errorf("form POST: %d", c)
	}
	if c := do("POST", "/viewer/open", "127.0.0.1:5000", "k123", "application/json").Code; c != 200 {
		t.Errorf("JSON POST: %d", c)
	}
	if c := do("POST", "/export/logs.zip", "127.0.0.1:5000", "k123", "application/json").Code; c != 405 {
		t.Errorf("other POST: %d", c)
	}
}

func TestViewerPageStatus(t *testing.T) {
	keepZone(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "droptrace-2026-12-04.log"), []byte(scriptsDay), 0o644)
	src, err := openViewerSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	old := clockNow
	clockNow = func() time.Time { return src.asAt }
	defer func() { clockNow = old }()
	a := &app{fixed: true, readOnly: true, viewer: src}
	h := a.routes()
	status, _, body := serveInProcess(h, "GET", "/api/status", nil)
	if status != 200 || !bytes.Contains(body, []byte(`"viewer":{`)) || bytes.Contains(body, []byte(`"web_page":true`)) {
		t.Errorf("status %d %s", status, body)
	}
	// "24h" is the 24 hours up to the end of the logs, not up to now.
	status, _, body = serveInProcess(h, "GET", "/api/report?range=24h", nil)
	if status != 200 || !bytes.Contains(body, []byte(`"dropouts":2`)) {
		t.Errorf("report %d %.300s", status, body)
	}
	for _, p := range []string{"/app/settings", "/app/native/service"} {
		if status, _, _ := serveInProcess(h, "GET", p, nil); status != 404 {
			t.Errorf("%s: %d", p, status)
		}
	}
}

func FuzzScriptsLog(f *testing.F) {
	f.Add(scriptsDay)
	f.Add(scriptsDay2)
	f.Fuzz(func(t *testing.T, text string) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "droptrace-2026-12-04.log"), []byte(text), 0o600)
		rebuildDaysData(dir, []string{"2026-12-04"})
		parseStartedLine(text)
	})
}

// The PowerShell engine's ZIPs (Compress-Archive on Windows PowerShell 5.1)
// name entries with backslashes.
func TestViewerBackslashZip(t *testing.T) {
	keepZone(t)
	sum := sha256.Sum256([]byte(scriptsDay2))
	man := `{"kind":"droptrace-viewer-export","format":1,"version":"v0.2.0","edition":"scripts","made":1796400000,"from":0,"to":1796400000,"host":"PC1","utc_offset":39600,
"files":[{"name":"logs/droptrace-2026-12-05.log","size":` + strconv.Itoa(len(scriptsDay2)) + `,"sha256":"` + hex.EncodeToString(sum[:]) + `"}]}`
	src, err := openViewerSource(writeTestZip(t, map[string]string{viewerManifest: man, `logs\droptrace-2026-12-05.log`: scriptsDay2}))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.info.Checked != 1 || len(src.info.Problems) != 0 || src.info.Host != "PC1" {
		t.Errorf("info %+v", src.info)
	}
}

// The bash engine's collect --viewer opens in the Viewer.
func TestScriptsViewerExportOpens(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	keepZone(t)
	logs := t.TempDir()
	today := time.Now().Format(dayFormat)
	os.WriteFile(filepath.Join(logs, "droptrace-"+today+".log"), []byte(strings.ReplaceAll(scriptsDay, "2026-12-04", today)), 0o644)
	out := filepath.Join(t.TempDir(), "v.tar.gz")
	cmd := exec.Command("bash", "../../scripts/engine/droptrace.sh", "collect", "--viewer", "--days", "1", "--out", out)
	cmd.Env = append(os.Environ(), "DT_LOG_DIR="+logs, "HOME="+t.TempDir())
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	src, err := openViewerSource(out)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.info.Kind != "Viewer export" || src.info.Edition != "scripts" || src.info.Checked != 1 || len(src.info.Problems) > 0 {
		t.Errorf("info %+v", src.info)
	}
}
