// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func TestBaselineFromPings(t *testing.T) {
	cfg, _ := config.BuildConfig(nil, false)
	a := &Probe{Key: "t:8.8.8.8", Kind: "target", IP: net.ParseIP("8.8.8.8"), Label: "Google"}
	b := &Probe{Key: "t:1.1.1.1", Kind: "target", IP: net.ParseIP("1.1.1.1"), Label: "Cloudflare"}
	start := time.Unix(1000, 0)
	c := NewCollector(start, analyser.BaselineFor(cfg))
	for i := 0; i < 30; i++ {
		c.Round([]PingResult{{P: a, OK: true, RTT: 10 + float64(i%3)}, {P: b, OK: true, RTT: 40}})
	}
	c.checks([]CheckResult{{OK: true, Ms: 12}, {OK: true, Ms: 20}, {OK: false}}, false)
	if c.Done(start.Add(299*time.Second)) || !c.Done(start.Add(300*time.Second)) {
		t.Error("5 minutes of measuring at 1 s pings")
	}
	bl, err := c.Result(start.Add(300*time.Second), cfg)
	if err != nil {
		t.Fatal(err)
	}
	g := bl.Probes["t:8.8.8.8"]
	// median 11, p95 12: high = max(18, 11+30, 40) = 41, severe = max(102.5, 100); jitter limit at least 10.
	if g.Median != 11 || g.P95 != 12 || g.High != 41 || g.Severe != 102.5 || g.JitLimit != 10 {
		t.Errorf("google = %+v", g)
	}
	if bl.Probes["t:1.1.1.1"].High != 70 || bl.Probes["internet"].Samples != 30 || bl.DNSMs != 12 {
		t.Errorf("baseline = %+v", bl)
	}

	// The engine's "auto" limits follow the baseline, per target.
	e := analyser.NewRulesEngine(cfg, analyser.RulesOut{Line: func(time.Time, string) {}})
	e.Base = bl
	high := config.Condition{Kind: config.CondSlow, Limit: config.LimitHigh}
	if e.Limit(high, analyser.Subject{Key: "t:8.8.8.8"}) != 41 || e.Limit(high, analyser.Subject{Key: "t:9.9.9.9"}) != config.FallbackLatencyHigh {
		t.Error("per-target limits")
	}
	cfg.LatencyHigh = 200
	if e.Limit(high, analyser.Subject{Key: "t:8.8.8.8"}) != 200 {
		t.Error("a number in the config wins")
	}

	// Unhealthy: loss and wild swings postpone it.
	c = NewCollector(start, analyser.BaselineFor(cfg))
	for i := 0; i < 30; i++ {
		c.Round([]PingResult{{P: a, OK: i%10 != 0, RTT: 10}, {P: b, OK: true, RTT: map[bool]float64{true: 400, false: 40}[i%5 == 0]}})
	}
	if _, err := c.Result(start.Add(time.Minute), cfg); err == nil || !strings.Contains(err.Error(), "lost 10.0%") || !strings.Contains(err.Error(), "swung") {
		t.Errorf("should be unstable: %v", err)
	}
}

// A speed test during the baseline (saved by the service or the terminal)
// skews it, so it's measured again (#75); one before or after doesn't count.
func TestSpeedTestDuringBaseline(t *testing.T) {
	dir := t.TempDir()
	from, to := time.Unix(10_000, 0), time.Unix(10_300, 0)
	if speedTestDuring(dir, nil, from, to) {
		t.Error("no speed tests saved, but one was found")
	}
	if err := analyser.AppendSpeedTest(dir, &logstore.SpeedResult{At: 9_900, Secs: 20, Mode: "quick"}); err != nil {
		t.Fatal(err)
	}
	if speedTestDuring(dir, nil, from, to) {
		t.Error("a test that ended before the baseline started counted")
	}
	if err := analyser.AppendSpeedTest(dir, &logstore.SpeedResult{At: 9_990, Secs: 25, Mode: "quick"}); err != nil {
		t.Fatal(err)
	}
	if !speedTestDuring(dir, nil, from, to) {
		t.Error("a test still running when the baseline started didn't count")
	}
}
