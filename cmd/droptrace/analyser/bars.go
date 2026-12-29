// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The period's bars (#129): its totals by hour, day, week or month, whichever
// suits its length. The dashboard, the PDF, summary.txt and the AI export all
// use these, so they can't differ. They're calendar hours, days, weeks (from
// Monday) and months in the logs' time zone, across daylight saving changes.

// The units, as Report.Unit has them.
const (
	UnitHour  = "hour"
	UnitDay   = "day"
	UnitWeek  = "week"
	UnitMonth = "month"
)

// UnitHead heads the table's first column.
var UnitHead = map[string]string{UnitHour: "Hour", UnitDay: "Day", UnitWeek: "Week from", UnitMonth: "Month"}

// Bar is one hour, day, week or month of the period.
type Bar struct {
	Start   int64  `json:"start"`          // where the calendar hour, day, week or month starts
	End     int64  `json:"end"`            // and ends
	Name    string `json:"name"`           // "2026-12-04 14:00", "2026-12-04" (a day, or a week's Monday) or "2026-12"
	Label   string `json:"label"`          // under the chart: "14:00", "Fri 4", "7 Dec" or "Dec"
	Mark    string `json:"mark,omitempty"` // a new day, week, month or year starts with it: what the chart says above its dashed line
	Hour    int    `json:"hour"`           // an hour's hour of the day, for picking which labels fit
	Partial bool   `json:"partial,omitempty"`

	Dropouts     int     `json:"dropouts"` // those that began in it
	DownSec      float64 `json:"down_sec"` // the part of each dropout that fell in it
	UptimePct    float64 `json:"uptime_pct"`
	MonitoredSec float64 `json:"monitored_sec"` // 0: no data
	AvgLatency   float64 `json:"avg_latency"`
	Loss         float64 `json:"loss"`
	Jitter       float64 `json:"jitter"`
	DegradedMin  int     `json:"degraded_min"`
}

// axisMark is where a chart along time has a dashed line: a new day, week,
// month or year, with what's written above it.
type axisMark struct {
	t    int64
	text string
}

// periodUnit is the unit that suits a period: hours up to 3 days, days up to
// 31, weeks up to 183, then months.
func periodUnit(from, to time.Time) string {
	switch {
	case !to.After(from.AddDate(0, 0, 3)):
		return UnitHour
	case !to.After(from.AddDate(0, 0, 31)):
		return UnitDay
	case !to.After(from.AddDate(0, 0, 183)):
		return UnitWeek
	}
	return UnitMonth
}

