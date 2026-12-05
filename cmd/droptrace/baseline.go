package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Dynamic setup measures the connection once, while it's healthy, and keeps
// the result as baseline.json beside the logs (it's state, not config). The
// "auto" limits (LATENCY_HIGH, LATENCY_SEVERE, JITTER_HIGH) come from it, per
// target. It locks in: nothing re-measures by itself once it has succeeded.
// Only `droptrace setup` (or Re-measure in the app) does.
//
// The monitor measures from its own pings, so there's no extra traffic: the
// first few minutes after a start with DYNAMIC_SETUP on and no baseline. If
// the connection isn't healthy then, it tries again an hour later (and on
// every start) until it succeeds once.

const (
	baselineFile  = "baseline.json"
	baselinePings = 250 // pings per target, so p95 means something
	baselineMin   = 5 * time.Minute
	baselineMax   = 30 * time.Minute
	retryAfter    = time.Hour

	// Floors for the "auto" limits, so a baseline taken on a quiet afternoon
	// doesn't turn ordinary evening congestion into high latency.
	highFloorMs    = 40
	highOverMedian = 30
	severeFloorMs  = 100
)

// baselineFor is how long a baseline measures: long enough for baselinePings
// pings per target, at least 5 minutes, at most 30.
func baselineFor(cfg *Config) time.Duration {
	d := time.Duration(baselinePings) * cfg.PingEvery
	return min(max(d, baselineMin), baselineMax)
}

// limits works out the high, severe and jitter limits from a measurement.
func limits(median, p95, jitter float64) (high, severe, jit float64) {
	high = math.Max(math.Max(p95*1.5, median+highOverMedian), highFloorMs)
	severe = math.Max(high*2.5, severeFloorMs)
	jit = math.Max(jitter*3, 10)
	return round1(high), round1(severe), round1(jit)
}

// ProbeBase is one probe's (or the internet's) measured normal.
type ProbeBase struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"` // target, target6, gateway, hop, internet, ipv6
	Samples  int     `json:"samples"`
	Loss     float64 `json:"loss_pct"`
	Median   float64 `json:"median_ms"`
	P95      float64 `json:"p95_ms"`
	Jitter   float64 `json:"jitter_ms"`
	High     float64 `json:"high_ms"`      // max(p95 x 1.5, median + 30, 40)
	Severe   float64 `json:"severe_ms"`    // max(high x 2.5, 100)
	JitLimit float64 `json:"jitter_limit"` // max(jitter x 3, 10)
}

// Baseline is what dynamic setup measured.
type Baseline struct {
	Format     int                  `json:"format"` // stateFormat (migrate.go); 0 before it was written
	Measured   int64                `json:"measured"`
	Seconds    float64              `json:"seconds"`
	Version    string               `json:"version"`
	PingEvery  float64              `json:"ping_every"`
	Probes     map[string]ProbeBase `json:"probes"`
	ISPHop     string               `json:"isp_hop,omitempty"`     // key of the first hop past your network
	DNSMs      float64              `json:"dns_ms,omitempty"`      // median lookup time
	TCPMs      float64              `json:"tcp_ms,omitempty"`      // median connect time
	IPv6       bool                 `json:"ipv6"`                  // IPv6 targets answered
	CGNAT      string               `json:"cgnat,omitempty"`       // v0.1.0-alpha only: a hop in 100.64.0.0/10 (ignored: it proves nothing)
	CGNATCheck string               `json:"cgnat_check,omitempty"` // "yes" or "no": tracing the public IP (checkCGNAT)
	Connection string               `json:"connection,omitempty"`
}

// targetPings is the fewest pings any internet target got while measuring.
func (bl *Baseline) targetPings() int {
	n := 0
	for _, p := range bl.Probes {
		if p.Kind == "target" && (n == 0 || p.Samples < n) {
			n = p.Samples
		}
	}
	return n
}

func baselinePath(logDir string) string { return filepath.Join(logDir, baselineFile) }

