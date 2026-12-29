// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// Before and since (#138): beside a Diagnostics entry the person marked
// (Compare), what was measured for the same length of time either side of it.
// Figures only: nothing here says the work changed anything, or that one side
// is better.

const (
	// beforeSinceMax is the most each side covers, and beforeSinceMin the
	// least: until then there's too little since to show.
	beforeSinceMax = 7 * 24 * time.Hour
	beforeSinceMin = 24 * time.Hour
	// beforeSinceReport is how many marked entries a report shows, newest
	// first: each is another two weeks to read.
	beforeSinceReport = 5
)

// Side is what was measured on one side of an entry.
type Side struct {
	From         int64   `json:"from"`
	To           int64   `json:"to"`
	MonitoredSec float64 `json:"monitored_sec"` // how much of it was recorded; 0 means no data, not no dropouts
	Dropouts     int     `json:"dropouts"`
	DownSec      float64 `json:"down_sec"`
	Loss         float64 `json:"avg_loss"`    // percent, outside dropouts
	Latency      float64 `json:"avg_latency"` // ms
	DropAfter    string  `json:"drop_after"`  // what a dropout was then, in words
}

// BeforeSince is an entry's two sides, the same length.
type BeforeSince struct {
	Entry   int    `json:"entry"` // the entry's id
	When    string `json:"when"`
	Summary string `json:"summary"`
	Seconds int64  `json:"seconds"` // each side's length
	Before  Side   `json:"before"`
	Since   Side   `json:"since"`
}

// BeforeSinceHeading heads them, and BeforeSinceNote goes under each.
const (
	BeforeSinceHeading = "Measured before and since"
	BeforeSinceNote    = "The same length of time each side of the entry, measured and counted as in the rest of the report. These are figures only: DropTrace doesn't say what caused any difference."
)

// beforeSinceEnd is when an entry's "since" starts: the end of its period, or
// its moment.
func beforeSinceEnd(e DiagEntry) time.Time {
	return time.Unix(max(e.When, e.Until), 0)
}

// BeforeSinceReady is when there's enough since the entry to show.
func BeforeSinceReady(e DiagEntry) time.Time { return beforeSinceEnd(e).Add(beforeSinceMin) }

// MeasureBeforeSince works out an entry's two sides from the logs, or nil
// while less than a day has passed since it. Each side is as long as the time
// since, in whole hours, up to a week. now is the end of the logs in the
// Viewer.
func MeasureBeforeSince(cfg *config.Config, store *logstore.Store, e DiagEntry, now time.Time, live LiveView) *BeforeSince {
	end := beforeSinceEnd(e)
	length := min(now.Sub(end).Truncate(time.Hour), beforeSinceMax)
	if length < beforeSinceMin {
		return nil
	}
	start := time.Unix(e.When, 0)
	side := func(from, to time.Time, live LiveView) Side {
		r := BuildReport(cfg, store, from, to, live)
		return Side{From: from.Unix(), To: to.Unix(), MonitoredSec: r.Totals.MonitoredSec, Dropouts: r.Totals.Dropouts, DownSec: r.Totals.DownSec,
			Loss: r.Totals.AvgLoss, Latency: r.Totals.AvgLatency, DropAfter: r.Method.DropText("ping")}
	}
	return &BeforeSince{Entry: e.ID, When: e.WhenText("Mon 2 Jan 2006 15:04"), Summary: e.Summary(), Seconds: int64(length / time.Second),
		Before: side(start.Add(-length), start, nil), Since: side(end, end.Add(length), live)}
}

// AddBeforeSince works out the report's marked entries' sides, newest first.
// It isn't part of BuildReport: only the exports show them, and each is
// another two weeks of logs to read.
func AddBeforeSince(cfg *config.Config, store *logstore.Store, rep *Report, live LiveView) {
	for _, e := range rep.Diagnostics {
		if !e.Compare {
			continue
		}
		if len(rep.BeforeSince) == beforeSinceReport {
			rep.BeforeSinceMore++
			continue
		}
		if b := MeasureBeforeSince(cfg, store, e, human.ClockNow(), live); b != nil {
			rep.BeforeSince = append(rep.BeforeSince, *b)
		}
	}
}

// Rows are the two sides as a table: a label, before, since.
func (b *BeforeSince) Rows() [][]string {
	const day = "2 Jan 2006 15:04"
	length := time.Duration(b.Seconds) * time.Second
	row := func(label string, f func(s Side) string) []string {
		out := []string{label}
		for _, s := range []Side{b.Before, b.Since} {
			if label != "Period" && label != "Recorded" && s.MonitoredSec == 0 {
				out = append(out, "no data")
				continue
			}
			out = append(out, f(s))
		}
		return out
	}
	rows := [][]string{
		row("Period", func(s Side) string {
			return time.Unix(s.From, 0).Format(day) + " to " + time.Unix(s.To, 0).Format(day)
		}),
		row("Recorded", func(s Side) string {
			if s.MonitoredSec == 0 {
				return "none of " + human.Dur(length)
			}
			// A minute both sides share, or one only partly in, can't make it
			// more than the whole.
			return human.Dur(min(time.Duration(s.MonitoredSec)*time.Second, length)) + " of " + human.Dur(length)
		}),
	}
	if b.Before.MonitoredSec > 0 && b.Since.MonitoredSec > 0 && b.Before.DropAfter != b.Since.DropAfter {
		rows = append(rows, row("A dropout is", func(s Side) string { return "missing " + s.DropAfter }))
	}
	return append(rows,
		row("Dropouts", func(s Side) string { return fmt.Sprint(s.Dropouts) }),
		row("Time down", func(s Side) string { return human.Dur(time.Duration(s.DownSec) * time.Second) }),
		row("Packet loss outside dropouts", func(s Side) string { return fmt.Sprintf("%.2f%%", s.Loss) }),
		row("Average latency", func(s Side) string {
			if s.Latency == 0 {
				return "no replies"
			}
			return human.Ms(s.Latency) + " ms"
		}))
}

// Note is what to know when reading the two sides together.
func (b *BeforeSince) Note() string {
	s := BeforeSinceNote
	short := func(x Side) bool { return x.MonitoredSec < 0.9*float64(b.Seconds) }
	if short(b.Before) || short(b.Since) {
		s += " Part of the time wasn't recorded, and a dropout then isn't counted: see Recorded."
	}
	if b.Before.MonitoredSec > 0 && b.Since.MonitoredSec > 0 && b.Before.DropAfter != b.Since.DropAfter {
		s += " What counts as a dropout differed, so the numbers of dropouts can't be compared directly."
	}
	return s
}

func beforeSinceLeftOut(n int) string {
	return fmt.Sprintf("Only the newest %d are shown: %s more marked. The Diagnostics tab shows every one.", beforeSinceReport, map[bool]string{true: "1 entry is", false: fmt.Sprintf("%d entries are", n)}[n == 1])
}