// unitStart is the start of the hour, day, week or month t is in.
func unitStart(unit string, t time.Time) time.Time {
	y, m, d := t.Date()
	switch unit {
	case UnitHour:
		return time.Unix(t.Unix()-int64(t.Minute()*60+t.Second()), 0)
	case UnitWeek:
		return time.Date(y, m, d-(int(t.Weekday())+6)%7, 0, 0, 0, 0, t.Location())
	case UnitMonth:
		return time.Date(y, m, 1, 0, 0, 0, 0, t.Location())
	}
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// unitNext is the start of the one after the one starting at t.
func unitNext(unit string, t time.Time) time.Time {
	y, m, d := t.Date()
	switch unit {
	case UnitHour:
		// Clocks change by a whole hour nearly everywhere; by half of one
		// (Lord Howe Island) the hour it happens in is longer or shorter.
		n := t.Add(time.Hour)
		if n.Minute() == 0 {
			return n
		}
		if back := n.Add(-time.Duration(n.Minute()) * time.Minute); back.After(t) && back.Minute() == 0 {
			return back
		}
		if n.Hour() == t.Hour() {
			return n.Add(time.Duration(60-n.Minute()) * time.Minute)
		}
		return n
	case UnitWeek:
		return time.Date(y, m, d+7, 0, 0, 0, 0, t.Location())
	case UnitMonth:
		return time.Date(y, m+1, 1, 0, 0, 0, 0, t.Location())
	}
	return time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
}

// markUnit is what a chart's dashed lines separate: days between hours, weeks
// between days, months between weeks, years between months.
var markUnit = map[string]string{UnitHour: UnitDay, UnitDay: UnitWeek, UnitWeek: UnitMonth}

// markText is what's written above the dashed line where t's day, week,
// month or year starts.
func markText(unit string, t time.Time) string {
	switch unit {
	case UnitHour:
		return t.Format("Mon 2 Jan")
	case UnitDay: // a Monday, as the bar's own label says
		return t.Format("2 Jan")
	case UnitWeek:
		return t.Format("Jan 2006")
	}
	return t.Format("2006")
}

// axisMarks are the dashed lines inside a period, for a chart along time.
func axisMarks(unit string, from, to int64) []axisMark {
	step := func(t time.Time) time.Time {
		if unit == UnitMonth {
			return time.Date(t.Year()+1, 1, 1, 0, 0, 0, 0, t.Location())
		}
		return unitNext(markUnit[unit], unitStart(markUnit[unit], t))
	}
	var out []axisMark
	for t := step(time.Unix(from, 0)); t.Unix() < to; t = step(t) {
		out = append(out, axisMark{t.Unix(), markText(unit, t)})
	}
	return out
}

// newBars are the period's bars, from its first day with a log, with nothing
// in them yet.
func newBars(unit string, from, to int64) []Bar {
	var bars []Bar
	marks := axisMarks(unit, from, to)
	for t := unitStart(unit, time.Unix(from, 0)); t.Unix() < to; {
		next := unitNext(unit, t)
		b := Bar{Start: t.Unix(), End: next.Unix(), Hour: t.Hour(), Partial: t.Unix() < from || next.Unix() > to}
		switch unit {
		case UnitHour:
			b.Name, b.Label = t.Format("2006-01-02 15:04"), t.Format("15:04")
		case UnitDay:
			b.Name, b.Label = t.Format(human.DayFormat), t.Format("Mon 2")
		case UnitWeek:
			b.Name, b.Label = t.Format(human.DayFormat), t.Format("2 Jan")
		case UnitMonth:
			b.Name, b.Label = t.Format("2006-01"), t.Format("Jan")
		}
		// The first bar says the date too, so a chart with no dashed line in
		// it still does. A week is marked when it's the first to start in a month.
		if len(bars) == 0 {
			b.Mark = markText(unit, time.Unix(max(from, b.Start), 0))
		}
		for len(marks) > 0 && marks[0].t <= b.Start {
			if len(bars) > 0 {
				b.Mark = marks[0].text
			}
			marks = marks[1:]
		}
		// An hour the clocks go back over comes twice: say which each is.
		if n := len(bars); n > 0 && bars[n-1].Name == b.Name {
			b.Name += t.Format(" MST")
			bars[n-1].Name += time.Unix(bars[n-1].Start, 0).Format(" MST")
		}
		bars = append(bars, b)
		t = next
	}
	return bars
}

// barAt is the bar t is in, or the nearest end's.
func barAt(bars []Bar, t int64) int {
	lo, hi := 0, len(bars)-1
	for lo < hi {
		if mid := (lo + hi + 1) / 2; bars[mid].Start <= t {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// fillBars adds up each bar's minutes and dropouts. f to t is the report's
// period, now when it was made (a dropout still going has lasted until then).
func fillBars(bars []Bar, mins, events []logstore.Rec, f, t, now int64) {
	if len(bars) == 0 {
		return
	}
	sums := make([]bucket, len(bars))
	for _, r := range mins {
		i := barAt(bars, r.U)
		bars[i].MonitoredSec += 60
		if r.Deg != "" {
			bars[i].DegradedMin++
		}
		sums[i].addStat(r.I)
	}
	for _, e := range events {
		if e.Type != "dropout" {
			continue
		}
		end := e.End
		if end == 0 {
			end = now
		}
		bars[barAt(bars, e.Start)].Dropouts++
		for i := barAt(bars, max(e.Start, f)); i < len(bars) && bars[i].Start < end; i++ {
			bars[i].DownSec += float64(overlap(max(e.Start, f), min(end, t), bars[i].Start, bars[i].End))
		}
	}
	for i := range bars {
		b, s := &bars[i], &sums[i]
		if s.recv > 0 {
			b.AvgLatency = human.Round1(s.latSum / float64(s.recv))
		}
		if s.sent > 0 {
			b.Loss = human.Round2(human.Pct(s.sent-s.recv, s.sent))
		}
		if s.jitN > 0 {
			b.Jitter = human.Round1(s.jitSum / float64(s.jitN))
		}
		if b.MonitoredSec > 0 {
			b.UptimePct = human.Round3(max(0, b.MonitoredSec-b.DownSec) * 100 / b.MonitoredSec)
		}
	}
}

// title is a bar's name in a table, saying when the period has only part of it.
func (b *Bar) title() string {
	if b.Partial {
		return b.Name + " (part)"
	}
	return b.Name
}