func loadBaseline(logDir string) (*Baseline, error) {
	b, err := os.ReadFile(baselinePath(logDir))
	if err != nil {
		return nil, err
	}
	var bl Baseline
	if err := json.Unmarshal(b, &bl); err != nil {
		return nil, fmt.Errorf("%s is damaged: %v", baselinePath(logDir), err)
	}
	if err := stateTooNew(baselinePath(logDir), bl.Format); err != nil {
		return nil, err
	}
	return &bl, nil
}

func saveBaseline(logDir string, bl *Baseline) error {
	bl.Format = stateFormat
	b, err := json.MarshalIndent(bl, "", "  ")
	if err != nil {
		return err
	}
	p := baselinePath(logDir)
	if err := os.WriteFile(p+".new", append(b, '\n'), 0o640); err != nil {
		return err
	}
	return replaceFile(p+".new", p)
}

// limit is the baseline's high or severe latency for a subject, or 0.
func (bl *Baseline) limit(key string, severe bool) float64 {
	if bl == nil {
		return 0
	}
	p, ok := bl.Probes[key]
	if !ok {
		return 0
	}
	if severe {
		return p.Severe
	}
	return p.High
}

// jitterLimit is the baseline's jitter limit for a subject, or 0.
func (bl *Baseline) jitterLimit(key string) float64 {
	if bl == nil {
		return 0
	}
	return bl.Probes[key].JitLimit
}

// ---- measuring ----

type baseSeries struct {
	name, kind string
	sent, lost int
	rtts       []float64
	jits       []float64
	last       float64
	hasLast    bool
}

// collector gathers a few minutes of pings (and DNS/TCP times) for a baseline.
type collector struct {
	start  time.Time
	dur    time.Duration
	series map[string]*baseSeries
	dns    []float64
	tcp    []float64
}

func newCollector(t time.Time, dur time.Duration) *collector {
	return &collector{start: t, dur: dur, series: map[string]*baseSeries{}}
}

func (c *collector) add(key, name, kind string, ok bool, rtt float64) {
	s := c.series[key]
	if s == nil {
		s = &baseSeries{name: name, kind: kind}
		c.series[key] = s
	}
	s.sent++
	if !ok {
		s.lost++
		return
	}
	s.rtts = append(s.rtts, rtt)
	if s.hasLast {
		s.jits = append(s.jits, math.Abs(rtt-s.last))
	}
	s.last, s.hasLast = rtt, true
}

// round adds one ping round, plus the internet and IPv6 as a whole (the
// average of the targets that answered).
func (c *collector) round(res []pingResult) {
	var v4, v6 []float64
	var n4, n6 int
	for _, r := range res {
		p := r.p
		if p.ip == nil {
			continue
		}
		c.add(p.key, p.name(), p.kind, r.ok, r.rtt)
		switch p.kind {
		case "target":
			n4++
			if r.ok {
				v4 = append(v4, r.rtt)
			}
		case "target6":
			n6++
			if r.ok {
				v6 = append(v6, r.rtt)
			}
		}
	}
	if n4 > 0 {
		c.add("internet", "internet", "internet", len(v4) > 0, mean(v4))
	}
	if n6 > 0 {
		c.add("ipv6", "IPv6", "ipv6", len(v6) > 0, mean(v6))
	}
}

func (c *collector) checks(res []checkResult, tcp bool) {
	for _, r := range res {
		if !r.OK {
			continue
		}
		if tcp {
			c.tcp = append(c.tcp, r.Ms)
		} else {
			c.dns = append(c.dns, r.Ms)
		}
	}
}

// done says whether enough has been collected.
func (c *collector) done(t time.Time) bool { return t.Sub(c.start) >= c.dur }

