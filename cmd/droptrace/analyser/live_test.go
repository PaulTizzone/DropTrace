// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// liveLog writes a raw log the way the engine does, and runs a Live over it
// on the same clock.
type liveLog struct {
	t      *testing.T
	cfg    *config.Config
	store  *logstore.Store
	now    time.Time
	events []string
	system []string
}

func newLiveLog(t *testing.T, at time.Time) *liveLog {
	t.Helper()
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.LogDir = t.TempDir()
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return &liveLog{t: t, cfg: cfg, store: store, now: at}
}

func (lg *liveLog) live() *Live {
	return startLive(lg.cfg, nil, LiveOut{
		Events: func(_ time.Time, s string) { lg.events = append(lg.events, s) },
		System: func(_ time.Time, s string) { lg.system = append(lg.system, s) },
	}, func() time.Time { return lg.now })
}

func (lg *liveLog) start() {
	lg.store.StartRaw(lg.now, logstore.SettingsLine(lg.cfg, false))
}

// back writes n rounds with every target answering after a dropout, with
// the public IP check the engine runs when the connection is back (#92).
func (lg *liveLog) back(n int) {
	lg.rounds(1, true)
	lg.store.Raw(lg.now, logstore.PublicIPLine("203.0.113.7", ""))
	lg.rounds(n-1, true)
}

// rounds writes n rounds of pings, every target answering or none.
func (lg *liveLog) rounds(n int, ok bool) {
	for range n {
		lg.now = lg.now.Add(lg.cfg.PingEvery)
		var rs []logstore.Reply
		for _, tg := range lg.cfg.Targets {
			r := logstore.Reply{IP: tg.IP.String(), RTT: 12}
			if !ok {
				r = logstore.Reply{IP: tg.IP.String(), Fail: logstore.NoReply}
			}
			rs = append(rs, r)
		}
		lg.store.Raw(lg.now, logstore.PingLine(rs))
	}
}

