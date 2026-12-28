// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// testEngine runs the shipped rules (plus any extras) and records what comes
// out.
type testEngine struct {
	*RulesEngine
	lines     []string
	shown     []logstore.IncStep
	incidents []logstore.Rec
	t         time.Time
	down      bool // the internet is in a dropout
}

func newTestEngine(t *testing.T, extra map[string]string) *testEngine {
	t.Helper()
	c, err := config.BuildConfig(extra, false)
	if err != nil {
		t.Fatal(err)
	}
	te := &testEngine{t: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)}
	te.RulesEngine = NewRulesEngine(c, RulesOut{
		Line: func(_ time.Time, l string) { te.lines = append(te.lines, l) },
		Shown: func(_ time.Time, _ config.Rule, _ Subject, _ string, s logstore.IncStep) {
			if !s.End {
				te.shown = append(te.shown, s)
			}
		},
		Incident: func(_ time.Time, r logstore.Rec) { te.incidents = append(te.incidents, r) },
	})
	return te
}

var (
	tgtA = Subject{Key: "t:8.8.8.8", Name: "8.8.8.8 (Google)", Kind: "target", IP: net.ParseIP("8.8.8.8")}
	tgtB = Subject{Key: "t:1.1.1.1", Name: "1.1.1.1 (Cloudflare)", Kind: "target", IP: net.ParseIP("1.1.1.1")}
	inet = Subject{Key: "internet", Name: "internet", Kind: "internet"}
)

// round feeds one round: each target's reply time, or -1 for lost.
func (te *testEngine) round(a, b float64) {
	te.t = te.t.Add(2 * time.Second)
	xa := te.ProbeSample(tgtA.Key, a >= 0, a)
	xb := te.ProbeSample(tgtB.Key, b >= 0, b)
	allFail := a < 0 && b < 0
	te.Ping(te.t, inet, GroupSample([]Sample{xa, xb}), te.down, allFail)
	te.Ping(te.t, tgtA, xa, te.down, allFail)
	te.Ping(te.t, tgtB, xb, te.down, allFail)
	te.Tick(te.t, false)
}

