// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// measured is a baseline with this normal latency for the internet and every
// target.
func measured(cfg *config.Config, at time.Time, median float64) *Baseline {
	high, severe, jit := Limits(median, median+1, 1)
	bl := &Baseline{Measured: at.Unix(), Seconds: 300, Probes: map[string]ProbeBase{}}
	add := func(key, name, kind string) {
		bl.Probes[key] = ProbeBase{Name: name, Kind: kind, Samples: 300, Median: median, P95: median + 1, Jitter: 1, High: high, Severe: severe, JitLimit: jit}
	}
	add("internet", "internet", "internet")
	for _, tg := range cfg.Targets {
		add("t:"+tg.IP.String(), tg.Name(), "target")
	}
	return bl
}

// slow writes a spell of slow replies, then a minute and more of normal ones.
func (lg *liveLog) slow(d time.Duration, ms float64) {
	was := lg.rtt
	lg.rtt = ms
	lg.until(lg.now.Add(d), true)
	lg.rtt = was
	lg.until(lg.now.Add(5*time.Minute), true)
}

func incidents(rep *Report) (n int) {
	for _, e := range rep.Events {
		if e.Type == "incident" {
			n++
		}
	}
	return n
}

// Measuring the baseline again doesn't change what reports say about the
// days before it (#151): an incident the old limits made stays.
func TestNewBaselineKeepsOlderIncidents(t *testing.T) {
	freshCache(t)
	day := time.Date(2025, 3, 1, 9, 0, 0, 0, time.Local)
	lg := newLiveLog(t, day)
	lg.start()
	lg.until(day.Add(10*time.Minute), true)
	lg.slow(4*time.Minute, 150) // over 12 ms's severe limit (105 ms), not 120 ms's
	from, to := human.StartOfDay(day), human.StartOfDay(day).AddDate(0, 0, 1)

	if err := SaveBaseline(lg.cfg.LogDir, measured(lg.cfg, day, 12)); err != nil {
		t.Fatal(err)
	}
	if n := incidents(BuildReport(lg.cfg, &logstore.Store{Dir: lg.cfg.LogDir}, from, to, nil)); n != 1 {
		t.Fatalf("%d incidents by the first baseline, want 1", n)
	}
	if err := SaveBaseline(lg.cfg.LogDir, measured(lg.cfg, time.Now(), 120)); err != nil {
		t.Fatal(err)
	}
	if n := incidents(BuildReport(lg.cfg, &logstore.Store{Dir: lg.cfg.LogDir}, from, to, nil)); n != 1 {
		t.Errorf("%d incidents after measuring again, want the same 1", n)
	}
}

// marchAt is a time on 1 March 2025, or a later day.
func marchAt(day, h, m int) time.Time { return time.Date(2025, 3, day, h, m, 0, 0, time.Local) }

func save(t *testing.T, dir string, bl *Baseline, now time.Time) {
	t.Helper()
	if err := saveBaseline(dir, bl, now); err != nil {
		t.Fatal(err)
	}
}