func (lg *liveLog) count(lines []string, prefix string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

// recCount counts the Live's recent events of a type.
func (lg *liveLog) recCount(l *Live, typ string) int {
	n := 0
	for _, r := range l.State(lg.now).Recent {
		if r.Type == typ {
			n++
		}
	}
	return n
}

// Starting, it reads the log back without writing or alerting what the last
// run concluded; from then on it concludes from the log as it grows.
func TestLiveReplaysQuietlyThenFollows(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	lg.start()
	lg.rounds(30, true)
	lg.rounds(10, false) // a dropout the last run concluded
	lg.rounds(30, true)  // and no STOP line: it was killed

	l := lg.live()
	if len(lg.events) != 1 || !strings.HasPrefix(lg.events[0], "ANALYSER DropTrace ") {
		t.Fatalf("replaying wrote %q", lg.events)
	}
	if n := len(l.State(lg.now).Notes); n != 0 {
		t.Fatalf("replaying made %d notes", n)
	}
	if got := l.State(lg.now).Recent; len(got) == 0 {
		t.Fatal("the replayed events should be in the recent list")
	}

	lg.now = lg.now.Add(time.Minute)
	lg.start()
	lg.rounds(30, true)
	lg.rounds(10, false)
	lg.back(30)
	l.poll()
	l.poll() // nothing new: the last entry is finished
	if lg.count(lg.events, "LOG ENDS ") != 1 {
		t.Errorf("the killed run should end where its log ends, once: %q", lg.events)
	}
	if n := lg.count(lg.events, "VERDICT internet dropout"); n != 1 {
		t.Errorf("%d verdicts, want 1 (the new dropout): %q", n, lg.events)
	}
	if n := lg.recCount(l, "dropout"); n != 2 {
		t.Errorf("%d dropouts in the recent list, want 2 (the replayed one and the new one)", n)
	}
	st := l.State(lg.now)
	if len(st.Notes) == 0 {
		t.Error("the new dropout should make an alert note")
	}
	if st.Stopped != "" || len(st.Open) != 0 {
		t.Errorf("state: %+v", st)
	}
}

// A traceroute's hop lines follow it, and a line can be read half written:
// an entry goes to the analyser once it's finished.
func TestTailWaitsForAWholeEntry(t *testing.T) {
	dir := t.TempDir()
	day := "2026-12-04"
	at := time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local)
	line := func(s int, text string) string {
		return "[" + at.Add(time.Duration(s)*time.Second).Format(human.TsFormat) + "] " + text + "\n"
	}
	add := func(s string) {
		f, err := os.OpenFile(filepath.Join(dir, logstore.FilePrefix+day+logstore.RawExt), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	var got []logstore.RawEntry
	var pos []int64
	feed := func(_ string, p int64, e logstore.RawEntry) { got, pos = append(got, e), append(pos, p) }
	tl := &tail{day: day}

	trace, _ := logstore.TraceLine("scheduled", "8.8.8.8", 30, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 1}, {TTL: 2, IP: "8.8.8.8", RTTms: 9, Reached: true}})
	first, hops, _ := strings.Cut(line(1, trace), "\n")
	add(line(0, logstore.SleepLine()) + first + "\n")
	tl.read(dir, -1, feed)
	if len(got) != 1 || got[0].Kind != "SLEEP" {
		t.Fatalf("got %+v, want the SLEEP entry only", got)
	}
	resume := line(5, logstore.ResumeLine(4*time.Second))
	add(hops + resume[:10])
	tl.read(dir, -1, feed)
	if len(got) != 1 {
		t.Fatalf("got %d entries before the next one started", len(got))
	}
	if tl.pos() != pos[0]+int64(len(line(0, logstore.SleepLine()))) {
		t.Errorf("pos %d is not where the traceroute starts", tl.pos())
	}
	add(resume[10:])
	tl.read(dir, -1, feed)
	if len(got) != 2 || got[1].Kind != "TRACEROUTE" || len(got[1].More) != 2 {
		t.Fatalf("got %+v, want the traceroute with its 2 hops", got)
	}
	tl.read(dir, -1, feed)
	if len(got) != 3 || got[2].Kind != "RESUME" {
		t.Fatalf("got %+v: with nothing new, the RESUME entry is finished", got)
	}
	if tl.read(dir, -1, feed) || len(got) != 3 {
		t.Error("reading again gave more")
	}
}

// An entry that makes the analyser panic is skipped, and the analyser is
// rebuilt from the log without writing anything twice. Failing too often,
// it stops; the log is still read.
func TestLiveSurvivesAPanic(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	l := lg.live()
	bad := map[int64]bool{}
	feedHook = func(e logstore.RawEntry) {
		if bad[e.T.Unix()] {
			panic("test")
		}
	}
	osWarn = func(string) {}
	t.Cleanup(func() { feedHook, osWarn = nil, platform.LogWarn })

	lg.start()
	lg.rounds(30, true)
	lg.rounds(4, false)
	bad[lg.now.Unix()] = true
	lg.rounds(6, false)
	lg.back(30)
	l.poll()
	l.poll()
	if lg.count(lg.system, "WARNING the analyser failed on a PING line") != 1 {
		t.Fatalf("system log: %q", lg.system)
	}
	if n := lg.count(lg.events, "VERDICT internet dropout"); n != 1 {
		t.Errorf("%d verdicts after the rebuild, want 1: %q", n, lg.events)
	}
	if n := lg.recCount(l, "dropout"); n != 1 {
		t.Errorf("%d dropout records after the rebuild, want 1", n)
	}

	for range 2 {
		lg.rounds(1, true)
		bad[lg.now.Unix()] = true
	}
	lg.rounds(5, true)
	l.poll()
	l.poll()
	st := l.State(lg.now)
	if st.Stopped == "" || lg.count(lg.system, "WARNING ") != 3 {
		t.Fatalf("after 3 failures it should stop: %q, system log %q", st.Stopped, lg.system)
	}
	lg.rounds(5, true)
	l.poll() // reads on, quietly
}

