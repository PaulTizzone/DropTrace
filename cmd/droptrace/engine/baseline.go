// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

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

func NewCollector(t time.Time, dur time.Duration) *collector {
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

// Round adds one ping round, plus the internet and IPv6 as a whole (the
// average of the targets that answered).
func (c *collector) Round(res []PingResult) {
	var v4, v6 []float64
	var n4, n6 int
	for _, r := range res {
		p := r.P
		if p.IP == nil {
			continue
		}
		c.add(p.Key, p.name(), p.Kind, r.OK, r.RTT)
		switch p.Kind {
		case "target":
			n4++
			if r.OK {
				v4 = append(v4, r.RTT)
			}
		case "target6":
			n6++
			if r.OK {
				v6 = append(v6, r.RTT)
			}
		}
	}
	if n4 > 0 {
		c.add("internet", "internet", "internet", len(v4) > 0, human.Mean(v4))
	}
	if n6 > 0 {
		c.add("ipv6", "IPv6", "ipv6", len(v6) > 0, human.Mean(v6))
	}
}

func (c *collector) checks(res []CheckResult, tcp bool) {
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

// Done says whether enough has been collected.
func (c *collector) Done(t time.Time) bool { return t.Sub(c.start) >= c.dur }

// Result works out the baseline, or why the connection wasn't healthy enough
// to measure: every internet target must answer (under 2% loss) without wild
// swings (p95 no more than three times the median plus 50 ms).
func (c *collector) Result(t time.Time, cfg *config.Config) (*analyser.Baseline, error) {
	bl := &analyser.Baseline{Measured: t.Unix(), Seconds: human.Round1(t.Sub(c.start).Seconds()), Version: about.Version,
		PingEvery: cfg.PingEvery.Seconds(), Probes: map[string]analyser.ProbeBase{}}
	var problems []string
	targets := 0
	for _, key := range human.SortedKeys(c.series) {
		s := c.series[key]
		p := analyser.ProbeBase{Name: s.name, Kind: s.kind, Samples: s.sent, Loss: human.Round1(human.Pct(s.lost, s.sent))}
		if len(s.rtts) > 0 {
			sort.Float64s(s.rtts)
			p.Median = human.Round1(human.Quantile(s.rtts, 0.5))
			p.P95 = human.Round1(human.Quantile(s.rtts, 0.95))
			p.Jitter = human.Round1(human.Mean(s.jits))
			p.High, p.Severe, p.JitLimit = analyser.Limits(p.Median, p.P95, p.Jitter)
		}
		if s.kind == "target" {
			targets++
			switch {
			case len(s.rtts) == 0:
				problems = append(problems, s.name+" didn't answer")
			case p.Loss >= 2:
				problems = append(problems, fmt.Sprintf("%s lost %.1f%% of pings", s.name, p.Loss))
			case p.P95 > p.Median*3+50:
				problems = append(problems, fmt.Sprintf("%s swung from %sms to %sms", s.name, human.Ms(p.Median), human.Ms(p.P95)))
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
	bl.DNSMs = human.Round1(human.Quantile(c.dns, 0.5))
	bl.TCPMs = human.Round1(human.Quantile(c.tcp, 0.5))
	return bl, nil
}

// ---- in the monitor ----

// loadBaselineFile reads baseline.json when it's new or changed (by
// `droptrace setup`), and hands it to the rules engine.
func (m *Monitor) loadBaselineFile(t time.Time) {
	info, err := os.Stat(analyser.BaselinePath(m.Cfg.LogDir))
	if err != nil || info.ModTime().Equal(m.baseMod) {
		return
	}
	m.baseMod = info.ModTime()
	bl, err := analyser.LoadBaseline(m.Cfg.LogDir)
	if err != nil {
		m.Systemf(t, "WARNING %v", err)
		return
	}
	same := m.Base == nil || m.Base.Measured == bl.Measured // the first, or only what is kept with it changed
	m.Base, m.Coll = bl, nil
	if !same {
		m.Systemf(t, "BASELINE loaded the new measurement from %s", time.Unix(bl.Measured, 0).Format("2006-01-02 15:04"))
	}
}

// finishBaseline ends a minute of measuring: saved if the connection was
// healthy, otherwise tried again in an hour.
func (m *Monitor) finishBaseline(t time.Time) {
	c := m.Coll
	m.Coll = nil
	// A speed test loads the line on purpose: one during the measuring would
	// skew the connection's normal, so it's measured again (#75).
	if speedTestDuring(m.Cfg.LogDir, m.Speed, c.start, t) {
		m.Coll = NewCollector(t, c.dur)
		m.Systemf(t, "BASELINE measuring again for %s: a speed test ran while it was measured, and its load would skew the connection's normal", human.Dur(c.dur))
		return
	}
	bl, err := c.Result(t, m.Cfg)
	if err != nil {
		m.collRetry = t.Add(analyser.RetryAfter)
		m.Systemf(t, "BASELINE postponed: %v. Trying again at %s; the standard limits apply until then.", err, m.collRetry.Format("15:04"))
		return
	}
	bl.CGNATCheck = m.cgnat
	bl.Connection = connectionKind(m.Cfg.Interface, m.Wifi)
	var hops []netprobe.Hop
	for _, p := range m.Probes {
		if p.Kind == "hop" && p.IP != nil {
			hops = append(hops, netprobe.Hop{TTL: p.TTL, IP: p.IP.String()})
		}
	}
	sort.Slice(hops, func(a, b int) bool { return hops[a].TTL < hops[b].TTL })
	bl.FromHops(hops, func(h netprobe.Hop) string { return fmt.Sprintf("h%d:%s", h.TTL, h.IP) })
	if err := analyser.SaveBaseline(m.Cfg.LogDir, bl); err != nil {
		m.Systemf(t, "WARNING couldn't save the baseline: %v", err)
	} else if info, err := os.Stat(analyser.BaselinePath(m.Cfg.LogDir)); err == nil {
		m.baseMod = info.ModTime()
	}
	m.Base = bl
	m.Systemf(t, "BASELINE measured (locked in; \"droptrace setup\" measures again):\n%s", human.Indent(strings.TrimRight(bl.Describe(), "\n")))
}

// connectionKind says whether the internet goes over Wi-Fi or a cable, when
// that can be told.
func connectionKind(iface string, w WifiLive) string {
	if w.Connected {
		return "Wi-Fi (" + w.Adapter + ")"
	}
	return platform.WiredOrWifi(iface)
}

var ErrCantPing = errors.New("this computer won't allow pings from a normal user")

// MeasureBaseline pings the targets, the router and the first hops for a
// minute, like the monitor's own first minute, and works out a baseline. It's
// what `setup` and Re-measure in the app run. progress gets 0-1 and a note.
// Without a traceroute (a pinger that can't trace), the hop numbers
// are kept from old, so a re-measure from the app doesn't lose them.
func MeasureBaseline(ctx context.Context, cfg *config.Config, old *analyser.Baseline, progress func(frac float64, note string)) (*analyser.Baseline, error) {
	want6 := len(cfg.Targets6) > 0 && (cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && netprobe.HasGlobalIPv6()))
	pinger, err := netprobe.NewPinger(cfg.Interface, want6)
	if err != nil {
		if netprobe.IsNoRawSocket(err) {
			return nil, ErrCantPing
		}
		return nil, err
	}
	defer pinger.Close()

	var probes []*Probe
	for _, t := range cfg.Targets {
		probes = append(probes, &Probe{Key: "t:" + t.IP.String(), Kind: "target", IP: t.IP, Label: t.Label})
	}
	if want6 && pinger.Has6() {
		for _, t := range cfg.Targets6 {
			probes = append(probes, &Probe{Key: "t6:" + t.IP.String(), Kind: "target6", IP: t.IP, Label: t.Label})
		}
	}
	gwIP := human.ParseIPOrNil(cfg.Gateway)
	if cfg.Gateway == "auto" {
		gwIP = netprobe.DefaultGateway(cfg.Interface)
	}
	if gwIP != nil {
		probes = append(probes, &Probe{Key: "g:" + gwIP.String(), Kind: "gateway", IP: gwIP, Label: "your router"})
	}
	for _, l := range cfg.LanAddrs {
		if gwIP == nil || !l.IP.Equal(gwIP) {
			probes = append(probes, &Probe{Key: "l:" + l.IP.String(), Kind: "lan", IP: l.IP, Label: l.Label})
		}
	}
	progress(0, "finding the route")
	var hopList []netprobe.Hop
	if cfg.HopCount > 0 {
		trace := pinger.Traceroute(cfg.Targets[0].IP, cfg.TraceMaxHops)
		limit := hopLimit(cfg, gwIP, trace)
		for _, h := range trace {
			if h.TTL > limit || h.Reached {
				break
			}
			if h.IP == "" {
				continue
			}
			hopList = append(hopList, h)
			probes = append(probes, &Probe{Key: fmt.Sprintf("h%d:%s", h.TTL, h.IP), Kind: "hop", TTL: h.TTL, IP: human.ParseIPOrNil(h.IP)})
		}
	}
	note := fmt.Sprintf("pinging %d targets", len(cfg.Targets))
	if gwIP != nil {
		note += ", your router"
	}
	switch n := len(cfg.LanAddrs); n {
	case 0:
	case 1:
		note += ", 1 LAN address"
	default:
		note += fmt.Sprintf(", %d LAN addresses", n)
	}
	if len(hopList) > 0 {
		note += fmt.Sprintf(" and %d hops", len(hopList))
	}

	start := time.Now()
	c := NewCollector(start, analyser.BaselineFor(cfg))
	var mu sync.Mutex
	go func() { // DNS and TCP times, a few times while measuring
		for i := 0; i < 3 && ctx.Err() == nil; i++ {
			d := runDNSChecks(cfg.DNSServers, cfg.DNSNames, cfg.Interface)
			t := RunTCPChecks(cfg.TCPChecks, cfg.Interface)
			mu.Lock()
			c.checks(d, false)
			c.checks(t, true)
			mu.Unlock()
			time.Sleep(c.dur / 3)
		}
	}()
	for !c.Done(time.Now()) {
		next := time.Now().Truncate(cfg.PingEvery).Add(cfg.PingEvery)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Until(next)):
		}
		res := make([]PingResult, len(probes))
		var wg sync.WaitGroup
		for i, p := range probes {
			wg.Add(1)
			go func(i int, p *Probe) {
				defer wg.Done()
				r, ok, _ := pinger.Probe(p.IP, 0, cfg.PingTimeout)
				res[i] = PingResult{P: p, OK: ok && r.Kind == netprobe.KindEcho, RTT: float64(r.RTT.Microseconds()) / 1000}
			}(i, p)
		}
		wg.Wait()
		mu.Lock()
		c.Round(res)
		mu.Unlock()
		progress(math.Min(time.Since(start).Seconds()/c.dur.Seconds(), 1), note)
	}
	mu.Lock()
	bl, err := c.Result(time.Now(), cfg)
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	if len(hopList) > 0 {
		bl.FromHops(hopList, func(h netprobe.Hop) string { return fmt.Sprintf("h%d:%s", h.TTL, h.IP) })
	} else if old != nil { // no traceroute here: keep what the last one knew
		for k, p := range old.Probes {
			if p.Kind == "hop" {
				bl.Probes[k] = p
			}
		}
		bl.ISPHop = old.ISPHop
	}
	if old != nil {
		bl.CGNATCheck = old.CGNATCheck // setup doesn't trace the public IP: keep what the monitor found
	}
	bl.Connection = connectionKind(cfg.Interface, WifiLive{})
	return bl, nil
}

// speedTestDuring says whether a speed test ran between from and to: one
// saved in speedtests.json (from the service or `droptrace speedtest`), or
// one the service is running now.
func speedTestDuring(logDir string, running *SpeedTests, from, to time.Time) bool {
	if running != nil && running.Status().State == "running" {
		return true
	}
	for _, r := range analyser.LoadSpeedTests(logDir) {
		if s, e := r.Span(); s <= to.Unix() && e >= from.Unix() {
			return true
		}
	}
	return false
}

// SpeedTestDuring is speedTestDuring for Re-measure, which measures outside
// the monitor: a test the service is running counts through its status file.
func SpeedTestDuring(logDir string, from, to time.Time) bool {
	if s, err := ReadSpeedStatus(logDir); err == nil && s.State == "running" {
		return true
	}
	return speedTestDuring(logDir, nil, from, to)
}
