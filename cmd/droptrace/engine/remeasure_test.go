// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The suggestion to measure again is raised once, survives a restart without
// being raised again, and goes when the baseline is kept (#152).
func TestRemeasureSuggestedOnce(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.LogDir = t.TempDir()
	cfg.PingEvery = 20 * time.Second
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := human.StartOfDay(time.Now()).Add(12 * time.Hour)
	first := human.StartOfDay(now).AddDate(0, 0, -7)
	store.StartRaw(first, logstore.SettingsLine(cfg, false))
	for at := first; at.Before(human.StartOfDay(now)); at = at.Add(cfg.PingEvery) {
		var rs []logstore.Reply
		for _, tg := range cfg.Targets {
			rs = append(rs, logstore.Reply{IP: tg.IP.String(), RTT: 31})
		}
		store.Raw(at, logstore.PingLine(rs))
	}
	bl := &analyser.Baseline{Measured: first.Add(-time.Hour).Unix(), Probes: map[string]analyser.ProbeBase{}}
	for _, tg := range cfg.Targets {
		bl.Probes["t:"+tg.IP.String()] = analyser.ProbeBase{Name: tg.Name(), Kind: "target", Samples: 300, Median: 12, High: 42, Severe: 105, JitLimit: 10}
	}
	if err := analyser.SaveBaseline(cfg.LogDir, bl); err != nil {
		t.Fatal(err)
	}

	raised := 0
	start := func() *Monitor {
		m := &Monitor{Cfg: cfg, Store: store, Started: now.Add(-time.Hour)}
		m.Signal = func(_ time.Time, watch, cond string, on, once bool, detail string) {
			if watch != config.WatchSystem || cond != config.CondRemeasure || !once || !strings.Contains(detail, "about 31 ms to ") {
				t.Errorf("signal: %s %s %v %q", watch, cond, once, detail)
			}
			raised++
		}
		m.loadBaselineFile(now)
		return m
	}
	m := start()
	if m.suggestion() != nil {
		t.Error("suggested before looking")
	}
	if !m.weekDue(now) || m.weekDue(now) || !m.weekDue(now.AddDate(0, 0, 1)) || (&Monitor{Cfg: cfg, Base: bl, Started: now}).weekDue(now) {
		t.Error("due once a day, and not straight after a start")
	}
	m.checkWeek(now)
	m.checkWeek(now)
	if m.suggestion() == nil || raised != 1 {
		t.Fatalf("raised %d times: %+v", raised, m.suggestion())
	}
	m = start()
	m.checkWeek(now)
	s := m.suggestion()
	if s == nil || raised != 1 {
		t.Fatalf("after a restart: raised %d times: %+v", raised, s)
	}

	if err := analyser.KeepBaseline(cfg.LogDir, analyser.Keep{Measured: bl.Measured, Now: s.Now}); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(analyser.BaselinePath(cfg.LogDir), now.Add(time.Hour), now.Add(time.Hour))
	m.loadBaselineFile(now)
	if s := m.suggestion(); s != nil {
		t.Errorf("after keeping: %q", s.Text)
	}
	b, _ := os.ReadFile(logstoreSystem(t, cfg.LogDir))
	if n := strings.Count(string(b), "BASELINE Latency for"); n != 1 || strings.Contains(string(b), "new measurement") {
		t.Errorf("system log says it %d times:\n%s", n, b)
	}
}

func logstoreSystem(t *testing.T, dir string) string {
	t.Helper()
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".system.log") {
			return dir + "/" + e.Name()
		}
	}
	t.Fatal("no system log")
	return ""
}
