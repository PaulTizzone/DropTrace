// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// until writes rounds, every target answering or none, up to t.
func (lg *liveLog) until(t time.Time, ok bool) {
	for lg.now.Before(t) {
		lg.rounds(1, ok)
	}
}

// readWhole is the analyser reading these days' raw logs in one go.
func readWhole(cfg *config.Config, days []string) (mins, events []logstore.Rec) {
	base, _ := LoadBaseline(cfg.LogDir)
	a := New(cfg, base, Out{Rec: func(r logstore.Rec) {
		switch {
		case r.K == "m":
			mins = append(mins, r)
		case !strings.HasSuffix(r.Type, "_start"):
			events = append(events, r)
		}
	}})
	feed := func(_ string, _ int64, e logstore.RawEntry) { a.Feed(e) }
	for _, d := range days {
		tl := &tail{day: d}
		tl.read(cfg.LogDir, -1, feed)
		tl.flush(feed)
	}
	if last := a.Last(); !last.IsZero() {
		events = append(events, a.Open(last)...)
	}
	sort.Slice(mins, func(i, j int) bool { return mins[i].U < mins[j].U })
	sort.SliceStable(events, func(i, j int) bool { return logstore.EvStart(events[i]) < logstore.EvStart(events[j]) })
	return mins, events
}

// writeDropout writes a raw log in cfg.LogDir for the 40 minutes before end:
// the targets, the router and the ISP's first hop answering, then from 10
// minutes before end a 42-second dropout in which only the router answers
// (so it's placed between the premises and the ISP).
func writeDropout(t *testing.T, cfg *config.Config, end time.Time) {
	t.Helper()
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	at := end.Add(-40 * time.Minute)
	store.StartRaw(at, logstore.SettingsLine(cfg, false))
	down, up := end.Add(-600*time.Second), end.Add(-558*time.Second)
	for at = at.Add(cfg.PingEvery); at.Before(end); at = at.Add(cfg.PingEvery) {
		ok := at.Before(down) || !at.Before(up)
		var rs []logstore.Reply
		for _, tg := range cfg.Targets {
			rs = append(rs, logstore.Reply{IP: tg.IP.String(), RTT: 12})
		}
		rs = append(rs, logstore.Reply{Probe: "router", IP: "192.168.1.1", RTT: 0.5}, logstore.Reply{Probe: "hop2", IP: "203.0.113.1", RTT: 8})
		if !ok {
			for i := range rs {
				if rs[i].Probe != "router" {
					rs[i].RTT, rs[i].Fail = 0, logstore.NoReply
				}
			}
		}
		store.Raw(at, logstore.PingLine(rs))
	}
}

