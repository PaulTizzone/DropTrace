// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// When measuring the baseline again looks worthwhile (#152): a target's
// typical latency has been well away from its baseline's on each of the last
// 7 days, or a target has no baseline of its own. It's only ever suggested,
// with what was measured: on a line that slowly gets worse, a new baseline
// would accept the worse figures as normal.

const (
	movedDays    = 7
	movedRatio   = 1.5 // more than 50% away (downwards, the same step in reverse)
	movedMs      = 10  // and at least this many ms
	movedMinutes = 240 // minutes with replies a day needs, for its median to be typical of it
)

// movedFrom says whether a latency is well above or below another.
func movedFrom(ms, was float64) bool {
	lo, hi := min(ms, was), max(ms, was)
	return hi-lo >= movedMs && hi >= lo*movedRatio && lo > 0
}

// LatencyWeek is each target's typical latency (the median of its minutes'
// averages) on each of the 7 whole days before today, oldest first: 0 for a
// day with too little to say.
type LatencyWeek struct {
	From int64 // the first day's midnight
	days [movedDays]map[string]float64
	at   [movedDays]int64 // each day's midnight
}

// ReadLatencyWeek works the week out from the logs. Minutes with a dropout or
// one of DropTrace's own speed tests in them don't count.
func ReadLatencyWeek(cfg *config.Config, now time.Time) *LatencyWeek {
	w := &LatencyWeek{}
	today := human.StartOfDay(now)
	index := map[string]int{}
	for i := range movedDays {
		d := today.AddDate(0, 0, i-movedDays)
		w.at[i] = d.Unix()
		index[d.Format(human.DayFormat)] = i
	}
	w.From = w.at[0]
	var days []string
	for _, d := range logstore.ListDays(cfg.LogDir) {
		if _, ok := index[d.Day]; ok && hasRaw(d) {
			days = append(days, d.Day)
		}
	}
	var tests [][2]int64
	for _, r := range LoadSpeedTests(cfg.LogDir) {
		from, to := r.Span()
		tests = append(tests, [2]int64{from, to})
	}
	eachDay(cfg, days, func(r *DayResult) {
		if r != nil {
			w.days[index[r.Day]] = typicalLatency(r.Mins, tests)
		}
	})
	return w
}

func typicalLatency(mins []logstore.Rec, tests [][2]int64) map[string]float64 {
	avgs := map[string][]float64{}
minutes:
	for _, m := range mins {
		for _, t := range tests {
			if t[0] < m.U+60 && t[1] >= m.U {
				continue minutes
			}
		}
		for key, s := range m.P {
			v6 := strings.HasPrefix(key, "t6:")
			if (!v6 && !strings.HasPrefix(key, "t:")) || s.Recv == 0 || (!v6 && m.Down > 0) || (v6 && m.Down6 > 0) {
				continue
			}
			avgs[key] = append(avgs[key], s.Avg)
		}
	}
	out := map[string]float64{}
	for key, v := range avgs {
		if len(v) >= movedMinutes {
			sort.Float64s(v)
			out[key] = human.Round1(human.Quantile(v, 0.5))
		}
	}
	return out
}

// Remeasure is the suggestion to measure the baseline again, in words, and
// the figures it's about.
type Remeasure struct {
	Text string             `json:"text"`
	Now  map[string]float64 `json:"now"` // by probe key: what "keep this baseline" keeps it against
}

// Suggest says whether measuring again looks worthwhile, or nil. Targets whose
// figures are still about what they were when the baseline was kept are left
// out.
func (w *LatencyWeek) Suggest(cfg *config.Config, bl *Baseline) *Remeasure {
	autoLatency := cfg.LatencyHigh == 0 || cfg.LatencySevere == 0
	if w == nil || bl == nil || !cfg.DynamicSetup || (!autoLatency && cfg.JitterHigh > 0) {
		return nil
	}
	s := &Remeasure{Now: map[string]float64{}}
	var moved []movedTarget
	var none []string
	target := func(key, name string) {
		now := w.typical(key, bl)
		if now.latest == 0 {
			return
		}
		was, kept := bl.Probes[key].Median, bl.Kept[key]
		switch {
		case was == 0: // no baseline of its own, so nothing to have moved from
			if kept > 0 {
				return
			}
			s.Now[key] = now.latest
			none = append(none, name)
		case autoLatency && now.allMoved(was) && (kept == 0 || movedFrom(now.week, kept)):
			s.Now[key] = now.week
			moved = append(moved, movedTarget{name, now.week, was})
		}
	}
	for _, t := range cfg.Targets {
		target("t:"+t.IP.String(), t.Name())
	}
	for _, t := range cfg.Targets6 {
		target("t6:"+t.IP.String(), t.Name())
	}
	parts := movedText(moved)
	switch len(none) {
	case 0:
	case 1:
		parts = append(parts, none[0]+" has no baseline of its own, so it uses the standard limits. Measuring again gives it one.")
	default:
		parts = append(parts, strings.Join(none[:len(none)-1], ", ")+" and "+none[len(none)-1]+" have no baseline of their own, so they use the standard limits. Measuring again gives them one.")
	}
	if len(parts) == 0 {
		return nil
	}
	s.Text = strings.Join(parts, " ")
	return s
}

type movedTarget struct {
	name     string
	now, was float64
}