func (te *testEngine) count(prefix string) int {
	n := 0
	for _, l := range te.lines {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func TestConsecutiveLossAndCooldown(t *testing.T) {
	te := newTestEngine(t, nil)
	for i := 0; i < 5; i++ {
		te.round(-1, 20)
	}
	if te.count("EVENT low Packet lost: 8.8.8.8 (Google), 1 ping lost") != 5 {
		t.Errorf("every lost ping is logged:\n%s", strings.Join(te.lines, "\n"))
	}
	if te.count("EVENT medium Consecutive loss: 8.8.8.8 (Google), 4 lost in a row (7s)") != 1 {
		t.Errorf("consecutive loss should fire once at the 4th:\n%s", strings.Join(te.lines, "\n"))
	}
	te.round(20, 20)
	if te.count("EVENT END medium Consecutive loss: 8.8.8.8 (Google), back to normal after 5 lost") != 1 {
		t.Errorf("consecutive loss should end at the first reply:\n%s", strings.Join(te.lines, "\n"))
	}
	// Shown: packet lost once (the rest are inside its cooldown), consecutive loss once.
	if len(te.shown) != 2 || te.shown[0].Title != "Packet lost" || te.shown[1].Title != "Consecutive loss" {
		t.Errorf("shown = %+v", te.shown)
	}
	in := te.Open()
	if len(in) != 1 || in[0].Sev != "medium" || in[0].Title != "Consecutive loss" || in[0].Steps[0].Repeats != 4 {
		t.Fatalf("open incident = %+v", in)
	}
	// A quiet minute closes it.
	for i := 0; i < 31; i++ {
		te.round(20, 20)
	}
	if len(te.incidents) != 1 || len(te.Open()) != 0 || te.incidents[0].End == 0 {
		t.Errorf("the incident should have closed: %+v", te.incidents)
	}
	if te.count("INCIDENT medium Consecutive loss: 3 events") != 1 {
		t.Errorf("incident line:\n%s", strings.Join(te.lines, "\n"))
	}
}

// A dropout and an extended outage are steps of one incident, and its
// severity and title follow the worst step.
func TestDropoutEscalates(t *testing.T) {
	te := newTestEngine(t, nil)
	start := te.t.Add(2 * time.Second)
	for i := 0; i < 3; i++ {
		te.round(-1, -1)
	}
	te.Dropout(te.t, "internet", start)
	te.down = true
	for i := 0; i < 30; i++ { // 60s down
		te.round(-1, -1)
	}
	te.down = false
	te.round(20, 20)
	te.DropoutEnd(te.t, te.t.Sub(start), "router to isp", false)
	if te.count("EVENT high Dropout:") != 1 || te.count("EVENT critical Extended outage: internet, down for 1m 0s") != 1 ||
		te.count("EVENT END high Dropout: down for 1m 6s, pings stopped: router to isp") != 1 {
		t.Errorf("lines:\n%s", strings.Join(te.lines, "\n"))
	}
	in := te.Open()
	if len(in) != 1 || in[0].Sev != "critical" || in[0].Title != "Extended outage" {
		t.Fatalf("one critical incident expected: %+v", in)
	}
	// Losses on the targets during the dropout aren't events of their own.
	if n := te.count("EVENT low Packet lost"); n > 6 {
		t.Errorf("%d packet lost events: the dropout should cover them", n)
	}
	// Three dropouts within an hour.
	te.Dropout(te.t, "internet", te.t)
	te.Dropout(te.t, "internet", te.t)
	if te.count("EVENT critical Repeated dropouts: 3 dropouts within 1h") != 1 {
		t.Errorf("repeated dropouts:\n%s", strings.Join(te.lines, "\n"))
	}
}

func TestQualityWindows(t *testing.T) {
	te := newTestEngine(t, map[string]string{"EVENT_HEAVY_PACKET_LOSS": "high | internet | loss over 10% for 1m"})
	// 25% loss (one of two targets loses every other ping) for over a minute.
	for i := 0; i < 35; i++ {
		a := 20.0
		if i%2 == 0 {
			a = -1
		}
		te.round(a, 20)
	}
	if te.count("EVENT high Heavy packet loss: internet, loss 25.") != 1 {
		t.Errorf("heavy loss should fire after a full minute:\n%s", strings.Join(te.lines[len(te.lines)-5:], "\n"))
	}
	if q := te.QualityTitles(); q != "Heavy packet loss" {
		t.Errorf("degraded minute = %q", q)
	}
	for i := 0; i < 35; i++ {
		te.round(20, 20)
	}
	if te.count("EVENT END high Heavy packet loss: internet, loss") != 1 {
		t.Error("heavy loss should end once the window is clean")
	}
	// Severe latency (LATENCY_SEVERE falls back to 400ms) over 2 minutes.
	for i := 0; i < 61; i++ {
		te.round(500, 450)
	}
	// It fires once the two-minute average passes 400ms.
	if te.count("EVENT high Severe latency: internet, average latency 4") != 1 {
		t.Errorf("severe latency:\n%s", strings.Join(te.lines[len(te.lines)-3:], "\n"))
	}
	if te.count("EVENT low Latency spike: 8.8.8.8 (Google), reply of 500ms (over 150ms)") != 61 {
		t.Error("every slow reply is a latency spike")
	}
	if te.count("EVENT medium Repeated latency spikes: 1.1.1.1 (Cloudflare), 4 replies over 150ms within 1m") != 1 {
		t.Error("repeated latency spikes should fire once while it keeps happening")
	}
}

func TestSignalsAndCustomRules(t *testing.T) {
	te := newTestEngine(t, map[string]string{
		"EVENT_GOOGLE_FLAKY": "high | target 8.8.8.8 | 2 lost within 30s | cooldown=1m alert=always",
		"EVENT_PACKET_LOST":  "off | any target | 1 lost",
	})
	te.round(-1, 20)
	te.round(20, 20)
	te.round(-1, 20)
	if te.count("EVENT high Google flaky: 8.8.8.8 (Google), 2 lost within 30s") != 1 || te.count("EVENT low Packet lost") != 0 {
		t.Errorf("custom rule:\n%s", strings.Join(te.lines, "\n"))
	}
	te.Signal(te.t, config.WatchDNS, config.CondAllLookups, true, false, "every DNS lookup failed on every server")
	te.Signal(te.t.Add(time.Minute), config.WatchDNS, config.CondAllLookups, false, false, "dns outage ended")
	te.Signal(te.t, config.WatchPublicIP, config.CondChanges, false, true, "from 1.2.3.4 to 5.6.7.8")
	te.Signal(te.t, config.WatchSystem, config.CondMonitorStart, false, true, "monitor started")
	for _, want := range []string{"EVENT high DNS outage: every DNS lookup failed", "EVENT END high DNS outage: dns outage ended (lasted 1m 0s)",
		"EVENT medium Public IP changed: from 1.2.3.4 to 5.6.7.8", "EVENT info Monitor: monitor started"} {
		if te.count(want) != 1 {
			t.Errorf("missing %q in:\n%s", want, strings.Join(te.lines, "\n"))
		}
	}
	// DNS and the public IP joined the open connection incident; the
	// monitor's own events make no incident.
	in := te.Open()
	if len(in) != 1 || len(in[0].Steps) != 4 {
		t.Errorf("incidents = %+v", in)
	}
	te.Tick(te.t.Add(time.Hour), true)
	if len(te.Open()) != 0 || len(te.incidents) != 1 {
		t.Error("stopping should close every incident")
	}
}

// JITTER_HIGH works like LATENCY_HIGH: a number wins, then the subject's own
// limit from the baseline, then 30 ms.
func TestJitterLimit(t *testing.T) {
	c := config.Condition{Kind: config.CondJitter, Limit: config.LimitJitter, For: time.Minute}
	te := newTestEngine(t, nil)
	if v := te.Limit(c, inet); v != config.FallbackJitterHigh {
		t.Errorf("no baseline: %v, want %v", v, config.FallbackJitterHigh)
	}
	te.Base = &Baseline{Probes: map[string]ProbeBase{"internet": {JitLimit: 12}}}
	if v := te.Limit(c, inet); v != 12 {
		t.Errorf("baseline: %v, want 12", v)
	}
	if v := te.Limit(c, tgtA); v != config.FallbackJitterHigh {
		t.Errorf("a subject the baseline doesn't have: %v, want %v", v, config.FallbackJitterHigh)
	}
	te = newTestEngine(t, map[string]string{"JITTER_HIGH": "45"})
	te.Base = &Baseline{Probes: map[string]ProbeBase{"internet": {JitLimit: 12}}}
	if v := te.Limit(c, inet); v != 45 {
		t.Errorf("a number should win: %v, want 45", v)
	}
	if r, _ := te.cfg.Rule("EVENT_HIGH_JITTER"); r.Cond.Limit != config.LimitJitter {
		t.Errorf("EVENT_HIGH_JITTER should use JITTER_HIGH: %s", r.Cond)
	}
	if te.cfg.DegJitter != 45 {
		t.Errorf("the chart's jitter line should follow JITTER_HIGH: %v", te.cfg.DegJitter)
	}
}

// A medium event inside its cooldown that opens a new incident still gives
// it a title and its opening step (#72: "INCIDENT medium : 0 events").
func TestQuietEventOpensTitledIncident(t *testing.T) {
	te := newTestEngine(t, nil)
	loss := func() {
		for i := 0; i < 5; i++ {
			te.round(-1, 20)
		}
		te.round(20, 20)
		for i := 0; i < 31; i++ { // a quiet minute closes the incident
			te.round(20, 20)
		}
	}
	loss()
	loss() // inside Consecutive loss's cooldown
	if len(te.incidents) != 2 {
		t.Fatalf("want 2 incidents, got %d:\n%s", len(te.incidents), strings.Join(te.lines, "\n"))
	}
	for _, in := range te.incidents {
		if in.Title != "Consecutive loss" || len(in.Steps) == 0 {
			t.Errorf("incident without its title or steps: %+v", in)
		}
	}
	if te.count("INCIDENT medium : ") != 0 {
		t.Errorf("untitled incident line:\n%s", strings.Join(te.lines, "\n"))
	}
}