// rawDay is a raw log for a day, as the program writes it.
func rawDay(t *testing.T, day string) string {
	t.Helper()
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.LogDir = t.TempDir()
	at, _ := time.ParseInLocation(human.DayFormat, day, time.Local)
	writeDropout(t, cfg, at.Add(12*time.Hour))
	b, err := os.ReadFile(filepath.Join(cfg.LogDir, logstore.FilePrefix+day+logstore.RawExt))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func freshCache(t *testing.T) {
	old := cache
	cache = &dayCache{mem: map[string]*memEntry{}, runs: map[string]*dayRun{}, locks: map[string]*sync.Mutex{}}
	t.Cleanup(func() { cache = old })
}

// days writes four days of raw log: a dropout across midnight, one in the
// day, and one that lasts all of the third day.
func fourDays(t *testing.T) (*liveLog, time.Time, time.Time, []string) {
	d1 := time.Date(2025, 3, 1, 20, 0, 0, 0, time.Local)
	lg := newLiveLog(t, d1)
	lg.cfg.PingEvery = 10 * time.Second
	lg.start()
	at := func(day, h, m int) time.Time { return time.Date(2025, 3, day, h, m, 0, 0, time.Local) }
	lg.until(at(1, 23, 58), true)
	lg.until(at(2, 0, 3), false)
	lg.until(at(2, 12, 0), true)
	lg.until(at(2, 12, 5), false)
	lg.until(at(2, 23, 0), true)
	lg.until(at(4, 0, 30), false)
	lg.until(at(4, 6, 0), true)
	days := []string{"2025-03-01", "2025-03-02", "2025-03-03", "2025-03-04"}
	return lg, at(1, 0, 0), at(5, 0, 0), days
}

// Worked out a day at a time, each warmed up on the days before it, the
// days join up to what reading the whole log in one go gives.
func TestBatchMatchesOneRead(t *testing.T) {
	freshCache(t)
	lg, from, to, days := fourDays(t)
	// Days 2 and 3 start in a dropout, so day 4 warms up on all three.
	if got := WarmDays(lg.cfg.LogDir, "2025-03-04"); !reflect.DeepEqual(got, days[:3]) {
		t.Fatalf("day 4 warms up on %v", got)
	}
	if got := WarmDays(lg.cfg.LogDir, "2025-03-02"); !reflect.DeepEqual(got, days[:1]) {
		t.Fatalf("day 2 warms up on %v", got)
	}
	wantMins, wantEvents := readWhole(lg.cfg, days)
	mins, events, _, _ := Records(lg.cfg, lg.cfg.LogDir, from, to, false)
	if !reflect.DeepEqual(mins, wantMins) {
		t.Errorf("%d minutes, want %d", len(mins), len(wantMins))
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Errorf("events differ:\n got %s\nwant %s", evList(events), evList(wantEvents))
	}
	n := 0
	for _, e := range events {
		if e.Type == "dropout" {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d dropouts, want 3: %s", n, evList(events))
	}

	// A day in the middle on its own: its minutes, and the events overlapping it.
	from3 := time.Date(2025, 3, 3, 0, 0, 0, 0, time.Local)
	mins, events, _, _ = Records(lg.cfg, lg.cfg.LogDir, from3, from3.AddDate(0, 0, 1), false)
	var drops []logstore.Rec
	for _, e := range events {
		if e.Type == "dropout" {
			drops = append(drops, e)
		}
	}
	if len(mins) != 24*60 || len(drops) != 1 || drops[0].Start >= from3.Unix() || drops[0].End < from3.AddDate(0, 0, 1).Unix() {
		t.Errorf("the third day: %d minutes, events %s", len(mins), evList(events))
	}

	// The second night: its dropout ends on the fourth day, past the day
	// after that's read anyway.
	night := from3.Add(-2 * time.Hour)
	_, events, _, _ = Records(lg.cfg, lg.cfg.LogDir, night, night.Add(90*time.Minute), false)
	var long *logstore.Rec
	for i, e := range events {
		if e.Type == "dropout" && e.Start >= night.Unix() {
			long = &events[i]
		}
	}
	if long == nil || long.End != time.Date(2025, 3, 4, 0, 30, 0, 0, time.Local).Unix() && long.End != time.Date(2025, 3, 4, 0, 30, 10, 0, time.Local).Unix() {
		t.Errorf("the dropout from the second night: %s", evList(events))
	}
}

func evList(es []logstore.Rec) string {
	var b strings.Builder
	for _, e := range es {
		b.WriteString("\n  " + e.Type + " " + e.ID + " " + time.Unix(logstore.EvStart(e), 0).Format(time.DateTime) + " " + human.Dur(time.Duration(e.Dur*float64(time.Second))) + " " + e.Verdict)
	}
	return b.String()
}

// Finished days are kept on disk for the next run, and the cache is checked
// against the files: a changed day is worked out again.
func TestBatchDiskCache(t *testing.T) {
	freshCache(t)
	lg, _, _, days := fourDays(t)
	oldVer, oldDir := about.Version, CacheDir
	about.Version, CacheDir = "v0.0.0-test", t.TempDir()
	t.Cleanup(func() { about.Version, CacheDir = oldVer, oldDir })
	stale := filepath.Join(CacheDir, "old.json.gz")
	os.WriteFile(stale, []byte("x"), 0o600)
	long := time.Now().Add(-61 * 24 * time.Hour)
	os.Chtimes(stale, long, long)

	done := func() { // the files were written a while ago
		for _, d := range days {
			os.Chtimes(rawPath(lg.cfg.LogDir, d), long, long)
		}
	}
	done()
	first := AnalyseDays(lg.cfg, days)
	files, _ := filepath.Glob(filepath.Join(CacheDir, "*.json.gz"))
	if len(files) != len(days) {
		t.Fatalf("cached %d days, want %d (the stale one pruned): %v", len(files), len(days), files)
	}
	for _, f := range files {
		os.Chtimes(f, long, long)
	}

	freshCache(t) // a new run
	again := AnalyseDays(lg.cfg, days)
	if !reflect.DeepEqual(first, again) {
		t.Fatal("read back from the cache, the days differ")
	}
	for _, f := range files {
		if fi, _ := os.Stat(f); time.Since(fi.ModTime()) > time.Hour {
			t.Errorf("%s wasn't read from the cache", filepath.Base(f))
		}
	}

	// A line added to the last day makes it, and only it, new.
	lg.until(time.Date(2025, 3, 4, 6, 1, 0, 0, time.Local), true)
	if got := AnalyseDays(lg.cfg, days)[3]; got.Key != "" {
		t.Error("a day just written to was kept")
	}
	done()
	changed := AnalyseDays(lg.cfg, days)
	for i := range days {
		if same := changed[i].Key == first[i].Key; same != (i < 3) || changed[i].Key == "" {
			t.Errorf("%s: kept %v (key %q)", days[i], same, changed[i].Key)
		}
	}
}

// The day still being written is carried on from where it got to, and
// comes out the same as reading it in one go.
func TestBatchCarriesOnToday(t *testing.T) {
	freshCache(t)
	now := time.Now()
	lg := newLiveLog(t, time.Date(now.Year(), now.Month(), now.Day(), 0, 10, 0, 0, time.Local))
	lg.cfg.PingEvery = 10 * time.Second
	today := lg.now.Format(human.DayFormat)
	lg.start()
	lg.rounds(300, true)
	first := AnalyseDays(lg.cfg, []string{today})[0]
	run := cache.runs[lg.cfg.LogDir+"|"+today]
	if run == nil || first.Key != "" {
		t.Fatal("today should be carried on, not kept")
	}
	lg.rounds(30, false)
	lg.rounds(300, true)
	got := AnalyseDays(lg.cfg, []string{today})[0]
	if cache.runs[lg.cfg.LogDir+"|"+today] != run {
		t.Fatal("today was worked out from the start again")
	}
	wantMins, wantEvents := readWhole(lg.cfg, []string{today})
	events := append(got.Events, got.Open...)
	if !reflect.DeepEqual(got.Mins, wantMins) || !reflect.DeepEqual(events, wantEvents) {
		t.Errorf("carried on: %d minutes, events %s\nwant %d minutes, %s", len(got.Mins), evList(events), len(wantMins), evList(wantEvents))
	}
}

// Read a few bytes at a time, a log gives the same entries, traceroutes and
// all, as read in one go.
func TestTailReadsInPieces(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	lg.start()
	lg.rounds(20, true)
	trace, _ := logstore.TraceLine("scheduled", "8.8.8.8", 30, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2}, {TTL: 3, IP: "8.8.8.8", RTTms: 9, Reached: true}})
	lg.store.Raw(lg.now, trace)
	lg.rounds(20, true)
	type got struct {
		at int64
		e  logstore.RawEntry
	}
	read := func(chunk int) []got {
		old := readChunk
		readChunk = chunk
		defer func() { readChunk = old }()
		var out []got
		feed := func(_ string, at int64, e logstore.RawEntry) { out = append(out, got{at, e}) }
		tl := &tail{day: "2026-12-04"}
		tl.read(lg.cfg.LogDir, -1, feed)
		tl.flush(feed)
		return out
	}
	whole, pieces := read(1<<20), read(7)
	if len(whole) < 40 || !reflect.DeepEqual(whole, pieces) {
		t.Fatalf("%d entries whole, %d in pieces", len(whole), len(pieces))
	}
}