func movedText(moved []movedTarget) []string {
	ms := func(v float64) string {
		if v >= 10 {
			v = math.Round(v)
		}
		return human.Num(v) + " ms"
	}
	var out []string
	switch len(moved) {
	case 0:
		return nil
	case 1:
		out = append(out, fmt.Sprintf("Latency to %s has been about %s for %d days. The baseline is %s.", moved[0].name, ms(moved[0].now), movedDays, ms(moved[0].was)))
	default:
		var each []string
		for _, m := range moved {
			each = append(each, fmt.Sprintf("about %s to %s (baseline %s)", ms(m.now), m.name, ms(m.was)))
		}
		out = append(out, fmt.Sprintf("Latency for the last %d days has been %s.", movedDays, strings.Join(each, ", ")))
	}
	return append(out, "If you've changed your plan or equipment, measure again. If you haven't, keep this baseline: it shows the change.")
}

// typical is a target's latency over the week, from the whole days since the
// baseline was measured.
type typical struct {
	days   []float64 // one a day, none missing: nil unless all 7 have enough
	week   float64   // their median
	latest float64   // the latest day with enough
}

func (w *LatencyWeek) typical(key string, bl *Baseline) typical {
	var t typical
	for i, d := range w.days {
		if v := d[key]; v > 0 && w.at[i] >= max(bl.Measured, bl.From) {
			t.days = append(t.days, v)
			t.latest = v
		}
	}
	if len(t.days) < movedDays {
		t.days = nil
		return t
	}
	s := append([]float64(nil), t.days...)
	sort.Float64s(s)
	t.week = human.Round1(human.Quantile(s, 0.5))
	return t
}

// allMoved: well away on each of the 7 days, all to the same side.
func (t typical) allMoved(was float64) bool {
	for _, v := range t.days {
		if !movedFrom(v, was) || (v > was) != (t.days[0] > was) {
			return false
		}
	}
	return len(t.days) > 0
}

// ---- what baseline.json remembers about it ----

// Fresh says whether a suggestion has something in it that hasn't been said
// yet: the event is raised once per change.
func (bl *Baseline) Fresh(s *Remeasure) bool {
	if s == nil {
		return false
	}
	for key, now := range s.Now {
		said := bl.Said[key]
		if said == 0 || (bl.Probes[key].Median > 0 && movedFrom(now, said)) {
			return true
		}
	}
	return false
}

// Settled lists the targets that were kept or said to have moved, and have
// been back near their baseline on all 7 days: moving again is a new change.
func (w *LatencyWeek) Settled(bl *Baseline) []string {
	var out []string
	if w == nil || bl == nil {
		return nil
	}
	for _, key := range human.SortedKeys(bl.Probes) {
		if was := bl.Probes[key].Median; was > 0 && (bl.Kept[key] > 0 || bl.Said[key] > 0) {
			near := w.typical(key, bl).days
			back := len(near) > 0
			for _, v := range near {
				back = back && !movedFrom(v, was)
			}
			if back {
				out = append(out, key)
			}
		}
	}
	return out
}

// NoteRemeasure keeps in baseline.json what the monitor has said, and forgets
// the targets that settled.
func NoteRemeasure(logDir string, measured int64, said map[string]float64, settled []string) error {
	return updateBaseline(logDir, measured, func(bl *Baseline) {
		for _, key := range settled {
			delete(bl.Kept, key)
			delete(bl.Said, key)
		}
		bl.Said = merged(bl.Said, said)
	})
}

// Keep is "keep this baseline": the figures it was kept against, by probe key.
type Keep struct {
	Measured int64              `json:"measured"` // which baseline
	Now      map[string]float64 `json:"now"`
}

// ErrBadKeep is a Keep that makes no sense.
var ErrBadKeep = errors.New("not figures a baseline can be kept against")

// KeepBaseline hides the suggestion, for everyone, until the figures move
// again. It only adds to the baseline that's there.
func KeepBaseline(logDir string, k Keep) error {
	if len(k.Now) == 0 || len(k.Now) > 100 {
		return ErrBadKeep
	}
	for key, v := range k.Now {
		if len(key) > 64 || (!strings.HasPrefix(key, "t:") && !strings.HasPrefix(key, "t6:")) || math.IsNaN(v) || v <= 0 || v > 1e6 {
			return ErrBadKeep
		}
	}
	return updateBaseline(logDir, k.Measured, func(bl *Baseline) { bl.Kept = merged(bl.Kept, k.Now) })
}

func merged(into, from map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for _, m := range []map[string]float64{into, from} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// updateBaseline changes what baseline.json remembers beside the measurement,
// if it's still the one measured then.
func updateBaseline(logDir string, measured int64, change func(*Baseline)) error {
	bl, err := readBaseline(logDir)
	if err != nil {
		return err
	}
	if bl == nil || bl.Measured != measured {
		return errors.New("the baseline has changed since")
	}
	change(bl)
	return writeBaseline(logDir, bl)
}

func writeBaseline(logDir string, bl *Baseline) error {
	bl.Format = config.StateFormat
	b, err := json.MarshalIndent(bl, "", "  ")
	if err != nil {
		return err
	}
	// This can run as root or an administrator, in a folder the service's
	// user can change: no write follows a link (platform/nofollow.go, #30).
	if err := platform.CheckLogFolder(logDir); err != nil {
		return err
	}
	return platform.WriteNewThenReplace(BaselinePath(logDir), append(b, '\n'), 0o640)
}