// result works out the baseline, or why the connection wasn't healthy enough
// to measure: every internet target must answer (under 2% loss) without wild
// swings (p95 no more than three times the median plus 50 ms).
func (c *collector) result(t time.Time, cfg *Config) (*Baseline, error) {
	bl := &Baseline{Measured: t.Unix(), Seconds: round1(t.Sub(c.start).Seconds()), Version: version,
		PingEvery: cfg.PingEvery.Seconds(), Probes: map[string]ProbeBase{}}
	var problems []string
	targets := 0
	for _, key := range sortedKeys(c.series) {
		s := c.series[key]
		p := ProbeBase{Name: s.name, Kind: s.kind, Samples: s.sent, Loss: round1(pct(s.lost, s.sent))}
		if len(s.rtts) > 0 {
			sort.Float64s(s.rtts)
			p.Median = round1(quantile(s.rtts, 0.5))
			p.P95 = round1(quantile(s.rtts, 0.95))
			p.Jitter = round1(mean(s.jits))
			p.High, p.Severe, p.JitLimit = limits(p.Median, p.P95, p.Jitter)
		}
		if s.kind == "target" {
			targets++
			switch {
			case len(s.rtts) == 0:
				problems = append(problems, s.name+" didn't answer")
			case p.Loss >= 2:
				problems = append(problems, fmt.Sprintf("%s lost %.1f%% of pings", s.name, p.Loss))
			case p.P95 > p.Median*3+50:
				problems = append(problems, fmt.Sprintf("%s swung from %sms to %sms", s.name, fmtMs(p.Median), fmtMs(p.P95)))
			}
		}
		if s.kind == "target6" && len(s.rtts) > 0 {
			bl.IPv6 = true
		}
		if len(s.rtts) > 0 || s.kind == "target" {
			bl.Probes[key] = p
		}
	}
	if targets == 0 {
		problems = append(problems, "no internet target was pinged")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("connection unstable: %s", strings.Join(problems, "; "))
	}
	sort.Float64s(c.dns)
	sort.Float64s(c.tcp)
	bl.DNSMs = round1(quantile(c.dns, 0.5))
	bl.TCPMs = round1(quantile(c.tcp, 0.5))
	return bl, nil
}

// fromHops records what the route says: the first hop past your network.
func (bl *Baseline) fromHops(hops []Hop, keyOf func(Hop) string) {
	for i, h := range hops {
		if h.IP == "" {
			continue
		}
		if bl.ISPHop == "" && !homeAddr(net.ParseIP(h.IP)) && i > 0 {
			bl.ISPHop = keyOf(h)
		}
	}
}

func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

// describe is the baseline as text, for `check` and `setup`.
func (bl *Baseline) describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Measured %s over %s.\n", time.Unix(bl.Measured, 0).Format("2006-01-02 15:04"), fmtDur(time.Duration(bl.Seconds)*time.Second))
	order := map[string]int{"internet": 0, "ipv6": 1, "target": 2, "target6": 3, "gateway": 4, "hop": 5}
	keys := sortedKeys(bl.Probes)
	sort.SliceStable(keys, func(a, c int) bool { return order[bl.Probes[keys[a]].Kind] < order[bl.Probes[keys[c]].Kind] })
	fmt.Fprintf(&b, "  %-32s %6s %8s %8s %8s %8s %8s\n", "", "pings", "median", "p95", "jitter", "high", "severe")
	for _, k := range keys {
		p := bl.Probes[k]
		name := p.Name
		if k == bl.ISPHop {
			name += " (ISP)"
		}
		if p.Median == 0 {
			fmt.Fprintf(&b, "  %-32s no replies\n", truncate(name, 32))
			continue
		}
		fmt.Fprintf(&b, "  %-32s %6d %6sms %6sms %6sms %6sms %6sms\n", truncate(name, 32), p.Samples, fmtMs(p.Median), fmtMs(p.P95), fmtMs(p.Jitter), fmtMs(p.High), fmtMs(p.Severe))
	}
	var extra []string
	if bl.DNSMs > 0 {
		extra = append(extra, "DNS lookups "+fmtMs(bl.DNSMs)+"ms")
	}
	if bl.TCPMs > 0 {
		extra = append(extra, "TCP connects "+fmtMs(bl.TCPMs)+"ms")
	}
	if bl.IPv6 {
		extra = append(extra, "IPv6 works")
	}
	switch bl.CGNATCheck {
	case "yes":
		extra = append(extra, "public IP not on your equipment (CGNAT)")
	case "no":
		extra = append(extra, "public IP on your equipment (no CGNAT)")
	}
	if bl.Connection != "" {
		extra = append(extra, bl.Connection)
	}
	if len(extra) > 0 {
		b.WriteString("  " + strings.Join(extra, " · ") + "\n")
	}
	return b.String()
}

