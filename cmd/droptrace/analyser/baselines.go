// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Every baseline is kept, with when it came into force (#151): each day is
// judged by the one in force at the time, so measuring again never changes
// what reports say about the days before. baseline.json is the current one,
// with those it replaced in "earlier". The first covers the days before it
// too.

// BaselineUse is a baseline that was in force in a report's period, and what
// was seen while it was.
type BaselineUse struct {
	From     int64                `json:"from"` // the part of the period it was in force for
	To       int64                `json:"to"`
	Baseline *Baseline            `json:"baseline"`
	Seen     map[string]ProbeSeen `json:"seen"`                     // by probe key, with "internet" for the targets together
	Before   int                  `json:"minutes_before,omitempty"` // minutes it was used for from before it was measured
}

// ProbeSeen is a probe's averages over a stretch.
type ProbeSeen struct {
	Avg  float64 `json:"avg"`
	Loss float64 `json:"loss"`
	Jit  float64 `json:"jit"`
	Sent int     `json:"sent"`
}

// At is the baseline in force at a time: the latest to have come into force
// by then, or the first.
func (bl *Baseline) At(t int64) *Baseline {
	if bl == nil || len(bl.Earlier) == 0 || bl.From <= t {
		return bl
	}
	for i := len(bl.Earlier) - 1; i > 0; i-- {
		if bl.Earlier[i].From <= t {
			return bl.Earlier[i]
		}
	}
	return bl.Earlier[0]
}

// Alone is the baseline without those it replaced.
func (bl *Baseline) Alone() *Baseline {
	if bl == nil || bl.Earlier == nil {
		return bl
	}
	b := *bl
	b.Earlier = nil
	return &b
}

// measuredOnly is the baseline as one that was replaced: what was kept or said
// about measuring again no longer matters.
func (bl *Baseline) measuredOnly() *Baseline {
	b := *bl
	b.Earlier, b.Kept, b.Said = nil, nil, nil
	return &b
}

// InForce lists the baselines in force between from and to, oldest first,
// each with its part of it.
func (bl *Baseline) InForce(from, to int64) []BaselineUse {
	if bl == nil {
		return nil
	}
	var out []BaselineUse
	end := to
	all := append(append([]*Baseline(nil), bl.Earlier...), bl)
	for i := len(all) - 1; i >= 0; i-- {
		start := from
		if i > 0 {
			start = max(from, all[i].From)
		}
		// One that came into force no earlier than a later one (the clock
		// was put back) never was.
		if start < end || (len(out) == 0 && i == 0) {
			out = append([]BaselineUse{{From: start, To: end, Baseline: all[i].Alone(), Seen: map[string]ProbeSeen{}}}, out...)
			end = start
		}
	}
	return out
}

// replaces makes bl the baseline from now on, keeping the one it replaces.
func (bl *Baseline) replaces(old *Baseline, now time.Time) {
	bl.From, bl.Earlier, bl.Kept, bl.Said = 0, nil, nil, nil
	switch {
	case old == nil:
	case old.Measured == bl.Measured: // the same one saved again
		bl.From, bl.Earlier, bl.Kept, bl.Said = old.From, old.Earlier, old.Kept, old.Said
	default:
		// From the next second, so that no entry already judged by the old
		// one in the live view is judged by the new one in a report.
		bl.From = now.Unix() + 1
		bl.Earlier = append(append([]*Baseline(nil), old.Earlier...), old.measuredOnly())
	}
}

// readBaseline is baseline.json for SaveBaseline, which can run as root: a
// link planted there isn't followed. One that isn't there, or that this
// version can't read, is replaced (nil); any other trouble reading it stops
// the save, as it would lose the earlier ones.
func readBaseline(logDir string) (*Baseline, error) {
	f, err := platform.OpenNoFollow(BaselinePath(logDir), os.O_RDONLY, 0)
	var link *platform.LinkError
	if os.IsNotExist(err) || errors.As(err, &link) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	bl, err := parseBaseline(BaselinePath(logDir), b)
	if err != nil {
		return nil, nil
	}
	return bl, nil
}