// Reports name the computers that recorded the period, from the raw log's
// DROPTRACE lines: after a move, the old one until the new one took over.
func TestRecordsNameEachComputer(t *testing.T) {
	freshCache(t)
	at := func(day, h int) time.Time { return time.Date(2025, 3, day, h, 0, 0, 0, time.Local) }
	lg := newLiveLog(t, at(1, 20))
	lg.cfg.PingEvery = time.Minute
	lg.start()
	lg.until(at(2, 9), true)
	lg.store.StopRaw(lg.now, 13*time.Hour)
	lg.start() // the profile, imported on another computer, carries on
	lg.until(at(3, 12), true)
	lg.store.Close()

	// The test has one computer: name the first run's office-pc.
	hostRe := regexp.MustCompile(`; host .*; time zone`)
	n := 0
	for _, day := range []string{"2025-03-01", "2025-03-02", "2025-03-03"} {
		p := filepath.Join(lg.cfg.LogDir, logstore.FilePrefix+day+logstore.RawExt)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			if e, ok := logstore.ParseRawLine(l); ok && e.Kind == "DROPTRACE" {
				host := "laptop"
				if n++; n <= 2 {
					host = "office-pc"
				}
				lines[i] = hostRe.ReplaceAllString(l, "; host "+host+"; time zone")
			}
		}
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if n != 4 {
		t.Fatalf("%d DROPTRACE lines, want 4 (one a day, and one for the second run)", n)
	}

	for _, c := range []struct {
		from, to time.Time
		want     string
	}{
		{at(1, 0), at(4, 0), "office-pc until 2 Mar 2025 09:00, then laptop"},
		{at(1, 0), at(2, 8), "office-pc"},
		{at(2, 10), at(2, 12), "laptop"},
		{at(3, 0), at(4, 0), "laptop"},
	} {
		_, _, hosts, _ := Records(lg.cfg, lg.cfg.LogDir, c.from, c.to, false)
		if got := HostsText(hosts); got != c.want {
			t.Errorf("%s to %s: %q, want %q (%+v)", c.from.Format(time.DateTime), c.to.Format(time.DateTime), got, c.want, hosts)
		}
	}
}

