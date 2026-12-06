package main

// Minute data for the Viewer, rebuilt from the shared .log (docs/log-format.md)
// for days that have no .jsonl: the scripts edition writes only the shared
// logs. Only what those lines say is used: per-target minute summaries,
// dropouts, traceroutes, and the monitor starting and stopping. Dropouts get
// no verdict (the scripts only ping their target), so they're filed as
// "unknown" with a sentence saying why.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	sumLineRe  = regexp.MustCompile(`^SUMMARY (\d{2}):(\d{2}) (\S+)(?: \((.*)\))? - sent (\d+), replies (\d+), lost \d+ \([0-9.]+%\)(?:, rtt min/avg/max ([0-9.]+)/([0-9.]+)/([0-9.]+) ms, jitter ([0-9.]+) ms)?$`)
	dropLineRe = regexp.MustCompile(`^\*\*\* DROPOUT DETECTED \*\*\* \(first missed ping at (\d{2}):(\d{2}):(\d{2})\)$`)
	backLineRe = regexp.MustCompile(`^\*\*\* CONNECTION RESTORED \*\*\* `)
	traceRe    = regexp.MustCompile(`^TRACEROUTE \((\w+)\) to (\S+), \d+ hops max: (.*)$`)
	hopLineRe  = regexp.MustCompile(`^\s+(\d+)\s+(\*|\S+)(?:\s+([0-9.]+) ms)?(\s+!unreachable)?\s*$`)
)

const scriptsVerdict = "Not placed: these logs only have pings to the internet target (the scripts don't ping the router or the route's hops)."

// atClock is the time hh:mm(:ss) on the day of t, or the day before when that
// would be after t (a line written just after midnight about the minute before).
func atClock(t time.Time, h, m, s int) time.Time {
	at := time.Date(t.Year(), t.Month(), t.Day(), h, m, s, 0, t.Location())
	if at.After(t) {
		at = at.AddDate(0, 0, -1)
	}
	return at
}

func atoiSafe(s string) int { n, _ := strconv.Atoi(s); return n }

func atofSafe(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }

