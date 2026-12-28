// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// useZone sets time.Local for the rest of a test.
func useZone(t *testing.T, name string) {
	t.Helper()
	z, err := time.LoadLocation(name)
	if err != nil {
		t.Skip(err)
	}
	was := time.Local
	time.Local = z
	t.Cleanup(func() { time.Local = was })
}

func localAt(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

// Each limit, and just over it (#129).
func TestPeriodUnit(t *testing.T) {
	useZone(t, "Australia/Sydney")
	from := localAt("2026-03-20 09:30") // the clocks go back on 5 April
	for _, c := range []struct {
		days int
		over time.Duration
		want string
	}{{0, time.Hour, UnitHour}, {3, 0, UnitHour}, {3, time.Second, UnitDay}, {31, 0, UnitDay}, {31, time.Second, UnitWeek},
		{183, 0, UnitWeek}, {183, time.Second, UnitMonth}, {400, 0, UnitMonth}} {
		if got := periodUnit(from, from.AddDate(0, 0, c.days).Add(c.over)); got != c.want {
			t.Errorf("%d days and %v: %s, not %s", c.days, c.over, got, c.want)
		}
	}
}

func barNames(bars []Bar) (names, marks []string) {
	for _, b := range bars {
		names = append(names, b.Name)
		if b.Mark != "" {
			marks = append(marks, b.Label+"="+b.Mark)
		}
	}
	return names, marks
}

// Calendar hours, days, weeks and months, with their marks, right across
// both daylight saving changes.
func TestBarsCalendar(t *testing.T) {
	for _, c := range []struct {
		zone, unit, from, to string
		n                    int
		first, last          string
		marks                string
	}{
		{"Australia/Sydney", UnitHour, "2026-12-03 22:30", "2026-12-04 02:00", 4, "2026-12-03 22:00", "2026-12-04 01:00", "22:00=Thu 3 Dec 00:00=Fri 4 Dec"},
		{"Australia/Sydney", UnitHour, "2026-04-05 00:00", "2026-04-06 00:00", 25, "2026-04-05 00:00", "2026-04-05 23:00", "00:00=Sun 5 Apr"},
		{"Australia/Sydney", UnitHour, "2026-10-04 00:00", "2026-10-05 00:00", 23, "2026-10-04 00:00", "2026-10-04 23:00", "00:00=Sun 4 Oct"},
		{"Australia/Adelaide", UnitHour, "2026-12-04 10:10", "2026-12-04 12:10", 3, "2026-12-04 10:00", "2026-12-04 12:00", "10:00=Fri 4 Dec"},
		{"Australia/Lord_Howe", UnitHour, "2026-04-05 00:00", "2026-04-05 04:00", 4, "2026-04-05 00:00", "2026-04-05 03:00", "00:00=Sun 5 Apr"},
		{"Australia/Lord_Howe", UnitHour, "2026-10-04 00:00", "2026-10-04 04:00", 4, "2026-10-04 00:00", "2026-10-04 03:00", "00:00=Sun 4 Oct"},
		{"Australia/Sydney", UnitDay, "2026-12-01 09:00", "2026-12-15 09:00", 15, "2026-12-01", "2026-12-15", "Tue 1=1 Dec Mon 7=7 Dec Mon 14=14 Dec"},
		{"Australia/Sydney", UnitWeek, "2026-09-30 00:00", "2026-12-04 00:00", 10, "2026-09-28", "2026-11-30", "28 Sep=Sep 2026 5 Oct=Oct 2026 2 Nov=Nov 2026"},
		{"Australia/Sydney", UnitMonth, "2026-05-10 00:00", "2027-02-02 00:00", 10, "2026-05", "2027-02", "May=2026 Jan=2027"},
	} {
		t.Run(c.zone+" "+c.unit+" "+c.from, func(t *testing.T) {
			useZone(t, c.zone)
			bars := newBars(c.unit, localAt(c.from).Unix(), localAt(c.to).Unix())
			names, marks := barNames(bars)
			if len(bars) != c.n || names[0] != c.first || names[len(names)-1] != c.last || strings.Join(marks, " ") != c.marks {
				t.Errorf("%d bars\n%s\nmarks %s", len(bars), strings.Join(names, "\n"), strings.Join(marks, " "))
			}
			seen := map[string]bool{}
			for i, b := range bars {
				if i > 0 && b.Start != bars[i-1].End || b.End <= b.Start {
					t.Errorf("bar %d runs from %d to %d, after one ending at %d", i, b.Start, b.End, bars[max(0, i-1)].End)
				}
				if seen[b.Name] {
					t.Errorf("two bars called %s", b.Name)
				}
				seen[b.Name] = true
				if want := b.Start < localAt(c.from).Unix() || b.End > localAt(c.to).Unix(); b.Partial != want {
					t.Errorf("%s: partial = %v", b.Name, b.Partial)
				}
			}
		})
	}
	useZone(t, "Australia/Sydney")
	names, _ := barNames(newBars(UnitHour, localAt("2026-04-05 01:00").Unix(), localAt("2026-04-05 04:00").Unix()))
	if got := strings.Join(names, ", "); got != "2026-04-05 01:00, 2026-04-05 02:00 AEDT, 2026-04-05 02:00 AEST, 2026-04-05 03:00" {
		t.Errorf("the hour that comes twice: %s", got)
	}
}

// A long dropout's time is split at each bar's edges, and it's counted once,
// where it began; an hour with nothing monitored has no figures.
func TestBarsSplitDowntime(t *testing.T) {
	useZone(t, "Australia/Sydney")
	f, to := localAt("2026-12-04 08:30").Unix(), localAt("2026-12-04 14:00").Unix()
	bars := newBars(UnitHour, f, to)
	var mins []logstore.Rec
	for u := f; u < to; u += 60 {
		if h := time.Unix(u, 0).Hour(); h != 13 {
			mins = append(mins, logstore.Rec{K: "m", U: u, I: &logstore.Stat{Sent: 60, Recv: 57, Avg: 10}})
		}
	}
	drop := func(a, b string) logstore.Rec {
		r := logstore.Rec{Type: "dropout", Start: localAt("2026-12-04 " + a).Unix()}
		if b != "" {
			r.End = localAt("2026-12-04 " + b).Unix()
		}
		return r
	}
	fillBars(bars, mins, []logstore.Rec{drop("08:00", "08:40"), drop("09:50", "11:10"), {Type: "ipv6", Start: f, End: to}, drop("12:55", "")}, f, to, localAt("2026-12-04 12:58").Unix())
	want := []struct {
		drops int
		down  float64
		mon   float64
	}{{1, 600, 1800}, {1, 600, 3600}, {0, 3600, 3600}, {0, 600, 3600}, {1, 180, 3600}, {0, 0, 0}}
	for i, w := range want {
		if b := bars[i]; b.Dropouts != w.drops || b.DownSec != w.down || b.MonitoredSec != w.mon {
			t.Errorf("%s: %d dropouts, %vs down, %vs monitored; want %+v", b.Name, b.Dropouts, b.DownSec, b.MonitoredSec, w)
		}
	}
	if b := bars[2]; b.UptimePct != 0 || b.Loss != 5 || b.AvgLatency != 10 {
		t.Errorf("figures: %+v", b)
	}
}