func parseBaseline(path string, b []byte) (*Baseline, error) {
	var bl Baseline
	if err := json.Unmarshal(b, &bl); err != nil {
		return nil, fmt.Errorf("%s is damaged: %v", path, err)
	}
	if err := config.StateFormatError(path, bl.Format); err != nil {
		return nil, err
	}
	var earlier []*Baseline
	for _, e := range bl.Earlier {
		if e != nil {
			earlier = append(earlier, e.measuredOnly())
		}
	}
	bl.Earlier = earlier
	return &bl, nil
}

// HistoryText lists the baselines this one replaced, for `check` ("" when
// there are none).
func (bl *Baseline) HistoryText() string {
	if bl == nil || len(bl.Earlier) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "In use since %s. Earlier days keep the baseline they had:\n", time.Unix(bl.From, 0).Format("2006-01-02 15:04"))
	for i, e := range bl.Earlier {
		next := bl.From
		if i+1 < len(bl.Earlier) {
			next = bl.Earlier[i+1].From
		}
		fmt.Fprintf(&b, "  until %s: measured %s, %s\n", time.Unix(next, 0).Format("2006-01-02 15:04"), time.Unix(e.Measured, 0).Format("2006-01-02 15:04"), BaselineSummary(e))
	}
	return b.String()
}

// ---- in reports ----

const reportTime = "2 Jan 2006 15:04"

// usedBeforeMin is how many minutes from before a baseline was measured are
// worth a note: dynamic setup's own few minutes aren't.
const usedBeforeMin = 60

// whenText is which part of the period a baseline was in force for, when
// there was more than one: "Until 14 Dec 2026 10:20".
func whenText(uses []BaselineUse, i int) string {
	from, to := time.Unix(uses[i].From, 0).Format(reportTime), time.Unix(uses[i].To, 0).Format(reportTime)
	switch {
	case len(uses) == 1:
		return "The whole period"
	case i == 0:
		return "Until " + to
	case i == len(uses)-1:
		return "From " + from
	}
	return from + " to " + to
}

// baselineNotes says when the baseline changed in the period, and when one
// was used for time before it was measured. Empty for most reports.
func baselineNotes(uses []BaselineUse) []string {
	var out []string
	for i := 1; i < len(uses); i++ {
		s := "The baseline changed on " + time.Unix(uses[i].From, 0).Format(reportTime)
		a, aok := uses[i-1].Baseline.Probes["internet"]
		b, bok := uses[i].Baseline.Probes["internet"]
		if aok && bok {
			s += fmt.Sprintf(": normal latency from %s ms (slow from %s ms) to %s ms (slow from %s ms)", human.Ms(a.Median), human.Ms(a.High), human.Ms(b.Median), human.Ms(b.High))
		}
		out = append(out, s+". The time before keeps the baseline it had.")
	}
	if len(uses) > 0 && uses[0].Before >= usedBeforeMin {
		out = append(out, "The baseline measured on "+time.Unix(uses[0].Baseline.Measured, 0).Format(reportTime)+" is also used for the time before it, as there's no earlier one.")
	}
	return out
}

// limitsText is where the latency and jitter limits came from. A number set
// by hand isn't dated, so it applies to the whole period.
func limitsText(cfg *config.Config, uses []BaselineUse) string {
	auto := "standard (latency 150 / 400 ms, jitter 30 ms)"
	for i, u := range uses {
		on := time.Unix(u.Baseline.Measured, 0).Format("2 Jan 2006")
		if i == 0 {
			auto = "measured from this connection on " + on
		} else {
			auto += "; from " + time.Unix(u.From, 0).Format(reportTime) + ", measured on " + on
		}
	}
	var hand []string
	for _, l := range []struct {
		key string
		ms  float64
	}{{"LATENCY_HIGH", cfg.LatencyHigh}, {"LATENCY_SEVERE", cfg.LatencySevere}, {"JITTER_HIGH", cfg.JitterHigh}} {
		if l.ms > 0 {
			hand = append(hand, l.key+" "+human.Num(l.ms)+" ms")
		}
	}
	if len(hand) == 0 {
		return auto
	}
	s := "set by hand, and used for the whole period whenever they were set: " + strings.Join(hand, ", ")
	if len(hand) < 3 {
		s += ". The rest: " + auto
	}
	return s
}
