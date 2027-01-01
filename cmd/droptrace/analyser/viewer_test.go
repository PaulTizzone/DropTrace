// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// keepZone puts time.Local back after a test (the Viewer sets it).
func keepZone(t *testing.T) {
	loc := time.Local
	t.Cleanup(func() { time.Local = loc })
}

// viewerTestData makes a profile-less config with a raw log holding a
// dropout, a baseline and service details.
func viewerTestData(t *testing.T) (*config.Config, *logstore.Store, time.Time) {
	t.Helper()
	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	os.MkdirAll(logDir, 0o755)
	cfgPath := filepath.Join(dir, "droptrace.conf")
	if err := config.SaveConfigSet(cfgPath, map[string]string{"TARGETS": "8.8.8.8 Google, 1.1.1.1 Cloudflare", "LOG_DIR": logDir,
		"ISP_NAME": "Test ISP", "CUSTOMER_NAME": "Paul", "ALERT_1_URL": "https://ntfy.sh/secret-topic", "WEB_USER": "admin", "WEB_PASSWORD": "a long test password"}, true); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Minute)
	writeDropout(t, cfg, now)
	store := &logstore.Store{Dir: cfg.LogDir}
	SaveBaseline(cfg.LogDir, &Baseline{Measured: now.Unix() - 86400, Connection: "wired"})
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
	from, to := human.StartOfDay(now).AddDate(0, 0, -1), now.Add(time.Minute)
	orig := BuildReport(cfg, store, from, to, nil)

	out := filepath.Join(t.TempDir(), "viewer.zip")
	if err := human.WriteOutput(out, func(w io.Writer) error { return WriteViewerExport(w, cfg, store, from, to, false) }); err != nil {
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

	src, err := OpenViewerSource(out)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.Info.Kind != "Viewer export" || len(src.Info.Problems) > 0 || src.Info.Checked < 4 {
		t.Fatalf("info: %+v", src.Info)
	}
	rep := BuildReport(src.Cfg, &logstore.Store{Dir: src.LogDir}, from, to, nil)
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
	// The report names the computer that monitored, not the Viewer's: its
	// link isn't known here, and its version is the one that recorded.
	src.Cfg.Origin.Version = "v0.0.1-other"
	bl := *rep.Baseline
	bl.Connection = ""
	if m := reportMethod(src.Cfg, []BaselineUse{{Baseline: &bl}}, nil); m.Connection != "" {
		t.Errorf("the Viewer gave its own link: %q", m.Connection)
	}
	if v := BuildReport(src.Cfg, &logstore.Store{Dir: src.LogDir}, from, to, nil).Version; v != "v0.0.1-other" {
		t.Errorf("version %q isn't the one that recorded the logs", v)
	}
	// The Viewer can make every export again, its own included.
	if !bytes.HasPrefix(RenderPDF(rep), []byte("%PDF")) {
		t.Error("no PDF")
	}
	var again bytes.Buffer
	if err := WriteViewerExport(&again, src.Cfg, &logstore.Store{Dir: src.LogDir}, from, to, false); err != nil || again.Len() < 200 {
		t.Errorf("re-export: %v", err)
	}

	// A file changed afterwards is reported.
	zf, _ := os.Open(out)
	defer zf.Close()
	files := map[string]string{}
	zr2, _ := zip.NewReader(zf, int64(len(b)))
	changed := false // one file: just after midnight the data covers two days
	for _, f := range zr2.File {
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		if strings.HasSuffix(f.Name, logstore.RawExt) && !changed {
			body, changed = append(body, []byte("x\n")...), true
		}
		files[f.Name] = string(body)
	}
	src2, err := OpenViewerSource(writeTestZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	defer src2.Close()
	if len(src2.Info.Problems) != 1 || !strings.Contains(src2.Info.Problems[0], "changed") {
		t.Errorf("tampering not reported: %v", src2.Info.Problems)
	}
}

func TestViewerHidesServiceWithoutLogin(t *testing.T) {
	cfg, store, now := viewerTestData(t)
	var b bytes.Buffer
	WriteViewerExport(&b, cfg, store, now.Add(-time.Hour), now, true)
	if bytes.Contains(b.Bytes(), []byte("Test ISP")) {
		t.Error("service details in an export from the web page without a login")
	}
}

func TestViewerEvidenceZip(t *testing.T) {
	keepZone(t)
	cfg, store, now := viewerTestData(t)
	from, to := now.Add(-2*time.Hour), now.Add(time.Minute)
	rep := BuildReport(cfg, store, from, to, nil)
	out := filepath.Join(t.TempDir(), "evidence.zip")
	human.WriteOutput(out, func(w io.Writer) error { return WriteZip(w, cfg, store, rep) })
	src, err := OpenViewerSource(out)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.Info.Kind != "evidence ZIP" || !src.Cfg.Origin.Partial {
		t.Fatalf("info %+v partial %v", src.Info, src.Cfg.Origin.Partial)
	}
	got := BuildReport(src.Cfg, &logstore.Store{Dir: src.LogDir}, from, to, nil)
	if got.Totals.Dropouts != 1 || got.Service.ISP != "Test ISP" || got.Host != rep.Host {
		t.Errorf("dropouts %d service %+v host %q", got.Totals.Dropouts, got.Service, got.Host)
	}
	// The targets and timing come from the SETTINGS line; the rest is blank.
	if len(got.Targets) != 2 {
		t.Errorf("targets %v", got.Targets)
	}
	if !got.Method.Partial || got.Method.DNSEvery != 0 || got.Method.Gateway != "" {
		t.Errorf("method %+v", got.Method)
	}
	if !bytes.Contains(RenderPDF(got), []byte("not recorded in these logs")) {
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

// It reads log format 3 only, and says so for the scripts' format 2 or a
// newer one.
func TestViewerRefusesOtherFormats(t *testing.T) {
	keepZone(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "droptrace-2026-12-04.log")
	os.WriteFile(p, []byte(scriptsDay), 0o644)
	_, err := OpenViewerSource(dir)
	if err == nil || !strings.Contains(err.Error(), "log format 2 (DropTrace v0.2.0, scripts)") || !strings.Contains(err.Error(), "reads log format 3 only") || strings.Contains(err.Error(), "alpha") {
		t.Errorf("format 2: %v", err)
	}
	now := fmt.Sprintf("DROPTRACE log format %d;", config.LogFormat)
	os.WriteFile(p, []byte(strings.Replace(rawDay(t, "2026-12-04"), now, fmt.Sprintf("DROPTRACE log format %d;", config.LogFormat+1), 1)), 0o644)
	if _, err := OpenViewerSource(dir); err == nil || !strings.Contains(err.Error(), "newer DropTrace") {
		t.Errorf("a newer format: %v", err)
	}
}

func TestViewerUnpackIsSafe(t *testing.T) {
	keepZone(t)
	day := rawDay(t, "2026-12-04")
	p := writeTestZip(t, map[string]string{
		"../../droptrace-2026-12-04.log": day,
		"x/../../evil.sh":                "rm -rf /",
		"logs/baseline.json":             "{}",
	})
	src, err := OpenViewerSource(p)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var found []string
	filepath.Walk(src.Dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			rel, _ := filepath.Rel(src.Dir, p)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	want := "logs/baseline.json logs/droptrace-2026-12-04.log"
	if strings.Join(found, " ") != want {
		t.Errorf("unpacked %v", found)
	}
	// Too big, and not DropTrace at all.
	old := viewerMaxFile
	viewerMaxFile = 10
	_, err = OpenViewerSource(p)
	viewerMaxFile = old
	if err == nil || !strings.Contains(err.Error(), "too big") {
		t.Errorf("size limit: %v", err)
	}
	if _, err := OpenViewerSource(writeTestZip(t, map[string]string{"photo.jpg": "x"})); err == nil {
		t.Error("a ZIP without logs opened")
	}
	for _, f := range []string{"99", "0"} {
		man := `{"kind":"droptrace-viewer-export","format":` + f + `,"version":"v9"}`
		if _, err := OpenViewerSource(writeTestZip(t, map[string]string{viewerManifest: man, "logs/droptrace-2026-12-04.log": day})); err == nil || !strings.Contains(err.Error(), "Viewer export format "+f) {
			t.Errorf("format %s: %v", f, err)
		}
	}
}

// The PowerShell engine's ZIPs (Compress-Archive on Windows PowerShell 5.1)
// name entries with backslashes.
func TestViewerBackslashZip(t *testing.T) {
	keepZone(t)
	day := rawDay(t, "2026-12-05")
	sum := sha256.Sum256([]byte(day))
	man := `{"kind":"droptrace-viewer-export","format":1,"version":"v0.4.0","edition":"cli","made":1796400000,"from":0,"to":1796400000,"host":"PC1","utc_offset":39600,
"files":[{"name":"logs/droptrace-2026-12-05.log","size":` + strconv.Itoa(len(day)) + `,"sha256":"` + hex.EncodeToString(sum[:]) + `"}]}`
	src, err := OpenViewerSource(writeTestZip(t, map[string]string{viewerManifest: man, `logs\droptrace-2026-12-05.log`: day}))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.Info.Checked != 1 || len(src.Info.Problems) != 0 || src.Info.Host != "PC1" {
		t.Errorf("info %+v", src.Info)
	}
}

// The Viewer in the browser opens less: too many days, or too much unpacked,
// is refused with what to do instead (#164).
func TestLimitViewer(t *testing.T) {
	days, file, total := viewerMaxDays, viewerMaxFile, viewerMaxTotal
	defer func() { viewerMaxDays, viewerMaxFile, viewerMaxTotal, viewerBigger = days, file, total, "" }()
	day := "[2026-12-04 10:00:00 +1100] START DropTrace v9 (cli), log format 3\n"
	z := func(n int) string {
		files := map[string]string{}
		for i := range n {
			files["logs/droptrace-"+time.Date(2026, 10, 1+i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")+".log"] = day
		}
		return writeTestZip(t, files)
	}
	LimitViewer(31, 1<<20, "use the other one")
	src, err := OpenViewerSource(z(33)) // 31 days, a part day and the day before
	if err != nil {
		t.Fatalf("33 day files: %v", err)
	}
	src.Close()
	if _, err := OpenViewerSource(z(34)); err == nil || !strings.HasSuffix(err.Error(), "34 days of logs, and this Viewer opens up to 31: use the other one") {
		t.Errorf("34 day files: %v", err)
	}
	LimitViewer(31, 100, "use the other one")
	if _, err := OpenViewerSource(z(2)); err == nil || !strings.HasSuffix(err.Error(), "unpacked: use the other one") {
		t.Errorf("too much unpacked: %v", err)
	}
}

// A dropout still going when the logs end is timed up to then, not up to
// when the Viewer opens them (#169).
func TestViewerTimesOpenDropoutToTheEnd(t *testing.T) {
	keepZone(t)
	cfg, _, _ := viewerTestData(t)
	cfg.LogDir = t.TempDir()
	end := time.Now().Add(-5 * time.Hour).Truncate(time.Minute)
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	at := end.Add(-20 * time.Minute)
	store.StartRaw(at, logstore.SettingsLine(cfg, false))
	for at = at.Add(cfg.PingEvery); !at.After(end); at = at.Add(cfg.PingEvery) {
		var rs []logstore.Reply
		for _, tg := range cfg.Targets {
			r := logstore.Reply{IP: tg.IP.String(), RTT: 12}
			if at.After(end.Add(-5 * time.Minute)) {
				r.RTT, r.Fail = 0, logstore.NoReply
			}
			rs = append(rs, r)
		}
		store.Raw(at, logstore.PingLine(rs))
	}
	store.Close()
	old := human.ClockNow
	human.ClockNow = func() time.Time { return end }
	defer func() { human.ClockNow = old }()

	rep := BuildReport(cfg, &logstore.Store{Dir: cfg.LogDir}, end.Add(-time.Hour), end.Add(time.Minute), nil)
	if rep.Totals.Dropouts != 1 || rep.Totals.LongestSec < 290 || rep.Totals.LongestSec > 310 {
		t.Errorf("%d dropouts, longest %v s", rep.Totals.Dropouts, rep.Totals.LongestSec)
	}
	if d := time.Since(time.Unix(rep.Generated, 0)); rep.AsAt != end.Unix() || d > time.Minute {
		t.Errorf("as at %d (the logs end %d), generated %v ago", rep.AsAt, end.Unix(), d)
	}
	var csv bytes.Buffer
	WriteCSV(&csv, "incidents", rep, cfg, store)
	for name, out := range map[string]string{"summary": SummaryText(rep), "CSV": csv.String()} {
		if strings.Contains(out, "5h") || strings.Contains(out, ",18") {
			t.Errorf("the %s times it up to now:\n%s", name, out)
		}
	}
	if !strings.Contains(csv.String(), ",299,high,Dropout") {
		t.Errorf("CSV:\n%s", csv.String())
	}
}