// After midnight it follows yesterday's file too for a while: a traceroute
// that started before midnight is written there when it finishes.
func TestLiveFollowsYesterdayPastMidnight(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 23, 58, 0, 0, time.Local))
	l := lg.live()
	lg.start()
	lg.rounds(int(90*time.Second/lg.cfg.PingEvery), true) // to 23:59:30
	l.poll()
	traceAt := lg.now.Add(5 * time.Second)
	lg.rounds(int(60*time.Second/lg.cfg.PingEvery), true) // past midnight
	l.poll()
	if len(l.tails) != 2 {
		t.Fatalf("following %d files after midnight, want 2", len(l.tails))
	}
	trace, _ := logstore.TraceLine("scheduled", "8.8.8.8", 30, []netprobe.Hop{{TTL: 1, IP: "8.8.8.8", RTTms: 9, Reached: true}})
	lg.store.Raw(traceAt, trace)
	lg.now = lg.now.Add(time.Second)
	l.poll()
	l.poll()
	if lg.recCount(l, "trace") != 1 {
		t.Fatal("the traceroute written to yesterday's file after midnight was missed")
	}
	lg.now = lg.now.Add(3 * time.Minute)
	l.poll()
	if len(l.tails) != 1 || l.tails[0].day != lg.now.Format(human.DayFormat) {
		t.Errorf("still following yesterday's file 3 minutes after it went quiet")
	}
}

// A dropout's record waits for the traceroute the engine started when it
// began (written when it finishes), and says how far that traceroute got.
func TestDropoutWaitsForItsTraceroute(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	l := lg.live()
	lg.start()
	lg.rounds(30, true)
	lg.rounds(1, false)
	since := lg.now
	lg.rounds(lg.cfg.DropAfter-1, false)
	lg.store.Raw(lg.now, logstore.DropoutLine(lg.cfg.DropAfter, since, []string{"traceroute to 8.8.8.8"}))
	traceAt := lg.now
	lg.rounds(10, false)
	lg.rounds(1, true)
	lg.store.Raw(lg.now, logstore.RestoredLine([]string{"8.8.8.8"}, []string{"public IP check"}, nil))
	lg.store.Raw(lg.now, logstore.PublicIPLine("203.0.113.7", ""))
	lg.rounds(5, true)
	l.poll()
	l.poll()
	if lg.count(lg.events, "VERDICT internet dropout") != 1 {
		t.Fatalf("the verdict should be written when the dropout ends: %q", lg.events)
	}
	if lg.recCount(l, "dropout") != 0 {
		t.Fatal("the dropout's record was written before its traceroute finished")
	}
	trace, _ := logstore.TraceLine("dropout", "8.8.8.8", 30, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 1}, {TTL: 2}, {TTL: 3, IP: "203.0.113.1", RTTms: 8}})
	lg.store.Raw(traceAt, trace)
	lg.rounds(2, true)
	l.poll()
	l.poll()
	var got *logstore.Rec
	recent := l.State(lg.now).Recent
	for i, r := range recent {
		if r.Type == "dropout" {
			got = &recent[i]
		}
	}
	if got == nil || len(got.Hops) != 3 || !strings.Contains(got.Verdict, "got as far as hop 3 (203.0.113.1)") {
		t.Fatalf("the dropout's record should carry its traceroute: %+v", got)
	}
}