// rebuildDaysData writes a .jsonl for each of these days (oldest first) from
// their .log, carrying a dropout across midnight.
func rebuildDaysData(logDir string, days []string) error {
	sort.Strings(days)
	var dropStart time.Time // a dropout still going at the end of a day
	var dropID string
	for _, day := range days {
		mins := map[int64]*Rec{}
		var events []Rec
		minute := func(u int64) *Rec {
			r := mins[u]
			if r == nil {
				r = &Rec{K: "m", U: u, P: map[string]Stat{}}
				mins[u] = r
			}
			return r
		}
		addDown := func(from, to time.Time) {
			for t := from.Unix(); t < to.Unix(); {
				m := t / 60 * 60
				end := min(m+60, to.Unix())
				r := minute(m)
				r.Down = min(60, r.Down+int(end-t))
				t = end
			}
		}
		var missed []time.Time // MISSED lines, to leave dropouts out of the loss figures
		type span struct{ from, to time.Time }
		var spans []span
		var trace *Rec
		var traceAt time.Time
		endTrace := func() {
			if trace != nil {
				trace.U = traceAt.Unix()
				events = append(events, *trace)
				trace = nil
			}
		}
		eachLine(logDir, day, ".log", func(line string) bool {
			if trace != nil {
				if m := hopLineRe.FindStringSubmatch(line); m != nil && !strings.HasPrefix(line, "[") {
					h := Hop{TTL: atoiSafe(m[1])}
					if m[2] != "*" {
						h.IP, h.RTTms, h.Unreach = m[2], atofSafe(m[3]), m[4] != ""
						h.Reached = h.IP == trace.Target
					}
					trace.Hops = append(trace.Hops, h)
					return true
				}
				endTrace()
			}
			t, ok := lineTime(line)
			if !ok {
				return true
			}
			text := line[28:]
			switch {
			case strings.HasPrefix(text, "SUMMARY "):
				m := sumLineRe.FindStringSubmatch(text)
				if m == nil {
					return true
				}
				at := atClock(t.Add(-time.Second), atoiSafe(m[1]), atoiSafe(m[2]), 0)
				s := Stat{Name: m[4], Sent: atoiSafe(m[5]), Recv: atoiSafe(m[6])}
				if m[7] != "" {
					s.Min, s.Avg, s.Max, s.Jit = atofSafe(m[7]), atofSafe(m[8]), atofSafe(m[9]), atofSafe(m[10])
				}
				key := "t:" + m[3]
				if strings.Contains(m[3], ":") {
					key = "t6:" + m[3]
				}
				minute(at.Unix()).P[key] = s
			case strings.HasPrefix(text, "MISSED "):
				missed = append(missed, t)
			case strings.HasPrefix(text, "MONITOR STARTED"):
				events = append(events, Rec{K: "e", U: t.Unix(), Type: "monitor", Title: "Monitor started", Detail: strings.TrimPrefix(text, "MONITOR STARTED ")})
			case strings.HasPrefix(text, "MONITOR STOPPED"):
				events = append(events, Rec{K: "e", U: t.Unix(), Type: "monitor", Title: "Monitor stopped", Detail: strings.TrimPrefix(text, "MONITOR STOPPED ")})
			case dropLineRe.MatchString(text):
				m := dropLineRe.FindStringSubmatch(text)
				dropStart = atClock(t, atoiSafe(m[1]), atoiSafe(m[2]), atoiSafe(m[3]))
				dropID = fmt.Sprintf("dropout-%d", dropStart.Unix())
				events = append(events, Rec{K: "e", U: t.Unix(), Type: "dropout_start", ID: dropID, Start: dropStart.Unix(), Title: "Internet dropout"})
			case backLineRe.MatchString(text):
				if dropStart.IsZero() || t.Before(dropStart) {
					return true
				}
				addDown(dropStart, t)
				spans = append(spans, span{dropStart, t})
				events = append(events, Rec{K: "e", U: t.Unix(), Type: "dropout", ID: dropID, Start: dropStart.Unix(), End: t.Unix(),
					Dur: round1(t.Sub(dropStart).Seconds()), Title: "Internet dropout", Layer: "unknown", Verdict: scriptsVerdict})
				dropStart = time.Time{}
			case strings.HasPrefix(text, "TRACEROUTE "):
				m := traceRe.FindStringSubmatch(text)
				if m == nil {
					return true
				}
				trace = &Rec{K: "e", Type: "trace", ID: fmt.Sprintf("trace-%d", t.Unix()), Reason: m[1], Target: m[2],
					Title: "Traceroute (" + m[1] + ")", Detail: m[3]}
				traceAt = t
			}
			return true
		})
		endTrace()
		// A dropout still going at the end of the day counts as down until
		// midnight; the next day carries on from there.
		if !dropStart.IsZero() {
			dayStart, err := time.ParseInLocation(dayFormat, day, time.Local)
			if err == nil {
				next := dayStart.AddDate(0, 0, 1)
				if dropStart.Before(next) {
					addDown(dropStart, next)
					spans = append(spans, span{dropStart, next})
				}
			}
		}
		// Like the programs, the internet's figures leave out the time it was
		// down (that's counted as downtime instead): the pings missed during a
		// dropout, and the time-out after its last one, aren't counted as sent.
		inDrop := map[int64]int{}
		for _, t := range missed {
			for _, sp := range spans {
				if !t.Before(sp.from) && !t.After(sp.to.Add(10*time.Second)) {
					inDrop[t.Unix()/60*60]++
					break
				}
			}
		}
		if err := writeDayRecs(logDir, day, mins, events, inDrop); err != nil {
			return err
		}
	}
	return nil
}

// writeDayRecs writes the rebuilt records as the day's .jsonl. The internet
// as a whole (I) is the IPv4 targets combined, as the programs count it.
func writeDayRecs(logDir, day string, mins map[int64]*Rec, events []Rec, inDrop map[int64]int) error {
	f, err := os.OpenFile(filepath.Join(logDir, filePrefix+day+".jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	keys := make([]int64, 0, len(mins))
	for u := range mins {
		keys = append(keys, u)
	}
	sort.Slice(keys, func(a, b int) bool { return keys[a] < keys[b] })
	for _, u := range keys {
		r := mins[u]
		var all Stat
		var latSum, jitSum float64
		jn := 0
		for k, s := range r.P {
			if !strings.HasPrefix(k, "t:") {
				continue
			}
			all.Sent += s.Sent
			all.Recv += s.Recv
			if s.Recv > 0 {
				latSum += s.Avg * float64(s.Recv)
				if all.Min == 0 || s.Min < all.Min {
					all.Min = s.Min
				}
				all.Max = max(all.Max, s.Max)
				jitSum += s.Jit
				jn++
			}
		}
		all.Sent = max(all.Recv, all.Sent-inDrop[u])
		if all.Recv > 0 {
			all.Avg = round1(latSum / float64(all.Recv))
		}
		if jn > 0 {
			all.Jit = round1(jitSum / float64(jn))
		}
		if all.Sent > 0 || r.Down > 0 {
			r.I = &all
		}
		enc.Encode(r)
	}
	for _, e := range events {
		enc.Encode(e)
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
