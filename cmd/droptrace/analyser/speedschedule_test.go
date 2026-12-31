// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// Scheduled tests in the report (#162): from the raw log to the busy hours'
// figures, the tests that gave no result, the plan's speeds, the PDF and
// the text summary.
func TestReportScheduledSpeedTests(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.BuildConfig(map[string]string{"LOG_DIR": dir, "PLAN_DOWN": "100", "PLAN_UP": "20"}, true)
	if err != nil {
		t.Fatal(err)
	}
	store, err := logstore.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	y, mo, d := time.Now().AddDate(0, 0, -1).Date()
	day := time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
	at := func(h, m int) time.Time { return time.Date(y, mo, d, h, m, 0, 0, time.Local) }
	add := func(h, m int, down, up float64, sched string, capped bool) {
		r := &logstore.SpeedResult{At: at(h, m).Unix(), Mode: "quick", Scheduled: sched, DownMbps: down, UpMbps: up, DownCapped: capped, Provider: "Cloudflare", Server: "SYD"}
		store.Raw(at(h, m), logstore.SpeedTestLine(r))
	}
	add(7, 34, 94, 18, "07:30", true)
	add(13, 2, 95, 19, "13:00", false)
	add(19, 33, 30, 17, "19:30", false)
	add(20, 10, 12, 9, "", false)
	add(21, 36, 45.5, 18, "21:30", false)
	store.Raw(at(22, 40), logstore.SpeedMissedLine(logstore.SpeedMissed{Scheduled: "22:00", Why: "the internet connection was down"}))
	store.Raw(at(23, 5), logstore.SpeedMissedLine(logstore.SpeedMissed{Scheduled: "23:00", Started: true, Why: "it broke off"}))
	store.Close()

	rep := BuildReport(cfg, &logstore.Store{Dir: dir}, day, day.AddDate(0, 0, 1), nil)
	if len(rep.SpeedTests) != 5 || len(rep.SpeedMissed) != 2 || rep.SpeedMissed[0].At != at(22, 40).Unix() || !rep.SpeedMissed[1].Started {
		t.Fatalf("%d tests, missed %+v", len(rep.SpeedTests), rep.SpeedMissed)
	}
	want := []SpeedRange{
		{Name: "Busy hours (7–11 pm)", Tests: 3, Down: [3]float64{12, 30, 45.5}, Up: [3]float64{9, 17, 18}},
		{Name: "Other times", Tests: 2, Capped: 1, Down: [3]float64{94, 94, 95}, Up: [3]float64{18, 18, 19}},
	}
	if len(rep.SpeedRanges) != 2 || rep.SpeedRanges[0] != want[0] || rep.SpeedRanges[1] != want[1] {
		t.Errorf("ranges %+v", rep.SpeedRanges)
	}
	if r := speedRanges(rep.SpeedTests[:2]); r != nil {
		t.Errorf("two tests were summed up: %+v", r)
	}
	missed := "1 scheduled test didn't run and 1 scheduled test didn't finish in this period while the monitor was running."
	if got := SpeedMissedText(rep.SpeedMissed); got != missed {
		t.Errorf("missed: %q", got)
	}

	sum := strings.Join(strings.Fields(SummaryText(rep)), " ")
	f := readPDF(t, RenderPDF(rep))
	var pdf strings.Builder
	for i := range f.pages {
		for _, tx := range f.texts(i) {
			pdf.WriteString(tx.text + " ")
		}
	}
	text := strings.Join(strings.Fields(pdf.String()), " ")
	for name, s := range map[string]string{"summary": sum, "PDF": text} {
		for _, w := range []string{"100 Mbps down, 20 Mbps up", "12.0 / 30.0 / 45.5 Mbps", "2 (1 capped)", missed, "22:00 not run: the internet connection was down", "scheduled"} {
			if !strings.Contains(s, w) {
				t.Errorf("the %s doesn't say %q", name, w)
			}
		}
	}

	// The Viewer reads the plan's speeds back from the summary.
	var b bytes.Buffer
	if err := WriteViewerExport(&b, cfg, &logstore.Store{Dir: dir}, day, day.AddDate(0, 0, 1), false); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "viewer.zip")
	os.WriteFile(p, b.Bytes(), 0o600)
	v, err := OpenViewerSource(p)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if v.Cfg.Service.Plan() != "100 Mbps down, 20 Mbps up" || v.Cfg.Raw["PLAN_DOWN"] != "100" {
		t.Errorf("the Viewer's plan: %q %q", v.Cfg.Service.Plan(), v.Cfg.Raw["PLAN_DOWN"])
	}
}

// A speed test, a link change and an address change are over when they're
// logged: none is a problem still going (#171). The Viewer's card finds an
// evidence ZIP's tests in its raw logs.
func TestMomentsArentStillGoing(t *testing.T) {
	keepZone(t)
	dir := t.TempDir()
	cfg, err := config.BuildConfig(map[string]string{"LOG_DIR": dir}, true)
	if err != nil {
		t.Fatal(err)
	}
	store, err := logstore.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	at := now.Add(-time.Hour)
	store.StartRaw(at, logstore.SettingsLine(cfg, false))
	store.Raw(at.Add(time.Minute), logstore.SpeedTestLine(&logstore.SpeedResult{Mode: "quick", Scheduled: "07:30", DownMbps: 94, UpMbps: 18}))
	store.Raw(at.Add(2*time.Minute), logstore.SpeedMissedLine(logstore.SpeedMissed{Scheduled: "08:00", Why: "it was busy"}))
	store.Raw(at.Add(3*time.Minute), logstore.AddressLine(logstore.Address{Adapter: "eth0", IPv6: true, Now: []string{"2001:db8:2::/64"}, Was: []string{"2001:db8:1::/64"}, Changed: true}))
	store.Close()

	_, events, _, _ := Records(cfg, dir, at, now, false)
	n := 0
	for _, e := range events {
		if e.Type == "speedtest" || e.Type == "address" {
			n++
			if e.Start != 0 || logstore.EvStart(e) == 0 {
				t.Errorf("%s has a start and no end: %+v", e.Title, e)
			}
		}
	}
	if n != 3 {
		t.Errorf("%d events, not 3: %+v", n, events)
	}
	rep := BuildReport(cfg, &logstore.Store{Dir: dir}, at, now, nil)
	for _, f := range rep.Facts {
		if f.Lasted != "" {
			t.Errorf("%s lasted %q", f.What, f.Lasted)
		}
	}
	if s := SummaryText(rep); !strings.Contains(s, "2001:db8:2::") || strings.Contains(s, "still going") {
		t.Errorf("summary:\n%s", s)
	}

	out := filepath.Join(t.TempDir(), "evidence.zip")
	if err := human.WriteOutput(out, func(w io.Writer) error { return WriteZip(w, cfg, &logstore.Store{Dir: dir}, rep) }); err != nil {
		t.Fatal(err)
	}
	src, err := OpenViewerSource(out)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if l := src.SpeedTests(); len(l) != 1 || l[0].DownMbps != 94 || l[0].Scheduled != "07:30" || l[0].At != at.Add(time.Minute).Unix() {
		t.Errorf("the evidence ZIP's speed tests: %+v", l)
	}
}