// A dropout's evidence says what the public IP checks either side of it
// found (#92). A check that started during the dropout doesn't count as the
// one after it, and with no check after it the record waits 90 s at most.
func TestDropoutPublicIPBeforeAndAfter(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	l := lg.live()
	lg.start()
	lg.rounds(5, true)
	lg.store.Raw(lg.now, logstore.PublicIPLine("203.0.113.7", ""))
	before := lg.now.Format("15:04:05")
	lg.rounds(25, true)
	lg.rounds(10, false)
	during := lg.now
	lg.rounds(1, true)
	lg.store.Raw(during, logstore.PublicIPLine("", "timed out")) // started during the dropout, written after it
	lg.store.Raw(lg.now, logstore.PublicIPLine("203.0.113.9", ""))
	after := lg.now.Format("15:04:05")
	lg.rounds(5, true)
	l.poll()
	l.poll()
	drops := func() []logstore.Rec {
		var out []logstore.Rec
		for _, r := range l.State(lg.now).Recent {
			if r.Type == "dropout" {
				out = append(out, r)
			}
		}
		return out
	}
	want := "public IP 203.0.113.7 before (checked " + before + "), 203.0.113.9 after (checked " + after + ")"
	if d := drops(); len(d) != 1 || !strings.HasSuffix(d[0].Evidence, "; "+want) {
		t.Fatalf("want evidence ending %q: %+v", want, d)
	}

	lg.rounds(10, false)
	lg.rounds(60, true) // no check after it
	l.poll()
	l.poll()
	if n := len(drops()); n != 1 {
		t.Fatalf("%d dropout records 60 s after the second ended, want 1: it waits for the check", n)
	}
	lg.rounds(35, true)
	l.poll()
	l.poll()
	if d := drops(); len(d) != 2 || strings.Contains(d[0].Evidence+d[1].Evidence, "unchanged") {
		t.Fatalf("after 90 s the second dropout's record should be out, without a public IP: %+v", d)
	}
}

// Results held apart while the network is identified (#118): the live
// analyser reads every line once, in the hold and after it's brought back,
// past midnight, and when it fails on a line there.
func TestLiveThroughHolds(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 23, 50, 0, 0, time.Local))
	fed := map[time.Time]int{}
	bad := time.Time{}
	feedHook = func(e logstore.RawEntry) {
		if e.Kind == "PING" {
			fed[e.T]++
		}
		if e.T.Equal(bad) {
			panic("a line it can't take")
		}
	}
	warn := osWarn
	osWarn = func(string) {}
	t.Cleanup(func() { feedHook, osWarn = nil, warn })
	l := lg.live()
	lg.start()
	first := lg.now
	hold := filepath.Join(t.TempDir(), "hold")
	drops := 0
	for i := range 8 {
		lg.rounds(20, true)
		if i%2 == 0 {
			l.poll()
		}
		os.MkdirAll(hold, 0o750)
		lg.store.StartHold(hold, lg.now.Add(time.Second))
		l.Hold(hold)
		lg.rounds(10, true)
		if i%3 == 0 {
			l.poll()
		}
		lg.rounds(10, false)
		drops++
		lg.back(30 + i)
		if i%3 == 1 {
			l.poll()
			l.poll()
			if n := l.State(lg.now).Dropouts; n != drops {
				t.Errorf("hold %d: %d dropouts live, want %d", i, n, drops)
			}
		}
		lg.rounds(60, true)
		if err := l.EndHold(func() (map[string]int64, error) { return lg.store.EndHold(logstore.MergeText{}) }); err != nil {
			t.Fatal(err)
		}
	}
	lg.rounds(20, true)
	l.poll()
	l.Stop()
	for at := first.Add(lg.cfg.PingEvery); !at.After(lg.now); at = at.Add(lg.cfg.PingEvery) {
		if n := fed[at.Truncate(time.Second)]; n != 1 {
			t.Errorf("the round at %s was read %d times", at.Format("15:04:05"), n)
		}
	}
	if n := l.State(lg.now).Dropouts; n != drops {
		t.Errorf("%d dropouts, want %d", n, drops)
	}

	// Failing on a held line rebuilds it from the log, held lines included.
	lg.store.StartHold(hold, lg.now.Add(time.Second))
	os.MkdirAll(hold, 0o750)
	l.Hold(hold)
	lg.rounds(5, false)
	bad = lg.now.Add(lg.cfg.PingEvery)
	lg.rounds(5, false)
	l.poll()
	l.poll()
	if !l.State(lg.now).Internet.Down {
		t.Error("rebuilt during a hold, it lost the dropout going on")
	}
}
