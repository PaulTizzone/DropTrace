// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The labels under a chart fit its period, and never run into each other.
func TestAxisLabels(t *testing.T) {
	useZone(t, "Australia/Sydney")
	for _, c := range []struct{ from, to, want string }{
		{"2026-12-28 19:10", "2026-12-28 20:10", "19:10 19:15 19:20 19:25 19:30 19:35 19:40 19:45 19:50 19:55 20:00 20:05 20:10"},
		{"2026-12-27 15:30", "2026-12-28 15:30", "16:00 18:00 20:00 22:00 00:00 02:00 04:00 06:00 08:00 10:00 12:00 14:00"},
		{"2026-12-10 00:00", "2026-12-13 00:00", "00:00 06:00 12:00 18:00 00:00 06:00 12:00 18:00 00:00 06:00 12:00 18:00 00:00"},
		{"2026-12-22 00:00", "2026-12-29 00:00", "Tue 22 Wed 23 Thu 24 Fri 25 Sat 26 Sun 27 Mon 28"},
		{"2026-10-01 00:00", "2026-12-29 00:00", "5 Oct 12 Oct 19 Oct 26 Oct 2 Nov 9 Nov 16 Nov 23 Nov 30 Nov 7 Dec 14 Dec 21 Dec 28 Dec"},
		{"2025-12-10 00:00", "2026-12-29 00:00", "Dec Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec"},
	} {
		from, to := localAt(c.from), localAt(c.to)
		ls := axisLabels(periodUnit(from, to), from.Unix(), to.Unix(), func(t int64) float64 {
			return 460 * float64(t-from.Unix()) / float64(to.Unix()-from.Unix())
		})
		var got []string
		for _, l := range ls {
			got = append(got, l.text)
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s to %s:\n got %s\nwant %s", c.from, c.to, s, c.want)
		}
		if !fits(ls, 7) {
			t.Errorf("%s to %s: labels overlap", c.from, c.to)
		}
	}
	// Too many to fit: every so many of them.
	var all []axisLabel
	for i := range 60 {
		all = append(all, axisLabel{float64(i) * 7, "Mon 28"})
	}
	if ls := everyFit(all, 7); len(ls) < 5 || len(ls) > 20 || !fits(ls, 7) {
		t.Errorf("%d labels of 60", len(ls))
	}
}

// The points can run past the report's end: midnight there starts a day the
// report doesn't cover.
func TestChartMarksEnd(t *testing.T) {
	useZone(t, "Australia/Sydney")
	rep := &Report{Unit: UnitHour, From: localAt("2026-12-10 00:00").Unix(), To: localAt("2026-12-12 00:00").Unix(), Step: 600}
	for u := rep.From - 300; u < rep.To+600; u += rep.Step {
		rep.Series = append(rep.Series, Point{T: u})
	}
	if s := marksAlt(rep.Unit, chartMarks(rep)); s != " A new day starts at: Thu 10 Dec, Fri 11 Dec." {
		t.Errorf("marks: %q", s)
	}
	if chartMarks(&Report{Unit: UnitDay}) != nil {
		t.Error("marks with no points")
	}
}

func TestDurAxis(t *testing.T) {
	for _, c := range []struct {
		v    float64
		want string
	}{{0, "0 15s 30s 45s 1m"}, {61, "0 30s 1m 1.5m 2m"}, {1200, "0 5m 10m 15m 20m"}, {3601, "0 30m 1h 1.5h 2h"}, {5 * 3600, "0 2h 4h 6h 8h"}, {86400 * 9, "0 3d 6d 9d 12d"}} {
		var got []string
		for i := range 5 {
			got = append(got, durLabel(durStep(c.v)*float64(i)))
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%v: %s, want %s", c.v, s, c.want)
		}
	}
}

// The fault summary's hours and bars come from the dropouts' own times, not
// the charts' points, which are hours apart over a long period.
func TestFaultSummaryBars(t *testing.T) {
	useZone(t, "Australia/Sydney")
	from, to := localAt("2026-12-10 00:00").Unix(), localAt("2026-12-12 00:00").Unix()
	d := localAt("2026-12-10 20:50").Unix()
	rep := &Report{Unit: UnitHour, From: from, To: to, Generated: to, AsAt: to, Step: 6 * 3600, Bars: newBars(UnitHour, from, to),
		Series: []Point{{T: localAt("2026-12-10 18:00").Unix(), Has: true, Down: 1200}},
		Events: []logstore.Rec{{Type: "dropout", ID: "1", Start: d, End: d + 1200}}}
	fs := faultSummary(rep, reportIncidents(rep))
	if fs.HourDown[20] != 600 || fs.HourDown[21] != 600 || fs.HourDown[18] != 0 || fs.HourInc[20] != 1 || fs.BarInc[20] != 1 {
		t.Errorf("hours %v, incidents %v, bars %v", fs.HourDown, fs.HourInc, fs.BarInc)
	}
	if want := "Thu 10 Dec, 20:00-21:00: 10m 0s down, 1 incident"; len(fs.Worst) != 2 || fs.Worst[0] != want {
		t.Errorf("worst %q", fs.Worst)
	}
	fillBars(rep.Bars, nil, rep.Events, from, to, to)
	rep.Bars[0].MonitoredSec = 3600
	want := "Chart: time down by hour, 2026-12-10 00:00 to 2026-12-11 23:00. 2026-12-10 20:00 10m 0s, 2026-12-10 21:00 10m 0s; none in any other hour. " +
		"No data in 47 of the 48 hours. Medium or worse incidents that started in each hour: 2026-12-10 20:00 1."
	if got := barAlt(rep, fs.BarInc); got != want {
		t.Errorf("barAlt = %q\nwant %q", got, want)
	}
}
