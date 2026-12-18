// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// Patterns over time (#93): when the dropouts happened, in numbers. Each line
// states what was measured and never a cause; the reader tells evening
// congestion, something scheduled and an all-day fault apart.

// PatternsMin is how many dropouts there must be before any pattern is shown.
const PatternsMin = 3

// PatternsNote heads the patterns in every front end.
const PatternsNote = "When the dropouts happened, from the logs alone. Busy hours are 7–11 pm, the evening hours the ACCC measures broadband speeds in."

// busyHour says whether an hour of the day (in the logs' time zone) is in
// the busy hours, 7–11 pm.
func busyHour(h int) bool { return h >= 19 && h < 23 }

// patternWindow is how close in clock time dropouts on different days must
// start to count as starting at the same time.
const patternWindow = 15 * 60

// hourSplit is the monitored minutes in the busy hours or the rest.
type hourSplit struct {
	mon  float64 // seconds monitored
	down float64 // seconds of dropout
	b    bucket  // pings to the internet targets
}

// patterns makes the pattern lines from the per-minute split and the
// period's dropouts. Nothing with fewer than PatternsMin dropouts.
func patterns(busy, rest hourSplit, events []logstore.Rec, now int64) []string {
	var drops []logstore.Rec
	for _, e := range events {
		if e.Type == "dropout" {
			drops = append(drops, e)
		}
	}
	if len(drops) < PatternsMin {
		return nil
	}
	var out []string
	if busy.mon >= 3600 && rest.mon >= 3600 {
		inBusy := 0
		for _, d := range drops {
			if busyHour(time.Unix(d.Start, 0).Hour()) {
				inBusy++
			}
		}
		s := fmt.Sprintf("Busy hours (7–11 pm) were %s of the monitored time and held %d of the %d dropouts (%s)",
			pct0(busy.mon, busy.mon+rest.mon), inBusy, len(drops), pct0(float64(inBusy), float64(len(drops))))
		if down := busy.down + rest.down; down > 0 {
			s += fmt.Sprintf(", and %s of the %s down", human.Dur(time.Duration(busy.down)*time.Second), human.Dur(time.Duration(down)*time.Second))
		}
		out = append(out, s+".")
		if busy.b.sent > 0 && rest.b.sent > 0 {
			s := fmt.Sprintf("Packet loss to the internet targets was %.2f%% in busy hours and %.2f%% at other times",
				human.Pct(busy.b.sent-busy.b.recv, busy.b.sent), human.Pct(rest.b.sent-rest.b.recv, rest.b.sent))
			if busy.b.recv > 0 && rest.b.recv > 0 {
				s += fmt.Sprintf("; latency averaged %s ms and %s ms", human.Ms(busy.b.latSum/float64(busy.b.recv)), human.Ms(rest.b.latSum/float64(rest.b.recv)))
			}
			out = append(out, s+".")
		}
	}
	out = append(out, sameTime(drops)...)
	if g := dropGaps(drops, now); g != "" {
		out = append(out, g)
	}
	return out
}

// pct0 is a share as a whole percentage.
func pct0(part, whole float64) string {
	if whole <= 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", part*100/whole)
}

// sameTime finds dropouts that began within patternWindow of each other in
// clock time on PatternsMin or more different days, the biggest group first
// and at most three groups, none sharing a dropout.
func sameTime(drops []logstore.Rec) []string {
	type start struct {
		tod int64 // seconds after midnight
		at  time.Time
	}
	var ss []start
	for _, d := range drops {
		t := time.Unix(d.Start, 0)
		ss = append(ss, start{int64(t.Hour()*3600 + t.Minute()*60 + t.Second()), t})
	}
	sort.Slice(ss, func(a, b int) bool {
		return ss[a].tod < ss[b].tod || (ss[a].tod == ss[b].tod && ss[a].at.Before(ss[b].at))
	})
	n := len(ss)
	used := make([]bool, n)
	var out []string
	for len(out) < 3 {
		// The window holding the most different days, over midnight too.
		bestI, bestLen, bestDays := -1, 0, 0
		for i := range n {
			if used[i] {
				continue
			}
			days := map[string]bool{}
			k := 0
			for j := range n {
				idx := (i + j) % n
				gap := ss[idx].tod - ss[i].tod
				if gap < 0 {
					gap += 86400
				}
				if j > 0 && gap > patternWindow {
					break
				}
				if used[idx] {
					break
				}
				days[ss[idx].at.Format(human.DayFormat)] = true
				k++
			}
			if len(days) > bestDays || (len(days) == bestDays && k > bestLen) {
				bestI, bestLen, bestDays = i, k, len(days)
			}
		}
		if bestDays < PatternsMin {
			break
		}
		var dayList []string
		seen := map[string]bool{}
		var at []time.Time
		for j := range bestLen {
			idx := (bestI + j) % n
			used[idx] = true
			at = append(at, ss[idx].at)
		}
		sort.Slice(at, func(a, b int) bool { return at[a].Before(at[b]) })
		for _, t := range at {
			if d := t.Format("2 Jan"); !seen[d] {
				seen[d] = true
				dayList = append(dayList, d)
			}
		}
		first, last := ss[bestI].at, ss[(bestI+bestLen-1)%n].at
		when := "at " + first.Format("15:04")
		if first.Format("15:04") != last.Format("15:04") {
			when = "between " + first.Format("15:04") + " and " + last.Format("15:04")
		}
		out = append(out, fmt.Sprintf("%d dropouts began %s, on %d different days (%s).", bestLen, when, bestDays, andJoin(dayList)))
	}
	return out
}

// dropGaps says how long it was from the end of one dropout to the start of
// the next: shortest, middle and longest.
func dropGaps(drops []logstore.Rec, now int64) string {
	sort.Slice(drops, func(a, b int) bool { return drops[a].Start < drops[b].Start })
	var gaps []int64
	for i := 1; i < len(drops); i++ {
		end := drops[i-1].End
		if end == 0 {
			end = now
		}
		if g := drops[i].Start - end; g > 0 {
			gaps = append(gaps, g)
		}
	}
	if len(gaps) < PatternsMin-1 {
		return ""
	}
	sort.Slice(gaps, func(a, b int) bool { return gaps[a] < gaps[b] })
	d := func(s int64) string { return human.Dur(time.Duration(s) * time.Second) }
	return fmt.Sprintf("From the end of one dropout to the start of the next: shortest %s, middle %s, longest %s.",
		d(gaps[0]), d(gaps[len(gaps)/2]), d(gaps[len(gaps)-1]))
}

// andJoin lists items as "a, b and c".
func andJoin(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