// Each baseline replaced is kept with when it came into force; what the page
// sends can't change that; and the same one saved twice is kept once.
func TestBaselineHistory(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	dir := t.TempDir()
	save(t, dir, measured(cfg, marchAt(1, 9, 0), 12), marchAt(1, 9, 0))
	second := measured(cfg, marchAt(5, 10, 0), 30)
	second.From, second.Earlier = 5, []*Baseline{{Measured: 1}}
	save(t, dir, second, marchAt(5, 10, 20))
	save(t, dir, measured(cfg, marchAt(5, 10, 0), 30), marchAt(5, 10, 25)) // again
	save(t, dir, measured(cfg, marchAt(9, 10, 0), 50), marchAt(9, 10, 0))

	bl, err := LoadBaseline(dir)
	if err != nil || len(bl.Earlier) != 2 || bl.Earlier[0].From != 0 || bl.Earlier[1].From != marchAt(5, 10, 20).Unix()+1 {
		t.Fatalf("%+v %v", bl, err)
	}
	for _, c := range []struct {
		t    time.Time
		want float64
	}{{marchAt(1, 0, 0).AddDate(-1, 0, 0), 12}, {marchAt(5, 10, 20), 12}, {marchAt(5, 10, 21), 30}, {marchAt(9, 10, 0), 30}, {marchAt(20, 0, 0), 50}} {
		if got := bl.At(c.t.Unix()).Probes["internet"].Median; got != c.want {
			t.Errorf("at %s: %v ms, want %v", c.t, got, c.want)
		}
	}
	uses := bl.InForce(marchAt(4, 0, 0).Unix(), marchAt(8, 0, 0).Unix())
	if len(uses) != 2 || uses[0].From != marchAt(4, 0, 0).Unix() || uses[0].To != uses[1].From || uses[1].To != marchAt(8, 0, 0).Unix() || uses[1].Baseline.Earlier != nil {
		t.Errorf("in force: %+v", uses)
	}
	if uses := bl.InForce(marchAt(10, 0, 0).Unix(), marchAt(11, 0, 0).Unix()); len(uses) != 1 || uses[0].Baseline.Probes["internet"].Median != 50 {
		t.Errorf("after the last change: %+v", uses)
	}
	if h := bl.HistoryText(); strings.Count(h, "  until ") != 2 {
		t.Errorf("history: %q", h)
	}

	// The clock put back: one that came into force after a later one never was.
	save(t, dir, measured(cfg, marchAt(3, 0, 0), 70), marchAt(3, 0, 0))
	bl, _ = LoadBaseline(dir)
	uses = bl.InForce(marchAt(1, 0, 0).Unix(), marchAt(20, 0, 0).Unix())
	if len(uses) != 2 || uses[1].Baseline.Probes["internet"].Median != 70 || bl.At(marchAt(6, 0, 0).Unix()).Probes["internet"].Median != 70 {
		t.Errorf("after the clock went back: %+v", uses)
	}
	var none *Baseline
	if none.At(5) != nil || none.InForce(1, 2) != nil || none.Alone() != nil || none.HistoryText() != "" {
		t.Error("no baseline should be fine")
	}
}

// A baseline.json from before the history was kept carries on, as the first.
func TestBaselineWithoutHistory(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	dir := t.TempDir()
	os.WriteFile(BaselinePath(dir), []byte(`{"format":1,"measured":1740786000,"probes":{"internet":{"median_ms":12}}}`), 0o640)
	save(t, dir, measured(cfg, marchAt(5, 0, 0), 30), marchAt(5, 0, 0))
	if bl, _ := LoadBaseline(dir); bl == nil || len(bl.Earlier) != 1 || bl.At(0).Probes["internet"].Median != 12 {
		t.Errorf("%+v", bl)
	}
	os.WriteFile(BaselinePath(dir), []byte(`{"format":1,"probes":{},"earlier":[null,{"measured":5,"earlier":[{"measured":4}]}]}`), 0o640)
	if bl, err := LoadBaseline(dir); err != nil || len(bl.Earlier) != 1 || bl.Earlier[0].Earlier != nil {
		t.Errorf("odd history: %+v %v", bl, err)
	}
}