// The report's dropout rule is the one the logs say was in force, with when
// it changed, not the one set now (#127).
func TestReportDropoutCount(t *testing.T) {
	freshCache(t)
	at := func(day, h int) time.Time { return time.Date(2025, 3, day, h, 0, 0, 0, time.Local) }
	lg := newLiveLog(t, at(1, 9))
	lg.cfg.PingEvery = 60 * time.Second
	start := func(after int) {
		lg.cfg.DropAfter = after
		lg.store.StartRaw(lg.now, logstore.SettingsLine(lg.cfg, false))
	}
	start(2)
	lg.until(at(1, 12), true)
	start(2) // a restart with the same count
	lg.until(at(2, 9), true)
	start(3)
	lg.until(at(3, 9), true)
	lg.store.Close()
	lg.cfg.DropAfter = 5 // set since, and not in these logs
	for _, c := range []struct {
		from, to time.Time
		after    int
		want     string
	}{
		{at(1, 0), at(4, 0), 3, "2 pings in a row (3 from 2 Mar 2025 09:00)"},
		{at(1, 0), at(2, 0), 2, "2 pings in a row"},
		{at(2, 10), at(4, 0), 3, "3 pings in a row"},
	} {
		rep := BuildReport(lg.cfg, lg.store, c.from, c.to, nil)
		if got := rep.Method.DropText("ping"); got != c.want || rep.Method.DropAfter != c.after {
			t.Errorf("%s to %s: %q, %d; want %q, %d", c.from.Format(time.DateTime), c.to.Format(time.DateTime), got, rep.Method.DropAfter, c.want, c.after)
		}
		if txt := strings.Join(strings.Fields(SummaryText(rep)), " "); !strings.Contains(txt, "ALL internet targets miss "+c.want+", and ends at the first reply.") {
			t.Errorf("the summary doesn't say %q", c.want)
		}
	}
	// Logs that don't say: the one set.
	if m := (ReportMethod{DropAfter: 3}); m.DropText("round") != "3 rounds in a row" {
		t.Error(m.DropText("round"))
	}
}