// ---- in the monitor ----

// loadBaselineFile reads baseline.json when it's new or changed (by
// `droptrace setup`), and hands it to the rules engine.
func (m *Monitor) loadBaselineFile(t time.Time) {
	info, err := os.Stat(baselinePath(m.cfg.LogDir))
	if err != nil || info.ModTime().Equal(m.baseMod) {
		return
	}
	m.baseMod = info.ModTime()
	bl, err := loadBaseline(m.cfg.LogDir)
	if err != nil {
		m.logf(t, "WARNING %v", err)
		return
	}
	first := m.base == nil
	m.base, m.coll = bl, nil
	if m.eng != nil {
		m.eng.base = bl
	}
	if !first {
		m.logf(t, "BASELINE loaded the new measurement from %s", time.Unix(bl.Measured, 0).Format("2006-01-02 15:04"))
	}
}

// finishBaseline ends a minute of measuring: saved if the connection was
// healthy, otherwise tried again in an hour.
func (m *Monitor) finishBaseline(t time.Time) {
	c := m.coll
	m.coll = nil
	bl, err := c.result(t, m.cfg)
	if err != nil {
		m.collRetry = t.Add(retryAfter)
		m.logf(t, "BASELINE postponed: %v. Trying again at %s; the standard limits apply until then.", err, m.collRetry.Format("15:04"))
		return
	}
	bl.CGNATCheck = m.cgnat
	bl.Connection = connectionKind(m.cfg.Interface, m.wifi)
	var hops []Hop
	for _, p := range m.probes {
		if p.kind == "hop" && p.ip != nil {
			hops = append(hops, Hop{TTL: p.ttl, IP: p.ip.String()})
		}
	}
	sort.Slice(hops, func(a, b int) bool { return hops[a].TTL < hops[b].TTL })
	bl.fromHops(hops, func(h Hop) string { return fmt.Sprintf("h%d:%s", h.TTL, h.IP) })
	if err := saveBaseline(m.cfg.LogDir, bl); err != nil {
		m.logf(t, "WARNING couldn't save the baseline: %v", err)
	} else if info, err := os.Stat(baselinePath(m.cfg.LogDir)); err == nil {
		m.baseMod = info.ModTime()
	}
	m.base, m.eng.base = bl, bl
	m.logf(t, "BASELINE measured (locked in; \"droptrace setup\" measures again):\n%s", indent(strings.TrimRight(bl.describe(), "\n")))
	m.event(t, Rec{Type: "baseline", Title: "Connection measured", Detail: baselineSummary(bl)})
}

// baselineSummary is the baseline in a line.
func baselineSummary(bl *Baseline) string {
	in, ok := bl.Probes["internet"]
	if !ok {
		return "measured"
	}
	return fmt.Sprintf("internet latency %sms (high from %sms, severe from %sms), jitter %sms",
		fmtMs(in.Median), fmtMs(in.High), fmtMs(in.Severe), fmtMs(in.Jitter))
}

// connectionKind says whether the internet goes over Wi-Fi or a cable, when
// that can be told.
func connectionKind(iface string, w WifiLive) string {
	if w.Connected {
		return "Wi-Fi (" + w.Adapter + ")"
	}
	return wiredOrWifi(iface)
}