// A change in the middle of a day applies from that moment, in reports and
// in the live view alike, and the report says so and gives what was seen with
// each.
func TestBaselineChangesDuringADay(t *testing.T) {
	freshCache(t)
	lg := newLiveLog(t, marchAt(1, 9, 0))
	lg.start()
	save(t, lg.cfg.LogDir, measured(lg.cfg, marchAt(1, 9, 5), 12), marchAt(1, 9, 5))
	l := lg.live()
	lg.until(marchAt(1, 9, 20), true)
	lg.slow(4*time.Minute, 150) // over the first's severe limit
	l.checkBaseline()
	l.poll()
	old, _ := os.Stat(BaselinePath(lg.cfg.LogDir))
	save(t, lg.cfg.LogDir, measured(lg.cfg, marchAt(1, 9, 50), 120), marchAt(1, 10, 0))
	os.Chtimes(BaselinePath(lg.cfg.LogDir), time.Now(), old.ModTime().Add(time.Second))
	lg.until(marchAt(1, 10, 30), true)
	lg.slow(4*time.Minute, 150) // under the second's high limit
	l.checkBaseline()
	l.poll()
	if n := lg.recCount(l, "incident"); n != 1 {
		t.Errorf("live: %d incidents, want 1", n)
	}
	if l := lg.live(); lg.recCount(l, "incident") != 1 {
		t.Error("replayed after a restart, the live view should conclude the same")
	}

	rep := BuildReport(lg.cfg, &logstore.Store{Dir: lg.cfg.LogDir}, marchAt(1, 0, 0), marchAt(2, 0, 0), nil)
	if n := incidents(rep); n != 1 {
		t.Errorf("report: %d incidents, want 1", n)
	}
	if len(rep.Baselines) != 2 || rep.Baseline.Probes["internet"].Median != 120 || len(rep.BaselineNotes) != 1 {
		t.Fatalf("baselines %+v, notes %q", rep.Baselines, rep.BaselineNotes)
	}
	a, b := rep.Baselines[0].Seen["internet"], rep.Baselines[1].Seen["internet"]
	if a.Avg <= 12 || a.Avg == b.Avg || a.Sent == 0 || b.Sent == 0 || a.Sent+b.Sent != rep.Probes[0].Sent*len(lg.cfg.Targets) {
		t.Errorf("seen %+v then %+v", a, b)
	}
	text := SummaryText(rep)
	for _, want := range []string{"Until 1 Mar 2025 10:00", "From 1 Mar 2025 10:00", "The baseline changed on 1 Mar 2025 10:00"} {
		if !strings.Contains(text, want) {
			t.Errorf("the summary doesn't say %q:\n%s", want, text)
		}
	}
	if !strings.HasPrefix(string(RenderPDF(rep)), "%PDF") {
		t.Error("no PDF")
	}
}

// Only the days a new baseline applies to are worked out again.
func TestNewBaselineKeepsCachedDays(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	dir := t.TempDir()
	save(t, dir, measured(cfg, marchAt(1, 9, 0), 12), marchAt(1, 9, 0))
	key := func(day string, warm ...string) string {
		bl, _ := LoadBaseline(dir)
		return baselineKey(bl, day, warm)
	}
	two, five, six := key("2025-03-02", "2025-03-01"), key("2025-03-05", "2025-03-04"), key("2025-03-06", "2025-03-05")
	save(t, dir, measured(cfg, marchAt(5, 10, 0), 30), marchAt(5, 10, 0))
	if key("2025-03-02", "2025-03-01") != two {
		t.Error("a day before the change should keep its result")
	}
	if key("2025-03-05", "2025-03-04") == five || key("2025-03-06", "2025-03-05") == six {
		t.Error("the day of the change and the one after it should be worked out again")
	}
}

// A limit typed as a number isn't dated: the report says it's used for the
// whole period. A baseline used for long before it was measured says so too.
func TestReportSaysWhereLimitsCameFrom(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	uses := measured(cfg, marchAt(5, 9, 0), 12).InForce(marchAt(1, 0, 0).Unix(), marchAt(6, 0, 0).Unix())
	if got := limitsText(cfg, uses); got != "measured from this connection on 5 Mar 2025" {
		t.Error(got)
	}
	cfg.LatencyHigh = 80
	if got := limitsText(cfg, uses); !strings.Contains(got, "whole period") || !strings.Contains(got, "LATENCY_HIGH 80 ms. The rest: measured") {
		t.Error(got)
	}
	if got := baselineNotes(uses); len(got) != 0 {
		t.Errorf("%q", got)
	}
	uses[0].Before = 24 * 60
	if got := baselineNotes(uses); len(got) != 1 || !strings.Contains(got[0], "also used for the time before it") {
		t.Errorf("%q", got)
	}
}
