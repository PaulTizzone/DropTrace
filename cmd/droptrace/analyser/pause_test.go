// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// pauseLog is a log with an hour up, then 5 missed rounds, then a pause: with
// the SLEEP and RESUME lines Windows gives, or only a gap in the pings, as on
// Linux. The clock is where the pause ends.
func pauseLog(t *testing.T, notice bool, asleep time.Duration) (lg *liveLog, from, last time.Time) {
	t.Helper()
	lg = newLiveLog(t, time.Date(2026, 12, 4, 20, 0, 0, 0, time.Local))
	lg.start()
	lg.rounds(3600, true)
	lg.rounds(5, false)
	last = lg.now
	if notice {
		lg.store.Raw(lg.now, logstore.SleepLine())
	}
	lg.now = lg.now.Add(asleep)
	if notice {
		lg.store.Raw(lg.now, logstore.ResumeLine(asleep))
	}
	return lg, last.Add(-4 * time.Second), last
}

func pick(events []logstore.Rec, typ string) []logstore.Rec {
	var out []logstore.Rec
	for _, e := range events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func eachPause(t *testing.T, f func(t *testing.T, notice bool)) {
	t.Run("sleep notice", func(t *testing.T) { f(t, true) })
	t.Run("gap", func(t *testing.T) { f(t, false) })
}

// A dropout going on when the computer sleeps ends at the last ping before
// it: the sleep, here overnight, isn't time down (#125).
func TestDropoutBeforeSleep(t *testing.T) {
	eachPause(t, func(t *testing.T, notice bool) {
		lg, from, last := pauseLog(t, notice, 14*time.Hour)
		lg.rounds(4, false) // Wi-Fi reconnecting
		lg.rounds(3600, true)
		rep := BuildReport(lg.cfg, lg.store, from.Add(-2*time.Hour), lg.now.Add(time.Second), nil)
		if rep.Totals.Dropouts != 1 || rep.Totals.DownSec > 5 || rep.Totals.UptimePct < 99.9 || rep.Totals.LongestSec > 5 {
			t.Errorf("totals: %+v", rep.Totals)
		}
		for _, typ := range []string{"dropout", "incident"} {
			es := pick(rep.Events, typ)
			if len(es) != 1 || es[0].Start != from.Unix() || es[0].End != last.Unix() {
				t.Fatalf("%s: %s, want one from %s to %s", typ, evList(es), from, last)
			}
		}
		if v := pick(rep.Events, "dropout")[0].Verdict; !strings.Contains(v, "Monitoring paused while it was still down (the last ping was at "+last.Format("15:04:05")+")") {
			t.Errorf("the verdict doesn't say why it ended: %s", v)
		}
		// Joined up from its days, the log gives what one reading does.
		_, whole := readWhole(lg.cfg, []string{"2026-12-04", "2026-12-05"})
		if got, want := pick(rep.Events, "dropout"), pick(whole, "dropout"); !reflect.DeepEqual(got, want) {
			t.Errorf("by day: %+v\nwhole: %+v", got, want)
		}
	})
}

// Still down a minute after waking is a second dropout, from the first ping
// counted.
func TestDropoutEitherSideOfSleep(t *testing.T) {
	eachPause(t, func(t *testing.T, notice bool) {
		lg, from, last := pauseLog(t, notice, 14*time.Hour)
		woke := lg.now
		lg.rounds(300, false)
		lg.back(120)
		rep := BuildReport(lg.cfg, lg.store, from.Add(-2*time.Hour), lg.now.Add(time.Second), nil)
		ds := pick(rep.Events, "dropout")
		if len(ds) != 2 || ds[0].End != last.Unix() {
			t.Fatalf("dropouts: %s", evList(ds))
		}
		if s := ds[1].Start - woke.Unix(); s < 59 || s > 62 {
			t.Errorf("the second starts %d s after waking, want about 60", s)
		}
		if ds[1].End != woke.Add(301*time.Second).Unix() || rep.Totals.DownSec > 250 {
			t.Errorf("the second: %s; down for %v s in all", evList(ds[1:]), rep.Totals.DownSec)
		}
	})
}

// Failing checks end at the pause too, also when a check that started before
// it is only written after it, or one after it comes before the first round.
func TestOutagesEndAtPause(t *testing.T) {
	eachPause(t, func(t *testing.T, notice bool) {
		lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
		failed := logstore.ChecksLine("DNS", []logstore.Check{{Label: "example.com via 1.1.1.1", Err: "timed out"}})
		lg.start()
		lg.rounds(700, true)
		lg.store.Raw(lg.now, failed)
		began := lg.now
		lg.rounds(20, true)
		last := lg.now
		if notice {
			lg.store.Raw(lg.now, logstore.SleepLine())
		}
		lg.now = lg.now.Add(3 * time.Hour)
		if notice {
			lg.store.Raw(lg.now, logstore.ResumeLine(3*time.Hour))
		}
		woke := lg.now
		lg.store.Raw(woke, failed)
		lg.store.Raw(last, failed)
		lg.rounds(30, true)
		lg.store.Raw(lg.now, logstore.ChecksLine("DNS", []logstore.Check{{Label: "example.com via 1.1.1.1", OK: true, Ms: 9}}))
		lg.rounds(90, true)
		_, events := readWhole(lg.cfg, []string{"2026-12-04"})
		es := pick(events, "dns")
		if len(es) != 2 || es[0].Start != began.Unix() || es[0].End != last.Unix() || es[1].Start != woke.Unix() || es[1].End != woke.Add(30*time.Second).Unix() {
			t.Errorf("DNS outages: %s", evList(es))
		}
		for _, in := range pick(events, "incident") {
			if in.Dur > 120 {
				t.Errorf("an incident covers the pause: %s", evList([]logstore.Rec{in}))
			}
		}
	})
}

// The running analyser ends it as soon as the log goes on, and counts nothing
// for the pause.
func TestLiveDropoutBeforeSleep(t *testing.T) {
	eachPause(t, func(t *testing.T, notice bool) {
		lg, _, _ := pauseLog(t, notice, 2*time.Hour)
		l := lg.live()
		lg.rounds(2, true)
		l.poll()
		s := l.State(lg.now)
		if len(s.Open) != 0 || len(s.Incidents) != 0 || s.Internet.Down || s.Dropouts != 1 || s.DropoutSecs > 5 {
			t.Errorf("open %s, incidents %s, %d dropouts of %v s", evList(s.Open), evList(s.Incidents), s.Dropouts, s.DropoutSecs)
		}
	})
}
