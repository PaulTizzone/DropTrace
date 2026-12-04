package main

import (
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBaselineFromPings(t *testing.T) {
	cfg, _ := buildConfig(nil, false)
	a := &probe{key: "t:8.8.8.8", kind: "target", ip: net.ParseIP("8.8.8.8"), label: "Google"}
	b := &probe{key: "t:1.1.1.1", kind: "target", ip: net.ParseIP("1.1.1.1"), label: "Cloudflare"}
	start := time.Unix(1000, 0)
	c := newCollector(start)
	for i := 0; i < 30; i++ {
		c.round([]pingResult{{p: a, ok: true, rtt: 10 + float64(i%3)}, {p: b, ok: true, rtt: 40}})
	}
	c.checks([]checkResult{{OK: true, Ms: 12}, {OK: true, Ms: 20}, {OK: false}}, false)
	if c.done(start.Add(59*time.Second)) || !c.done(start.Add(60*time.Second)) {
		t.Error("a minute of measuring")
	}
	bl, err := c.result(start.Add(60*time.Second), cfg)
	if err != nil {
		t.Fatal(err)
	}
	g := bl.Probes["t:8.8.8.8"]
	// median 11, p95 12: high = max(18, 31) = 31, severe = 77.5; jitter limit at least 10.
	if g.Median != 11 || g.P95 != 12 || g.High != 31 || g.Severe != 77.5 || g.JitLimit != 10 {
		t.Errorf("google = %+v", g)
	}
	if bl.Probes["t:1.1.1.1"].High != 60 || bl.Probes["internet"].Samples != 30 || bl.DNSMs != 12 {
		t.Errorf("baseline = %+v", bl)
	}

	// The engine's "auto" limits follow the baseline, per target.
	e := newEngine(cfg, EngineOut{Line: func(time.Time, string) {}})
	e.base = bl
	high := Condition{Kind: condSlow, Limit: limitHigh}
	if e.limit(high, subject{key: "t:8.8.8.8"}) != 31 || e.limit(high, subject{key: "t:9.9.9.9"}) != fallbackLatencyHigh {
		t.Error("per-target limits")
	}
	cfg.LatencyHigh = 200
	if e.limit(high, subject{key: "t:8.8.8.8"}) != 200 {
		t.Error("a number in the config wins")
	}

	// Unhealthy: loss and wild swings postpone it.
	c = newCollector(start)
	for i := 0; i < 30; i++ {
		c.round([]pingResult{{p: a, ok: i%10 != 0, rtt: 10}, {p: b, ok: true, rtt: map[bool]float64{true: 400, false: 40}[i%5 == 0]}})
	}
	if _, err := c.result(start.Add(time.Minute), cfg); err == nil || !strings.Contains(err.Error(), "lost 10.0%") || !strings.Contains(err.Error(), "swung") {
		t.Errorf("should be unstable: %v", err)
	}
}

func TestBaselineFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadBaseline(dir); err == nil {
		t.Error("no file yet")
	}
	bl := &Baseline{Measured: 5, Probes: map[string]ProbeBase{"internet": {Name: "internet", Kind: "internet", Median: 9, High: 29, Severe: 72.5}}}
	if err := saveBaseline(dir, bl); err != nil {
		t.Fatal(err)
	}
	got, err := loadBaseline(dir)
	if err != nil || got.Probes["internet"].High != 29 || !strings.Contains(got.describe(), "internet") {
		t.Errorf("%+v %v", got, err)
	}
}

// In user mode (the Flatpak) the config and logs are the person's own.
func TestUserModePaths(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("user mode is for the Linux desktop app")
	}
	t.Setenv("DT_CONFIG", "")
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", "/home/paul/.config")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/paul")
	if p := defaultConfigPath(); p != "/home/paul/.config/droptrace/droptrace.conf" {
		t.Errorf("config %s", p)
	}
	if p := defaultLogDir(); p != "/home/paul/.local/state/droptrace" {
		t.Errorf("logs %s", p)
	}
	if p := systemLogDir(); p == defaultLogDir() {
		t.Error("the system's log folder is still the system's")
	}
}
