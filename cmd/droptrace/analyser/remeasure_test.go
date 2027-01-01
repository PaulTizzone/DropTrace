// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// week is the 7 whole days before marchAt(now), with each minute's average
// for the first target from ms (0 for a minute not recorded).
func week(cfg *config.Config, now int, ms func(day, hour int) float64) *LatencyWeek {
	key := "t:" + cfg.Targets[0].IP.String()
	w := &LatencyWeek{}
	for i := range movedDays {
		day := now - movedDays + i
		w.at[i] = marchAt(day, 0, 0).Unix()
		var mins []logstore.Rec
		for m := range 24 * 60 {
			if v := ms(day, m/60); v > 0 {
				mins = append(mins, logstore.Rec{U: marchAt(day, 0, m).Unix(), P: map[string]logstore.Stat{key: {Sent: 60, Recv: 60, Avg: v}}})
			}
		}
		w.days[i] = typicalLatency(mins, nil)
	}
	return w
}

func flat(v float64) func(int, int) float64 { return func(int, int) float64 { return v } }

func TestSuggestRemeasure(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	key := "t:" + cfg.Targets[0].IP.String()
	for _, c := range []struct {
		name string
		base float64
		ms   func(day, hour int) float64
		want float64 // the week's figure, or 0 for no suggestion
	}{
		{"steady", 12, flat(13), 0},
		{"a step up", 12, flat(31), 31},
		{"a step down", 30, flat(20), 20},
		{"not quite down enough", 30, flat(20.5), 0},
		{"over 50% but under 10 ms", 6, flat(14), 0},
		{"10 ms but under 50%", 100, flat(140), 0},
		{"a step up 6 days ago", 12, func(d, _ int) float64 {
			if d < 14 {
				return 12
			}
			return 31
		}, 0},
		{"a slow drift, not far enough at first", 12, func(d, _ int) float64 { return 12 + float64(d-12)*2 }, 0},
		{"a slow drift, past it all week", 12, func(d, _ int) float64 { return 12 + float64(d-7)*2 }, 30},
		{"one bad day", 12, func(d, _ int) float64 {
			if d == 16 {
				return 90
			}
			return 12
		}, 0},
		{"slow in the evenings only", 12, func(_, h int) float64 {
			if h >= 18 && h < 23 {
				return 80
			}
			return 12
		}, 0},
		{"a day not recorded", 12, func(d, _ int) float64 {
			if d == 16 {
				return 0
			}
			return 31
		}, 0},
		{"a day with too little recorded", 12, func(d, h int) float64 {
			if d == 16 && h >= 3 {
				return 0
			}
			return 31
		}, 0},
		{"12 hours a day", 12, func(_, h int) float64 {
			if h < 12 {
				return 0
			}
			return 31
		}, 31},
		{"above and below", 40, func(d, _ int) float64 {
			if d%2 == 0 {
				return 10
			}
			return 90
		}, 0},
	} {
		bl := measured(cfg, marchAt(1, 9, 0), c.base)
		s := week(cfg, 20, c.ms).Suggest(cfg, bl)
		switch {
		case c.want == 0 && s != nil:
			t.Errorf("%s: suggested %q", c.name, s.Text)
		case c.want > 0 && (s == nil || s.Now[key] != c.want || len(s.Now) != 1):
			t.Errorf("%s: %+v, want %v ms", c.name, s, c.want)
		}
	}

	up := week(cfg, 20, flat(31))
	s := up.Suggest(cfg, measured(cfg, marchAt(1, 9, 0), 12))
	if want := "Latency to " + cfg.Targets[0].Name() + " has been about 31 ms for 7 days. The baseline is 12 ms. If you've changed your plan or equipment, measure again. If you haven't, keep this baseline: it shows the change."; s.Text != want {
		t.Errorf("text:\n%s\nwant\n%s", s.Text, want)
	}
	// Only days wholly after it was measured say anything about a baseline.
	if s := up.Suggest(cfg, measured(cfg, marchAt(13, 9, 0), 12)); s != nil {
		t.Errorf("measured during the week: %+v", s)
	}
	// Nothing with no baseline, dynamic setup off or the limits typed.
	if s := up.Suggest(cfg, nil); s != nil {
		t.Error("no baseline")
	}
	for _, v := range []map[string]string{{"DYNAMIC_SETUP": "off"}, {"LATENCY_HIGH": "80", "LATENCY_SEVERE": "200"}} {
		c, err := config.BuildConfig(v, false)
		if err != nil {
			t.Fatal(err)
		}
		if s := up.Suggest(c, measured(cfg, marchAt(1, 9, 0), 12)); s != nil {
			t.Errorf("%v: %q", v, s.Text)
		}
	}
}

// A target added since has no baseline of its own: suggested once it has a
// day of figures.
func TestSuggestRemeasureNewTarget(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	key := "t:" + cfg.Targets[0].IP.String()
	bl := measured(cfg, marchAt(1, 9, 0), 12)
	delete(bl.Probes, key)
	if s := week(cfg, 20, flat(0)).Suggest(cfg, bl); s != nil {
		t.Errorf("with nothing logged: %q", s.Text)
	}
	s := week(cfg, 20, func(d, _ int) float64 {
		if d == 19 {
			return 25
		}
		return 0
	}).Suggest(cfg, bl)
	if s == nil || s.Now[key] != 25 || !strings.Contains(s.Text, "has no baseline of its own") || strings.Contains(s.Text, "7 days") {
		t.Fatalf("%+v", s)
	}
	bl.Kept = s.Now
	if s := week(cfg, 20, flat(60)).Suggest(cfg, bl); s != nil {
		t.Errorf("after keeping: %q", s.Text)
	}
}

