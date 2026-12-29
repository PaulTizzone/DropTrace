// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"math"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// The PDF charts' time axis, and its chart of time down by hour, day, week or
// month (#130). Both have a grey dashed line where a new day, week, month or
// year starts, with its date on top, and leave out labels that would run into
// each other.

// markRow is the room above a chart for the dates of its dashed lines.
const markRow = 9.0

// markNote says what a report's grey dashed lines are.
var markNote = map[string]string{
	UnitHour:  "Grey dashed lines: midnight.",
	UnitDay:   "Grey dashed lines: Mondays.",
	UnitWeek:  "Grey dashed lines: new months.",
	UnitMonth: "Grey dashed lines: new years.",
}

// newUnit is what a unit's dashed lines start.
func newUnit(unit string) string {
	if unit == UnitMonth {
		return "year"
	}
	return markUnit[unit]
}

// drawnMark is a dashed line at x; the first only has its text when the
// chart starts partway through a day, week, month or year.
type drawnMark struct {
	x    float64
	text string
	line bool
}

// marks draws the dashed lines over a plot, and the dates that fit above it.
func (p *pdf) marks(ms []drawnMark, top, right, h float64) {
	const size = 7.0
	for i, m := range ms {
		x := m.x
		if m.line {
			for y := top - markRow; y < top+h; y += 3.5 {
				p.line(x, y, x, math.Min(y+2, top+h), 0.6, cMuted)
			}
			x += 3
		}
		next := right
		if i+1 < len(ms) {
			next = ms[i+1].x - 2
		}
		if x+textWidth(m.text, size, "F2") <= next {
			p.text(x, top-3, size, "F2", cMuted, m.text)
		}
	}
}

// axisLabel is a label under a chart, centred on x.
type axisLabel struct {
	x    float64
	text string
}

// fits says whether labels leave a gap between each other.
func fits(ls []axisLabel, size float64) bool {
	for i := 1; i < len(ls); i++ {
		if ls[i].x-textWidth(ls[i].text, size, "F1")/2 < ls[i-1].x+textWidth(ls[i-1].text, size, "F1")/2+5 {
			return false
		}
	}
	return true
}

// labels draws the labels under a plot, those that stay within it.
func (p *pdf) labels(ls []axisLabel, y, left, right float64) {
	const size = 7.0
	for _, l := range ls {
		w := textWidth(l.text, size, "F1")
		if l.x-w/2 >= left-12 && l.x+w/2 <= right+4 {
			p.text(l.x-w/2, y, size, "F1", cMuted, l.text)
		}
	}
}

// chartAxis draws a line chart's dashed lines and the labels under it.
func (p *pdf) chartAxis(rep *Report, x, top, w, h float64) {
	from := rep.Series[0].T
	to := from + int64(len(rep.Series))*rep.Step
	at := func(t int64) float64 { return x + w*float64(t-from)/float64(to-from) }
	// The date the chart starts on is the report's own: its first point can
	// begin a little earlier.
	ms := []drawnMark{{x: x, text: markText(rep.Unit, time.Unix(max(from, rep.From), 0))}}
	for _, m := range chartMarks(rep) {
		ms = append(ms, drawnMark{x: at(m.t), text: m.text, line: true})
	}
	p.marks(ms, top, x+w, h)
	p.labels(axisLabels(rep.Unit, from, to, at), top+h+9, x, x+w)
}

// chartMarks are the dashed lines in the charts of the report's points, which
// can run a few minutes past its end.
func chartMarks(rep *Report) []axisMark {
	if len(rep.Series) == 0 {
		return nil
	}
	return axisMarks(rep.Unit, rep.Series[0].T, min(rep.To, rep.Series[len(rep.Series)-1].T+rep.Step))
}

// axisLabels are the labels under a chart from from to to: times, days, each
// week's Monday or months, as many as fit. A time or a Monday is where it
// starts; a day or a month is in its middle.
func axisLabels(unit string, from, to int64, at func(int64) float64) []axisLabel {
	const size = 7.0
	if unit == UnitHour {
		var ls []axisLabel
		for _, every := range []int64{5, 10, 15, 30, 60, 120, 180, 240, 360, 720, 1440} { // minutes
			ls = nil
			for t := (from + 299) / 300 * 300; t <= to; t += 300 {
				if c := time.Unix(t, 0); int64(c.Hour()*60+c.Minute())%every == 0 {
					ls = append(ls, axisLabel{at(t), c.Format("15:04")})
				}
			}
			if len(ls) <= 13 && fits(ls, size) {
				break
			}
		}
		return ls
	}
	format := map[string]string{UnitDay: "Mon 2", UnitWeek: "2 Jan", UnitMonth: "Jan"}[unit]
	var all []axisLabel
	for t := unitStart(unit, time.Unix(from, 0)); t.Unix() < to; {
		next := unitNext(unit, t)
		mid := t.Unix()
		if unit != UnitWeek {
			mid += (next.Unix() - mid) / 2
		}
		if mid >= from && mid < to {
			all = append(all, axisLabel{at(mid), t.Format(format)})
		}
		t = next
	}
	return everyFit(all, size)
}