// Targets pinged equally often come in the order TARGETS has them, every time
// a report is made (#145).
func TestReportTargetOrder(t *testing.T) {
	freshCache(t)
	at := time.Date(2025, 3, 1, 9, 0, 0, 0, time.Local)
	lg := newLiveLog(t, at)
	lg.start()
	lg.until(at.Add(5*time.Minute), true)
	if len(lg.cfg.Targets) < 2 {
		t.Fatal("this needs more than one target")
	}
	for range 2 {
		slices.Reverse(lg.cfg.Targets)
		var want []string
		for _, tg := range lg.cfg.Targets {
			want = append(want, "t:"+tg.IP.String())
		}
		for range 20 {
			var got []string
			for _, p := range BuildReport(lg.cfg, lg.store, at, at.Add(time.Hour), nil).Probes {
				if p.Kind == "target" {
					got = append(got, p.Key)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}
}

// A profile updated from v0.3.0-alpha: its log format 2 days (and the
// update day's morning) are left out, and the report says so. A dropout in
// them isn't taken for one in this format, and time between this format's
// runs in the old one is a gap for that reason, not the monitor being off.
func TestOtherLogFormatIsLeftOutAndSaid(t *testing.T) {
	freshCache(t)
	at := func(day, h, m int) time.Time { return time.Date(2025, 3, day, h, m, 0, 0, time.Local) }
	lg := newLiveLog(t, at(2, 10, 5))
	lg.cfg.PingEvery = 10 * time.Second
	old := func(day string, lines ...string) {
		f, err := os.OpenFile(filepath.Join(lg.cfg.LogDir, logstore.FilePrefix+day+logstore.RawExt), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lines {
			if _, err := f.WriteString(l + "\n"); err != nil {
				t.Fatal(err)
			}
		}
		f.Close()
	}
	ts := func(tm time.Time) string { return "[" + tm.Format(human.TsFormat) + "] " }
	started := "MONITOR STARTED (DropTrace v0.3.0-alpha, app, log format 2; targets 8.8.8.8 (Google); ping every 1s, timeout 2s; traceroute every 300s, 20 hops max; dropout after 2 missed in a row)"
	old("2025-03-01",
		ts(at(1, 8, 0))+started,
		ts(at(1, 9, 0))+"*** DROPOUT DETECTED *** (first missed ping at 08:59:58)",
		ts(at(1, 9, 5))+"*** CONNECTION RESTORED *** (down for 5m 2s)",
		ts(at(1, 23, 59))+"SUMMARY 23:58 8.8.8.8 (Google) - sent 60, replies 60, lost 0 (0.0%), rtt min/avg/max 10.1/12.4/20.0 ms, jitter 1.2 ms")
	old("2025-03-02",
		ts(at(2, 0, 0))+"SUMMARY 23:59 8.8.8.8 (Google) - sent 60, replies 60, lost 0 (0.0%), rtt min/avg/max 10.1/12.4/20.0 ms, jitter 1.2 ms",
		ts(at(2, 10, 0))+"MONITOR STOPPED (ran for 1d 2h)")
	lg.start() // the update
	lg.until(at(2, 12, 0), true)
	old("2025-03-02", ts(at(2, 12, 30))+started, ts(at(2, 14, 0))+"MONITOR STOPPED (ran for 1h 30m)") // the old version again
	lg.now = at(2, 14, 5)
	lg.start()
	lg.until(at(2, 16, 0), true)

	mins, events, _, unread := Records(lg.cfg, lg.cfg.LogDir, at(1, 0, 0), at(3, 0, 0), false)
	want := []Unread{
		{From: at(1, 8, 0).Unix(), To: at(2, 10, 0).Unix(), Format: 2, By: "DropTrace v0.3.0-alpha, app"}, // across midnight, as one
		{From: at(2, 12, 30).Unix(), To: at(2, 14, 0).Unix(), Format: 2, By: "DropTrace v0.3.0-alpha, app"},
	}
	if !reflect.DeepEqual(unread, want) {
		t.Errorf("left out %+v\nwant %+v", unread, want)
	}
	if len(mins) == 0 || mins[0].U < at(2, 10, 5).Unix() {
		t.Errorf("minutes from the old format: %d, first at %v", len(mins), time.Unix(mins[0].U, 0))
	}
	for _, e := range events {
		if e.Type == "dropout" {
			t.Errorf("a dropout from the old format's lines: %s", evList([]logstore.Rec{e}))
		}
	}

	rep := BuildReport(lg.cfg, lg.store, at(1, 0, 0), at(3, 0, 0), nil)
	if len(rep.Unread) != 2 || !strings.Contains(rep.Unread[0].Text, "log format 2 (DropTrace v0.3.0-alpha, app)") ||
		!strings.Contains(rep.Unread[0].Text, "this version reads log format 3 only") || strings.Contains(rep.Unread[0].Text, "Viewer") {
		t.Fatalf("the report says %+v", rep.Unread)
	}
	if len(rep.Gaps) != 1 || rep.Gaps[0].Why != "unread" || rep.Totals.NoDataSec != 0 {
		t.Errorf("gaps %+v, no data for %vs: want the old version's run as left out", rep.Gaps, rep.Totals.NoDataSec)
	}
	if txt := SummaryText(rep); !strings.Contains(txt, rep.Unread[0].Text) || !strings.Contains(txt, "log in another format (left out)") {
		t.Errorf("the text report doesn't say what was left out:\n%s", txt)
	}
}

// A file open in the Viewer never grows, so its days are kept however new
// the copies are, in memory only (#116).
func TestBatchKeepsViewerDays(t *testing.T) {
	freshCache(t)
	lg, _, _, days := fourDays(t)
	now := time.Now()
	for _, d := range days {
		os.Chtimes(rawPath(lg.cfg.LogDir, d), now, now)
	}
	cfg := *lg.cfg
	AnalyseDays(&cfg, days)
	if len(cache.mem) != 0 {
		t.Fatalf("%d days kept while their logs may still grow", len(cache.mem))
	}
	cfg.Origin = &config.ExportOrigin{}
	want := AnalyseDays(&cfg, days)
	if len(cache.mem) != len(days) {
		t.Fatalf("%d of the Viewer's %d days kept", len(cache.mem), len(days))
	}
	if got := AnalyseDays(&cfg, days); !reflect.DeepEqual(got[0].Mins, want[0].Mins) || len(got[0].Mins) == 0 {
		t.Error("a kept day isn't the same")
	}
	if dir := diskCache(); dir != "" {
		if left, _ := filepath.Glob(filepath.Join(dir, "*.json.gz")); len(left) != 0 {
			t.Errorf("%d days on disk", len(left))
		}
	}
}