// Keeping the baseline hides the suggestion until the figures move again; it's
// said once per change; and neither outlives the baseline it's about.
func TestKeepBaseline(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	key := "t:" + cfg.Targets[0].IP.String()
	dir := t.TempDir()
	at := marchAt(1, 9, 0)
	save(t, dir, measured(cfg, at, 12), at)
	load := func() *Baseline {
		t.Helper()
		bl, err := LoadBaseline(dir)
		if err != nil {
			t.Fatal(err)
		}
		return bl
	}
	s := week(cfg, 20, flat(31)).Suggest(cfg, load())
	if !load().Fresh(s) {
		t.Fatal("nothing has been said yet")
	}
	if err := NoteRemeasure(dir, at.Unix(), s.Now, nil); err != nil {
		t.Fatal(err)
	}
	if load().Fresh(s) || load().Fresh(nil) || !load().Fresh(week(cfg, 20, flat(60)).Suggest(cfg, load())) {
		t.Error("said once per change")
	}
	for name, k := range map[string]Keep{
		"nothing": {Measured: at.Unix()}, "another baseline": {Measured: 5, Now: s.Now},
		"not a target": {Measured: at.Unix(), Now: map[string]float64{"x": 3}}, "no number": {Measured: at.Unix(), Now: map[string]float64{key: math.NaN()}},
		"negative": {Measured: at.Unix(), Now: map[string]float64{key: -1}},
	} {
		if KeepBaseline(dir, k) == nil {
			t.Errorf("kept against %s", name)
		}
	}
	if err := KeepBaseline(dir, Keep{Measured: at.Unix(), Now: s.Now}); err != nil {
		t.Fatal(err)
	}
	bl := load()
	if bl.Probes[key].Median != 12 || bl.Measured != at.Unix() {
		t.Errorf("keeping changed the measurement: %+v", bl)
	}
	if s := week(cfg, 20, flat(33)).Suggest(cfg, bl); s != nil {
		t.Errorf("still suggested after keeping: %q", s.Text)
	}
	if week(cfg, 20, flat(60)).Suggest(cfg, bl) == nil {
		t.Error("moved again, but not suggested")
	}

	// Back to normal for a week: the next move is a new change.
	if got := week(cfg, 20, flat(31)).Settled(bl); got != nil {
		t.Errorf("settled while moved: %v", got)
	}
	settled := week(cfg, 20, flat(13)).Settled(bl)
	if len(settled) != 1 || settled[0] != key {
		t.Fatalf("settled: %v", settled)
	}
	if err := NoteRemeasure(dir, at.Unix(), nil, settled); err != nil {
		t.Fatal(err)
	}
	if bl := load(); len(bl.Kept)+len(bl.Said) != 0 || week(cfg, 20, flat(31)).Suggest(cfg, bl) == nil {
		t.Errorf("after settling: %+v", bl)
	}

	// Saved again it's remembered; replaced, it isn't.
	KeepBaseline(dir, Keep{Measured: at.Unix(), Now: s.Now})
	save(t, dir, measured(cfg, at, 12), marchAt(2, 0, 0))
	if load().Kept[key] != 31 {
		t.Error("saving the same one again forgot it was kept")
	}
	save(t, dir, measured(cfg, marchAt(20, 9, 0), 31), marchAt(20, 9, 0))
	if bl := load(); bl.Kept != nil || bl.Said != nil || len(bl.Earlier) != 1 || bl.Earlier[0].Kept != nil {
		t.Errorf("replaced: %+v", bl)
	}
}

// From real logs: dropouts and speed tests are left out of a day's figure.
func TestReadLatencyWeek(t *testing.T) {
	freshCache(t)
	lg := newLiveLog(t, marchAt(1, 0, 0))
	lg.cfg.PingEvery = 20 * time.Second
	lg.start()
	key := "t:" + lg.cfg.Targets[0].IP.String()
	for d := 1; d <= 9; d++ {
		lg.rtt = 31
		if d == 1 {
			lg.rtt = 12
		}
		lg.until(marchAt(d, 6, 0), true)
		if d == 4 { // most of what's recorded that day is a dropout
			lg.until(marchAt(d, 21, 0), false)
		}
		if d == 5 { // and here a speed test's load, all day
			if err := AppendSpeedTest(lg.cfg.LogDir, &logstore.SpeedResult{At: marchAt(d, 6, 0).Unix(), Mode: "full", DownMbps: 50, UpMbps: 20, Secs: 15 * 3600}); err != nil {
				t.Fatal(err)
			}
			lg.rtt = 400
			lg.until(marchAt(d, 21, 0), true)
			lg.rtt = 31
		}
		lg.until(marchAt(d+1, 0, 0), true)
	}
	w := ReadLatencyWeek(lg.cfg, marchAt(9, 12, 0))
	for i, d := range w.days {
		if d[key] != 31 {
			t.Errorf("day %d: %v ms, want 31", i+2, d[key])
		}
	}
	if s := w.Suggest(lg.cfg, measured(lg.cfg, marchAt(1, 9, 0), 12)); s == nil || len(s.Now) != len(lg.cfg.Targets) || !strings.HasPrefix(s.Text, "Latency for the last 7 days has been about 31 ms to "+lg.cfg.Targets[0].Name()+" (baseline 12 ms), about 31 ms to ") {
		t.Errorf("%+v", s)
	}
}