// everyFit is all the labels, or every second, third… so none run together.
func everyFit(all []axisLabel, size float64) []axisLabel {
	for every := 1; ; every++ {
		var ls []axisLabel
		for i := 0; i < len(all); i += every {
			ls = append(ls, all[i])
		}
		if fits(ls, size) {
			return ls
		}
	}
}

// barChart draws the time down in each hour, day, week or month of the
// period (red bars), with how many medium or worse incidents started in it
// (amber boxes): a figure, described in words.
func (p *pdf) barChart(rep *Report, inc []int) {
	const h, boxes = barChartH - markRow - 40, 10.0 // the boxes have a row of their own over the bars
	n := len(rep.Bars)
	if n == 0 {
		return
	}
	p.ensure(barChartH)
	mx, none := 0.0, false
	for i := range rep.Bars {
		mx = math.Max(mx, rep.Bars[i].DownSec)
		none = none || rep.Bars[i].MonitoredSec == 0
	}
	step := durStep(mx)
	top, x, w := p.y+markRow, margin+34, pageW-2*margin-34
	slot := w / float64(n)
	ph := h - boxes
	p.figure(barAlt(rep, inc), func() {
		p.rect(x, top, w, h, cPanel)
		for i := range rep.Bars {
			if rep.Bars[i].MonitoredSec == 0 {
				p.rect(x+slot*float64(i), top, slot, h, cRule)
			}
		}
		for i := 0; i <= 4; i++ {
			gy := top + h - ph*float64(i)/4
			p.line(x, gy, x+w, gy, 0.3, cRule)
			p.textRight(x-4, gy+3, 7, "F1", cMuted, durLabel(step*float64(i)))
		}
		var ms []drawnMark
		for i, b := range rep.Bars {
			if b.Mark != "" {
				ms = append(ms, drawnMark{x: x + slot*float64(i), text: b.Mark, line: i > 0})
			}
		}
		p.marks(ms, top, x+w, h)
		bw := math.Min(28, slot*0.8)
		var all []axisLabel
		for i, b := range rep.Bars {
			cx := x + slot*(float64(i)+0.5)
			if b.DownSec > 0 {
				bh := math.Max(1.5, ph*b.DownSec/(4*step))
				p.rect(cx-bw/2, top+h-bh, bw, bh, cRed)
			}
			if inc[i] > 0 {
				s := fmt.Sprint(inc[i])
				size := math.Min(6, 6*(slot-1)/textWidth(s, 6, "F2"))
				tw := textWidth(s, size, "F2")
				box := math.Max(math.Min(10, slot-0.6), tw+0.6)
				p.rect(cx-box/2, top+0.5, box, 9, cAmber)
				p.text(cx-tw/2, top+7.2, size, "F2", rgb{1, 1, 1}, s)
			}
			all = append(all, axisLabel{cx, b.Label})
		}
		p.labels(barLabels(rep, all), top+h+9, x, x+w)
	})
	p.y = top + h + 14
	note := "Red bars: time down in each " + rep.Unit
	if mx > 0 {
		note += " (tallest " + human.Dur(time.Duration(mx)*time.Second) + ")"
	}
	note += ". Amber boxes: medium or worse incidents that started in it. "
	if none {
		note += "Darker grey: no data. "
	}
	p.para(margin, pageW-2*margin, 7, "F1", cMuted, note+markNote[rep.Unit])
}

// barLabels are the bars' labels that fit: hours at round times (every 2, 3,
// 4, 6, 8 or 12), the others every so many.
func barLabels(rep *Report, all []axisLabel) []axisLabel {
	const size = 7.0
	if rep.Unit != UnitHour {
		return everyFit(all, size)
	}
	var ls []axisLabel
	for _, every := range []int{1, 2, 3, 4, 6, 8, 12, 24} {
		ls = nil
		for i, l := range all {
			if rep.Bars[i].Hour%every == 0 {
				ls = append(ls, l)
			}
		}
		if fits(ls, size) {
			break
		}
	}
	return ls
}

// durStep is the seconds between the four lines of an axis that reaches v.
func durStep(v float64) float64 {
	for _, s := range []float64{15, 30, 60, 120, 300, 600, 900, 1800, 3600, 2 * 3600, 3 * 3600, 6 * 3600, 12 * 3600} {
		if 4*s >= v {
			return s
		}
	}
	return math.Ceil(v/4/86400) * 86400
}

// durLabel is a time on such an axis: "0", "45s", "1.5m", "30m", "2h", "3d".
func durLabel(s float64) string {
	switch {
	case s == 0:
		return "0"
	case s < 60:
		return fmtAxis(s) + "s"
	case s < 3600:
		return fmtAxis(s/60) + "m"
	case s < 2*86400:
		return fmtAxis(s/3600) + "h"
	}
	return fmtAxis(s/86400) + "d"
}
