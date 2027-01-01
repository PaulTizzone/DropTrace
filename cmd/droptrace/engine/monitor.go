// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/trigger"
)

// The engine measures and writes the raw log; the analyser, reading the raw
// log, concludes (dev-docs/design/architecture.md). What the engine keeps is
// for measuring (which hops to ping, when to trace) and for the live status.

// ---- probes ----

type Probe struct {
	Key   string `json:"-"`
	Kind  string `json:"-"` // target, target6, gateway, lan (LAN_ADDRESSES), hop
	IP    net.IP `json:"-"`
	Label string `json:"-"`
	TTL   int    `json:"-"` // hops only
}

func (p *Probe) name() string {
	switch p.Kind {
	case "hop":
		if p.IP == nil {
			return fmt.Sprintf("hop %d (silent)", p.TTL)
		}
		return fmt.Sprintf("hop %d %s", p.TTL, p.IP)
	case "gateway":
		return "gateway " + p.IP.String()
	case "lan":
		if p.Label != "" {
			return "LAN " + p.IP.String() + " (" + p.Label + ")"
		}
		return "LAN " + p.IP.String()
	}
	if p.Label != "" {
		return p.IP.String() + " (" + p.Label + ")"
	}
	return p.IP.String()
}

type Monitor struct {
	Cfg    *config.Config   `json:"-"`
	Store  *logstore.Store  `json:"-"`
	Pinger *netprobe.Pinger `json:"-"`
	IPv6   bool             `json:"-"`
	// Live is the analyser following the raw log, which the status takes its
	// conclusions from (nil in tests).
	Live *analyser.Live `json:"-"`
	// Signal hands the analyser's rules a condition that isn't in the raw
	// log: low disk space, a web login lockout.
	Signal func(t time.Time, watch, cond string, on, once bool, detail string) `json:"-"`

	Mu      sync.RWMutex `json:"-"`
	Started time.Time    `json:"-"`
	Probes  []*Probe     `json:"-"`
	GwIP    net.IP       `json:"-"`
	// Inet is the engine's dropout trigger: every IPv4 target missing
	// DROP_AFTER rounds in a row. It starts a traceroute and the TCP checks
	// every 2 s; whether and where it was a dropout is the analyser's to say.
	Inet        trigger.Streak `json:"-"`
	dropN       int            // dropouts started and ended: a TCP burst runs while it's unchanged
	Minute      int64          `json:"-"`
	hopsWatched int            // hops being pinged now (HOP_COUNT, or what "auto" chose)
	PublicIP    string         `json:"-"`
	publicIPNow chan struct{}  // a public IP check straight away: the connection is back (#92)
	cgnat       string         // what the trace to the public IP last found: "yes", "no", "" (can't tell)
	cgnatFor    string         // the public IP it last ran for
	cgnatAt     time.Time
	ClockOK     int    `json:"-"` // 1 synced, 0 not, -1 unknown
	clockWhy    string // the system's reason, for an unknown state (status only: never logged)
	day         string
	compressed  string        // the day the files before it were compressed
	Cleanup     CleanupResult `json:"-"`

	pause trigger.Pause // which rounds count: none asleep, and none missed while waiting for the network after a pause

	linkDown        map[string]bool    // adapters and Wi-Fi down now ("wifi:Wi-Fi"): a second "down" isn't written
	lastUpdateCheck time.Time          // the last update check logged (UpdateChecked)
	updateSteps     []time.Time        // the update steps logged in the last minute (UpdateStepped)
	diagMu          sync.Mutex         // one Diagnostics change at a time (diagnostics.go)
	diagChanges     []time.Time        // the Diagnostics changes in the last minute
	Wifi            WifiLive           `json:"-"` // latest Wi-Fi state
	Base            *analyser.Baseline `json:"-"`
	baseMod         time.Time          // baseline.json's time, to notice `droptrace setup` changing it
	Coll            *collector         `json:"-"` // measuring the baseline
	collRetry       time.Time          // when to try measuring again
	week            remeasure          // whether measuring again looks worthwhile (remeasure.go)

	Speed   *SpeedTests `json:"-"` // speed tests people ask for (speedservice.go), and scheduled ones (speedschedule.go)
	traffic Traffic     // the latest, for the scheduled tests
}

// WifiLive is what the dashboard shows about Wi-Fi.
type WifiLive struct {
	Adapter   string `json:"adapter,omitempty"`
	SSID      string `json:"ssid,omitempty"`
	Quality   int    `json:"quality,omitempty"`
	Connected bool   `json:"connected"`
}

func NewMonitor(cfg *config.Config, store *logstore.Store, pinger *netprobe.Pinger) *Monitor {
	m := &Monitor{Cfg: cfg, Store: store, Pinger: pinger, ClockOK: -1, linkDown: map[string]bool{}, publicIPNow: make(chan struct{}, 1)}
	m.Inet = trigger.Streak{After: cfg.DropAfter}
	m.pause.Every = cfg.PingEvery
	m.Speed = NewSpeedTests(cfg, func(r *logstore.SpeedResult) error {
		if m.Store == nil {
			return errors.New("the monitor has no logs")
		}
		return RecordSpeedTest(m.Store, cfg.LogDir, r)
	})
	for _, t := range cfg.Targets {
		m.Probes = append(m.Probes, &Probe{Key: "t:" + t.IP.String(), Kind: "target", IP: t.IP, Label: t.Label})
	}
	for _, l := range cfg.LanAddrs {
		m.Probes = append(m.Probes, &Probe{Key: "l:" + l.IP.String(), Kind: "lan", IP: l.IP, Label: l.Label})
	}
	m.IPv6 = cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && netprobe.HasGlobalIPv6())
	if m.IPv6 && pinger != nil && pinger.Has6() {
		for _, t := range cfg.Targets6 {
			m.Probes = append(m.Probes, &Probe{Key: "t6:" + t.IP.String(), Kind: "target6", IP: t.IP, Label: t.Label})
		}
	} else {
		m.IPv6 = false
	}
	return m
}

// Systemf writes to the system log: DropTrace's own operations. What the
// engine measures goes in the raw log (m.Store.Raw, with the lines
// logstore/raw.go makes).
func (m *Monitor) Systemf(t time.Time, format string, a ...any) {
	m.Store.System(t, fmt.Sprintf(format, a...))
}

// signal passes the analyser's rules a condition that isn't in the raw log.
func (m *Monitor) signal(t time.Time, watch, cond string, on, once bool, detail string) {
	if m.Signal != nil {
		m.Signal(t, watch, cond, on, once, detail)
	}
}

// canTrace says whether traceroutes can run: the "time exceeded" replies
// must reach the pinger (raw sockets, or ping sockets with an error queue).
func (m *Monitor) canTrace() bool { return m.Pinger != nil && m.Pinger.CanTrace() }

// burstTCP says whether a dropout starts TCP checks every 2 s.
func (m *Monitor) burstTCP() bool { return m.Cfg.TCPEvery > 0 && len(m.Cfg.TCPChecks) > 0 }

// ---- gateway and hops ----

func (m *Monitor) gatewayProbe() *Probe {
	for _, p := range m.Probes {
		if p.Kind == "gateway" {
			return p
		}
	}
	return nil
}

func (m *Monitor) refreshGateway(t time.Time) {
	var ip net.IP
	switch m.Cfg.Gateway {
	case "off":
		return
	case "auto":
		ip = netprobe.DefaultGateway(m.Cfg.Interface)
	default:
		ip = net.ParseIP(m.Cfg.Gateway).To4()
	}
	gp := m.gatewayProbe()
	if ip == nil {
		if gp == nil && m.GwIP == nil {
			return
		}
		if gp != nil && m.Cfg.Gateway == "auto" && m.GwIP != nil {
			return // keep the last known gateway while there's no default route
		}
		return
	}
	if gp != nil && gp.IP.Equal(ip) {
		return
	}
	if gp != nil {
		m.Store.Raw(t, logstore.RouterLine(ip.String(), gp.IP.String()))
		gp.IP = ip
		gp.Key = "g:" + ip.String()
	} else {
		m.Store.Raw(t, logstore.RouterLine(ip.String(), ""))
		m.Probes = append(m.Probes, &Probe{Key: "g:" + ip.String(), Kind: "gateway", IP: ip, Label: "your router"})
	}
	m.GwIP = ip
	m.sortProbes()
}

func (m *Monitor) sortProbes() {
	order := map[string]int{"gateway": 0, "lan": 1, "hop": 2, "target": 3, "target6": 4}
	sort.SliceStable(m.Probes, func(a, b int) bool {
		pa, pb := m.Probes[a], m.Probes[b]
		if order[pa.Kind] != order[pb.Kind] {
			return order[pa.Kind] < order[pb.Kind]
		}
		return pa.TTL < pb.TTL
	})
}

// hopLimit is how many hops of this traceroute to watch: HOP_COUNT, or with
// "auto" up to the first ISP hop (public or CGNAT) and one more, so a break on
// the line can be told from one inside the ISP.
func (m *Monitor) hopLimit(hops []netprobe.Hop) int {
	return hopLimit(m.Cfg, m.GwIP, hops)
}

func hopLimit(cfg *config.Config, gw net.IP, hops []netprobe.Hop) int {
	return trigger.HopLimit(cfg.HopAuto, cfg.HopCount, cfg.TraceMaxHops, gw, hops)
}

// hopsText describes the hops being watched, for the log and the status.
func (m *Monitor) hopsText() string {
	if m.Cfg.HopAuto {
		if m.hopsWatched == 0 {
			return "auto (none found yet)"
		}
		return fmt.Sprintf("auto (%d)", m.hopsWatched)
	}
	return fmt.Sprint(m.Cfg.HopCount)
}

// updateHops points hop monitoring at the first hops of a traceroute.
func (m *Monitor) updateHops(t time.Time, hops []netprobe.Hop) {
	if m.Cfg.HopCount == 0 {
		return
	}
	any := false
	for _, h := range hops {
		if h.IP != "" {
			any = true
		}
	}
	if !any {
		return
	}
	limit := m.hopLimit(hops)
	m.hopsWatched = limit
	for _, p := range append([]*Probe(nil), m.Probes...) {
		if p.Kind == "hop" && p.TTL > limit {
			m.removeProbe(p)
		}
	}
	reached := false
	for ttl := 1; ttl <= limit; ttl++ {
		var ip net.IP
		if ttl <= len(hops) && hops[ttl-1].IP != "" && !hops[ttl-1].Reached {
			ip = net.ParseIP(hops[ttl-1].IP)
		}
		var hp *Probe
		for _, p := range m.Probes {
			if p.Kind == "hop" && p.TTL == ttl {
				hp = p
			}
		}
		if reached || (ttl <= len(hops) && hops[ttl-1].Reached) {
			// The target itself is this close: no more hops to watch.
			reached = true
			if hp != nil {
				m.removeProbe(hp)
			}
			continue
		}
		if hp == nil {
			hp = &Probe{Kind: "hop", TTL: ttl}
			m.Probes = append(m.Probes, hp)
		}
		if (hp.IP == nil && ip == nil) || (hp.IP != nil && ip != nil && hp.IP.Equal(ip)) {
			continue
		}
		if ip == nil && hp.IP != nil {
			continue // a hop that went quiet in one traceroute keeps its last address
		}
		hp.IP = ip
		hp.Key = fmt.Sprintf("h%d:%s", ttl, ip)
		if m.GwIP != nil && ip != nil && ip.Equal(m.GwIP) {
			hp.Label = "your router"
		} else if ip != nil && netprobe.IsCGNAT(ip.String()) {
			hp.Label = "shared range"
		} else if ip != nil && ip.IsPrivate() {
			hp.Label = "private"
		} else {
			hp.Label = ""
		}
	}
	m.sortProbes()
}

// pingedAsRoute says whether p is a LAN address that's already pinged as the
// router or a watched hop (a modem that isn't bridged shows in a traceroute),
// so it isn't pinged twice: the router's or hop's replies stand for it.
func (m *Monitor) pingedAsRoute(p *Probe) bool {
	if p.Kind != "lan" {
		return false
	}
	for _, q := range m.Probes {
		if (q.Kind == "gateway" || q.Kind == "hop") && q.IP != nil && q.IP.Equal(p.IP) {
			return true
		}
	}
	return false
}

func (m *Monitor) removeProbe(p *Probe) {
	for i, q := range m.Probes {
		if q == p {
			m.Probes = append(m.Probes[:i], m.Probes[i+1:]...)
			return
		}
	}
}

// ---- the main loop ----

type PingResult struct {
	P    *Probe  `json:"-"`
	IP   net.IP  `json:"-"` // the address pinged (the probe's may have changed since)
	OK   bool    `json:"-"`
	RTT  float64 `json:"-"`
	Fail string  `json:"-"` // how it failed, as the PING line says it (logstore.NoReply...)
}

// pingFail is how a ping failed, for the PING line: "" when it answered.
func pingFail(ok bool, kind netprobe.ReplyKind, err error) string {
	switch {
	case err != nil:
		return logstore.NotSent
	case !ok:
		return logstore.NoReply
	case kind == netprobe.KindUnreachable:
		return logstore.Unreachable
	case kind != netprobe.KindEcho:
		return logstore.Expired
	}
	return ""
}

// pingLine is a round's PING line: the targets, then the router, the LAN
// addresses and the hops.
func pingLine(res []PingResult) string {
	order := map[string]int{"target": 0, "target6": 1, "gateway": 2, "lan": 3, "hop": 4}
	rs := append([]PingResult(nil), res...)
	sort.SliceStable(rs, func(a, b int) bool {
		pa, pb := rs[a].P, rs[b].P
		if order[pa.Kind] != order[pb.Kind] {
			return order[pa.Kind] < order[pb.Kind]
		}
		return pa.Kind == "hop" && pa.TTL < pb.TTL
	})
	out := make([]logstore.Reply, 0, len(rs))
	for _, r := range rs {
		ip := r.IP
		if ip == nil {
			ip = r.P.IP
		}
		rep := logstore.Reply{IP: ip.String(), RTT: human.Round1(r.RTT)}
		switch r.P.Kind {
		case "gateway":
			rep.Probe = "router"
		case "lan":
			rep.Probe = "lan"
		case "hop":
			rep.Probe = fmt.Sprintf("hop%d", r.P.TTL)
		}
		if !r.OK {
			rep.RTT, rep.Fail = 0, r.Fail
			if rep.Fail == "" {
				rep.Fail = logstore.NoReply
			}
		}
		out = append(out, rep)
	}
	return logstore.PingLine(out)
}

func (m *Monitor) Run(ctx context.Context) {
	now := time.Now()
	m.Mu.Lock()
	m.Started = now
	m.day = now.Format(human.DayFormat)
	m.Store.StartRaw(now, logstore.SettingsLine(m.Cfg, m.IPv6))
	profile := ""
	if m.Cfg.Profile != "" {
		profile = "; profile " + m.Cfg.Profile
	}
	m.Systemf(now, "MONITOR STARTED (DropTrace %s, %s%s)", about.Version, about.Edition(), profile)
	m.logChanges(now)
	m.refreshGateway(now)
	m.Minute = now.Unix() / 60 * 60
	m.checkClock(now)
	m.Mu.Unlock()

	m.Mu.Lock()
	m.loadBaselineFile(now)
	if m.Base == nil && m.Cfg.DynamicSetup {
		m.Coll = NewCollector(now, analyser.BaselineFor(m.Cfg))
		m.Systemf(now, "BASELINE measuring the connection for %s (DYNAMIC_SETUP)", human.Dur(m.Coll.dur))
	}
	m.Mu.Unlock()
	m.maintenance(now)
	go m.runTrace("startup")
	go m.traceLoop(ctx)
	if m.Cfg.DNSEvery > 0 {
		go m.dnsLoop(ctx)
	}
	if m.Cfg.TCPEvery > 0 && len(m.Cfg.TCPChecks) > 0 {
		go m.tcpLoop(ctx)
	}
	if m.Cfg.TLSEvery > 0 && len(m.Cfg.TLSChecks) > 0 {
		go m.tlsLoop(ctx)
	}
	if m.Cfg.MTUEvery > 0 && len(m.Cfg.Targets) > 0 && m.Pinger != nil {
		go m.mtuLoop(ctx)
	}
	if m.Cfg.PublicIP {
		go m.publicIPLoop(ctx)
	}
	speedEnded := make(chan struct{})
	if m.Cfg.SpeedSchedule {
		go m.speedLoop(ctx, speedEnded)
	} else {
		close(speedEnded)
	}

	type round struct {
		t   time.Time
		res []PingResult
	}
	// Rounds can overlap (PING_TIMEOUT may be longer than PING_EVERY), so each
	// one reports through its own channel, queued in the order they were sent:
	// a quick round never overtakes a slower one before it.
	queue := make(chan chan round, 64)
	results := make(chan round, 4)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case c := <-queue:
				select {
				case <-ctx.Done():
					return
				case r := <-c:
					select {
					case <-ctx.Done():
						return
					case results <- r:
					}
				}
			}
		}
	}()
	go func() {
		for {
			// Rounds line up on PING_EVERY, so every probe is pinged at once.
			next := time.Now().Truncate(m.Cfg.PingEvery).Add(m.Cfg.PingEvery)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(next)):
			}
			next = roundTime(next, time.Now(), m.Cfg.PingEvery)
			// Each probe's address is copied under the lock: a gateway or hop
			// change rewrites it while pings are out.
			m.Mu.RLock()
			ps := make([]*Probe, 0, len(m.Probes))
			ips := make([]net.IP, 0, len(m.Probes))
			for _, p := range m.Probes {
				if p.IP != nil && (p.Kind != "target6" || m.IPv6) && !m.pingedAsRoute(p) {
					ps, ips = append(ps, p), append(ips, p.IP)
				}
			}
			m.Mu.RUnlock()
			res := make([]PingResult, len(ps))
			var wg sync.WaitGroup
			for i, p := range ps {
				wg.Add(1)
				go func(i int, p *Probe, ip net.IP) {
					defer wg.Done()
					r, ok, err := m.Pinger.Probe(ip, 0, m.Cfg.PingTimeout)
					res[i] = PingResult{P: p, IP: ip, OK: ok && r.Kind == netprobe.KindEcho, RTT: float64(r.RTT.Microseconds()) / 1000, Fail: pingFail(ok, r.Kind, err)}
				}(i, p, ips[i])
			}
			done := make(chan round, 1)
			select {
			case <-ctx.Done():
				return
			case queue <- done:
			}
			go func(t time.Time) { wg.Wait(); done <- round{t, res} }(next)
		}
	}()
	maint := time.NewTicker(time.Minute)
	defer maint.Stop()
	for {
		select {
		case <-ctx.Done():
			<-speedEnded
			m.stop(time.Now())
			return
		case r := <-results:
			m.Mu.Lock()
			m.ProcessRound(r.t, r.res)
			m.Mu.Unlock()
		case t := <-maint.C:
			m.maintenance(t)
		}
	}
}

// roundTime is the time a round planned for next has when it's sent at now:
// next, unless the wait for it ran past the round after it, because the
// computer slept meanwhile. Then it's the newest round's time, as the raw
// log's PING lines have the time they were sent (#126).
func roundTime(next, now time.Time, every time.Duration) time.Time {
	if t := now.Truncate(every); t.After(next) {
		return t
	}
	return next
}

func (m *Monitor) stop(t time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.endDropout()
	ran := t.Sub(m.Started)
	m.Store.StopRaw(t, ran)
	m.Systemf(t, "MONITOR STOPPED (ran for %s)", human.Dur(ran))
}

// endDropout ends the trigger's dropout without an answer, when the monitor
// stops or pauses. There's no CONNECTION RESTORED: that wasn't measured.
func (m *Monitor) endDropout() {
	if m.Inet.Down() {
		m.dropN++ // ends the TCP checks every 2 s
	}
	m.Inet.Clear()
}

// ProcessRound writes a round of pings and runs the engine's dropout
// trigger on it.
func (m *Monitor) ProcessRound(t time.Time, res []PingResult) {
	if len(res) > 0 {
		m.Store.Raw(t, pingLine(res))
	}
	if minute := t.Unix() / 60 * 60; minute != m.Minute {
		m.Minute = minute
		m.checkClock(time.Unix(minute, 0))
	}
	anyOK := false
	for _, r := range res {
		if r.OK && (r.P.Kind == "target" || r.P.Kind == "target6") {
			anyOK = true
		}
	}
	o := m.pause.Round(t, anyOK)
	if o.Gap > 0 {
		// A long pause between rounds means the computer slept (or the process
		// was frozen) without telling us. Treat it like waking up.
		m.afterPause(t, fmt.Sprintf("no pings ran for %s (the computer was asleep or the monitor was held up)", human.Dur(o.Gap)))
	}
	if !o.Counts {
		return // asleep, or still reconnecting after waking up: these misses don't count
	}
	m.inetRound(t, res)
	if m.Coll != nil {
		m.Coll.Round(res)
		if m.Coll.Done(t) {
			m.finishBaseline(t)
		}
	}
}

// inetRound is the engine's dropout trigger: when every IPv4 target has
// missed DROP_AFTER rounds in a row it writes DROPOUT DETECTED and starts a
// traceroute and the TCP checks every 2 s; when one answers again,
// CONNECTION RESTORED, another traceroute, the DNS lookups and the public IP
// check.
func (m *Monitor) inetRound(t time.Time, res []PingResult) {
	n, allFail := 0, true
	for _, r := range res {
		if r.P.Kind == "target" {
			n++
			allFail = allFail && !r.OK
		}
	}
	if n == 0 {
		return
	}
	m.Inet.After = m.Cfg.DropAfter
	started, ended := m.Inet.Round(t, !allFail)
	switch {
	case started:
		var what []string
		if m.canTrace() {
			what = append(what, "traceroute to "+m.Cfg.Targets[0].IP.String())
		}
		if m.burstTCP() {
			what = append(what, "TCP checks every 2s")
		}
		m.Store.Raw(t, logstore.DropoutLine(m.Inet.Missed(), m.Inet.Since(), what))
		m.dropN++
		go m.runTrace("dropout")
		if m.burstTCP() {
			go m.tcpBurst(m.dropN)
		}
	case ended:
		var back, started, stopped []string
		for _, p := range m.Probes {
			for _, r := range res {
				if r.P == p && p.Kind == "target" && r.OK {
					back = append(back, p.IP.String())
				}
			}
		}
		if m.canTrace() {
			started = append(started, "traceroute to "+m.Cfg.Targets[0].IP.String())
		}
		if m.Cfg.DNSEvery > 0 {
			// DNS is checked every DNS_EVERY: one set now ends a DNS outage
			// within seconds of the connection's return (#74).
			started = append(started, "DNS lookups")
		}
		if m.Cfg.PublicIP && m.publicIPNow != nil {
			// Checked now, not up to PUBLIC_IP_EVERY later, so a change
			// is tied to the dropout (#92).
			started = append(started, "public IP check")
		}
		if m.burstTCP() {
			stopped = append(stopped, "TCP checks every 2s")
		}
		m.Store.Raw(t, logstore.RestoredLine(back, started, stopped))
		m.dropN++
		go m.runTrace("restored")
		if m.Cfg.DNSEvery > 0 && m.Pinger != nil { // no Pinger only in tests
			go m.checkDNS()
		}
		if m.Cfg.PublicIP {
			select {
			case m.publicIPNow <- struct{}{}:
			default: // one is already waiting (none in tests)
			}
		}
	}
}

// tcpBurst runs the TCP checks every 2 s while dropout n lasts (the usual
// ones are 30 s apart, so a short dropout would have none). The analyser's
// verdict uses them to tell a real outage from pings alone being dropped.
// A set can take up to 5 s (the connect timeout), so they overlap; each line
// waits for the one before it, so they're written in the order they started
// (each is stamped with its start, #74).
func (m *Monitor) tcpBurst(n int) {
	if m.Pinger == nil { // only in tests
		return
	}
	tk := time.NewTicker(2 * time.Second)
	defer tk.Stop()
	prev := make(chan struct{})
	close(prev)
	for {
		m.Mu.RLock()
		still := m.dropN == n
		checks, iface := m.Cfg.TCPChecks, m.Cfg.Interface
		m.Mu.RUnlock()
		if !still {
			return
		}
		done := make(chan struct{})
		go func(t0 time.Time, prev <-chan struct{}, done chan<- struct{}) {
			defer close(done)
			res := RunTCPChecks(checks, iface)
			<-prev
			if len(res) > 0 {
				m.Store.Raw(t0, checksLine("TCP "+logstore.DuringDropout, res))
			}
		}(time.Now(), prev, done)
		prev = done
		<-tk.C
	}
}

// ---- every minute ----

// clockStatus is the system's clock state (tests pin it).
var clockStatus = platform.ClockStatus

// checkClock asks the system (Windows Time, or the kernel's NTP state on
// Linux) whether the clock is synchronised, and writes it when that changes.
// It never blocks.
func (m *Monitor) checkClock(t time.Time) {
	ok, why := clockStatus()
	if ok != -1 && ok != m.ClockOK {
		m.Store.Raw(t, logstore.ClockLine(ok == 1, why))
	}
	m.ClockOK, m.clockWhy = ok, why
}

// maintenance runs every minute: gateway changes, compressing and cleanup.
func (m *Monitor) maintenance(t time.Time) {
	if n, err := m.Store.TakeWriteErr(); err != nil {
		msg := fmt.Sprintf("%d writes to the logs in %s failed in the last minute, so some evidence is missing: %v", n, m.Cfg.LogDir, err)
		platform.LogWarn(msg)
		m.Systemf(t, "WARNING %s", msg)
	}
	m.Mu.Lock()
	m.refreshGateway(t)
	day := t.Format(human.DayFormat)
	newDay := day != m.day
	m.day = day
	first := m.Cleanup.At.IsZero()
	runCleanup := newDay || first || t.Sub(m.Cleanup.At) >= 10*time.Minute
	// The days before are compressed a few minutes into the day: a traceroute
	// or speed test that started before midnight writes to yesterday's raw log
	// when it finishes, and the analyser follows that file for a while.
	compress := m.compressed != day && (t.Hour() > 0 || t.Minute() >= 5)
	if compress {
		m.compressed = day
	}
	m.Mu.Unlock()
	if compress {
		m.Store.CompressOld(day)
	}
	if runCleanup {
		r := RunCleanupPass(m.Cfg, m.Store, t)
		m.Mu.Lock()
		if r.Warn != "" && r.Warn != m.Cleanup.Warn {
			m.Systemf(t, "WARNING %s", r.Warn)
		}
		m.signal(t, config.WatchSystem, config.CondDisk, r.LowSpace, false, "free disk space below DISK_MIN_FREE ("+m.Cfg.DiskMinFree.String()+")")
		m.Cleanup = r
		for _, line := range append(append([]string(nil), r.Log...), r.Other...) {
			m.Systemf(t, "%s", line)
		}
		m.Mu.Unlock()
	}
	m.Mu.Lock()
	m.loadBaselineFile(t)
	if m.Coll == nil && m.Base == nil && m.Cfg.DynamicSetup && !m.collRetry.IsZero() && !t.Before(m.collRetry) {
		m.Coll = NewCollector(t, analyser.BaselineFor(m.Cfg))
		m.Systemf(t, "BASELINE measuring the connection for %s (trying again)", human.Dur(m.Coll.dur))
	}
	due := m.weekDue(t)
	m.Mu.Unlock()
	if due {
		go m.checkWeek(t)
	}
}

// ---- traceroutes ----

func (m *Monitor) traceLoop(ctx context.Context) {
	tk := time.NewTicker(m.Cfg.TraceEvery)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			m.Mu.RLock()
			down := m.Inet.Down()
			m.Mu.RUnlock()
			if !down {
				m.runTrace("scheduled")
			}
		}
	}
}

func (m *Monitor) runTrace(reason string) {
	if m.Pinger == nil { // only in tests
		return
	}
	dst := m.Cfg.Targets[0].IP
	started := time.Now()
	if !m.Pinger.CanTrace() {
		if reason == "startup" {
			m.Systemf(started, "NOTE traceroutes and hop monitoring can't run: this system doesn't pass the routers' answers to a program pinging without special rights; targets and your router are still pinged")
		}
		return
	}
	hops := m.Pinger.Traceroute(dst, m.Cfg.TraceMaxHops)
	t := time.Now()
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.traceDone(reason, dst, started, t, hops)
}

// traceDone takes a finished traceroute (m.Mu held): written to the raw log,
// and a scheduled one points hop monitoring at its first hops. So does the
// one when a dropout ends while no hops are watched yet: a startup traceroute
// that ran during a dropout found none, and the next scheduled one is
// minutes away (#76). The analyser follows the same rule (watchesHops).
func (m *Monitor) traceDone(reason string, dst net.IP, started, t time.Time, hops []netprobe.Hop) {
	traceText, _ := logstore.TraceLine(reason, dst.String(), m.Cfg.TraceMaxHops, hops)
	m.Store.Raw(started, traceText)
	if trigger.WatchesHops(reason, m.hopsWatched) && !m.Inet.Down() {
		m.updateHops(t, hops)
	}
}

// checkCGNAT traces the route to this connection's own public IP, for the
// analyser to tell whether the public IP is on your own equipment or the
// ISP's (carrier-grade NAT). It runs when the public IP is first seen or
// changes, and hourly while the trace can't tell.
func (m *Monitor) checkCGNAT(ip string) {
	pub := net.ParseIP(ip)
	if m.Pinger == nil || !m.Pinger.CanTrace() || pub == nil || pub.To4() == nil {
		return
	}
	m.Mu.RLock()
	due := !m.Inet.Down() && (ip != m.cgnatFor || (m.cgnat == "" && time.Since(m.cgnatAt) > time.Hour))
	gw := m.GwIP
	m.Mu.RUnlock()
	if !due {
		return
	}
	started := time.Now()
	maxHops := min(m.Cfg.TraceMaxHops, 8)
	hops := m.Pinger.Traceroute(pub, maxHops)
	text, _ := logstore.TraceLine("public IP", pub.String(), maxHops, hops)
	m.Store.Raw(started, text)
	state, _ := trigger.ClassifyCGNAT(pub, gw, hops)
	m.Mu.Lock()
	m.cgnatFor, m.cgnatAt, m.cgnat = ip, time.Now(), state
	m.Mu.Unlock()
}

// ---- sleep, adapters and Wi-Fi ----

// Suspend is called when Windows says the computer is going to sleep.
func (m *Monitor) Suspend(t time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.pause.Asleep() {
		return
	}
	m.pause.Sleep(t)
	m.Store.Raw(t, logstore.SleepLine())
	m.endDropout()
}

// Resume is called when Windows says the computer has woken up.
func (m *Monitor) Resume(t time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	d, ok := m.pause.Resume(t)
	if !ok {
		return
	}
	m.Store.Raw(t, logstore.ResumeLine(d))
	m.afterPause(t, "")
}

// afterPause gets ready for the network to come back after a sleep or a
// freeze: a dropout going on ends and half-counted misses are forgotten, and
// for up to a minute misses aren't counted until a target answers (m.pause
// sees to that). Still down after that is a new dropout (#125).
func (m *Monitor) afterPause(t time.Time, why string) {
	if why != "" {
		m.Systemf(t, "WARNING %s; waiting for the network before counting missed pings", why)
	}
	if m.Coll != nil {
		m.Coll = NewCollector(t.Add(60*time.Second), analyser.BaselineFor(m.Cfg)) // start again once the network is back
	}
	m.endDropout()
}

// LinkEvent is a change seen by the adapter watcher.
type LinkEvent struct {
	Adapter string // name in Network Connections
	Kind    string // "adapter" or "wifi"
	Up      bool
	Detail  string // e.g. "cable unplugged", or the Wi-Fi network name
}

// Link writes an adapter or Wi-Fi going down or coming back.
func (m *Monitor) Link(t time.Time, ev LinkEvent) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	key := ev.Kind + ":" + ev.Adapter
	if ev.Up || !m.linkDown[key] {
		if ev.Kind == "wifi" {
			m.Store.Raw(t, logstore.WifiLine(ev.Adapter, ev.Up))
		} else {
			m.Store.Raw(t, logstore.AdapterLine(ev.Adapter, ev.Up, ev.Detail))
		}
	}
	if ev.Up {
		delete(m.linkDown, key)
	} else {
		m.linkDown[key] = true
	}
}

// RawLines writes lines the adapter watcher made (TRAFFIC, ADDRESS, and
// ADAPTER's health lines) to the raw log.
func (m *Monitor) RawLines(t time.Time, lines []string) {
	if len(lines) == 0 {
		return
	}
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for _, l := range lines {
		m.Store.Raw(t, l)
	}
}

// WifiSignal takes the current Wi-Fi state, about every 10 seconds, and
// writes the signal when it changes.
func (m *Monitor) WifiSignal(w WifiLive) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if w.Connected && w.Quality > 0 && (w.Quality != m.Wifi.Quality || !m.Wifi.Connected) {
		m.Store.Raw(time.Now(), logstore.WifiSignalLine(w.Adapter, w.Quality))
	}
	m.Wifi = w
}

// UpdateChecked logs an update check the desktop app or `droptrace update`
// made (#48): from the requests folder (WatchSpeedRequests), or straight from
// the app when it runs the monitor itself. At most one a minute is logged, so
// a flood of requests can't fill the system log.
func (m *Monitor) UpdateChecked(t time.Time, u UpdateCheck) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if !m.lastUpdateCheck.IsZero() && t.Sub(m.lastUpdateCheck) < time.Minute && t.After(m.lastUpdateCheck) {
		return
	}
	m.lastUpdateCheck = t
	m.Systemf(t, "%s", UpdateCheckLine(u, about.Version))
}

// updateFrom words where an update check or step ran.
func updateFrom(from string) string {
	switch from {
	case UpdateFromCommand:
		return "from the command line"
	case UpdateFromService:
		return "by the service"
	}
	return "from the desktop app"
}

// UpdateCheckLine is the system log's line for an update check.
func UpdateCheckLine(u UpdateCheck, running string) string {
	how := "automatic"
	if u.Asked {
		how = "asked"
	}
	s := "UPDATE CHECK (" + how + ", " + updateFrom(u.From) + "): "
	switch u.Result {
	case "available":
		s += u.Latest + " is available (running " + running + ")"
		switch u.Security {
		case SecurityYes:
			s += ", a security update"
		case SecurityUnknown:
			s += "; whether it fixes a security issue couldn't be checked"
		}
		return s
	case "current":
		if u.Latest != running {
			return s + "up to date (running " + running + "; the newest release is " + u.Latest + ")"
		}
		return s + "up to date (running " + running + ")"
	}
	return s + "failed: GitHub couldn't be asked"
}

// maxUpdateSteps is how many update steps are logged a minute, so a flood of
// requests can't fill the system log.
const maxUpdateSteps = 6

// UpdateStepped logs a step of an update: started, cancelled, or failed
// before anything was installed. Whether it then installed is told when the
// monitor next starts (changes.go).
func (m *Monitor) UpdateStepped(t time.Time, u UpdateStep) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	recent := m.updateSteps[:0]
	for _, at := range m.updateSteps {
		if d := t.Sub(at); d >= 0 && d < time.Minute {
			recent = append(recent, at)
		}
	}
	m.updateSteps = recent
	if len(recent) >= maxUpdateSteps {
		return
	}
	m.updateSteps = append(m.updateSteps, t)
	m.Systemf(t, "%s", UpdateStepLine(u, about.Version))
	if u.From != UpdateFromAuto {
		return
	}
	switch u.Step {
	case UpdateFailed:
		m.signal(t, config.WatchSystem, config.CondUpdateFailed, false, true, UpdateFailedText(about.Version, u.To, u.Reason))
	case UpdateHeld:
		m.signal(t, config.WatchSystem, config.CondUpdateHeld, false, true,
			UpdateHeldText(u.To, u.Reason))
	}
}

// UpdateFailedText is EVENT_UPDATE_FAILED's detail.
func UpdateFailedText(from, to, reason string) string {
	again := ". It isn't tried again by itself; a newer release will be"
	if reason == "download" {
		again = ". It's tried again every hour"
	}
	return "The automatic update of DropTrace from " + from + " to " + to + " failed: " + UpdateFailReasons[reason] + again
}

// UpdateHeldText is EVENT_UPDATE_HELD's detail.
func UpdateHeldText(to, reason string) string {
	return "DropTrace " + to + " won't be installed by itself: " + UpdateHeldReasons[reason] + updateHeldAdvice[reason]
}

// UpdateStepLine is the system log's line for an update's step.
func UpdateStepLine(u UpdateStep, running string) string {
	what := "DropTrace " + running + " → " + u.To
	if u.To == running {
		what = "reinstalling DropTrace " + running
	}
	where := "from the command line"
	switch u.From {
	case UpdateFromApp:
		where = "from the desktop app's Install update"
	case UpdateFromAuto:
		where = "automatically"
	}
	switch u.Step {
	case UpdateStarted:
		return "UPDATE STARTED " + what + " (" + where + ")"
	case UpdateCancelled:
		return "UPDATE CANCELLED " + what + " (" + where + "): the administrator prompt was cancelled; nothing was changed"
	case UpdateWaiting:
		return "UPDATE WAITING " + what + " (" + where + "): " + UpdateWaitReasons[u.Reason]
	case UpdateHeld:
		return "UPDATE HELD " + what + " (" + where + "): " + UpdateHeldReasons[u.Reason] + updateHeldAdvice[u.Reason]
	}
	return "UPDATE FAILED " + what + " (" + where + "): " + UpdateFailReasons[u.Reason]
}

// WebLockedOut logs a web page lockout and raises EVENT_WEB_LOCKOUT.
func (m *Monitor) WebLockedOut(t time.Time, ip string, n int, d time.Duration) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	detail := fmt.Sprintf("%s got the web page's login wrong %d times, locked out for %s", ip, n, human.Dur(d))
	m.Systemf(t, "WEB LOGIN LOCKED OUT %s", detail)
	platform.LogSignIn(platform.SignInLocked, "Web page: "+detail+".")
	m.signal(t, config.WatchSystem, config.CondWebLockout, false, true, detail)
}

// WebSignIn logs a right login to the web page (once per address an hour:
// see signInLog), in the system log and the operating system's log.
// how is "" or the second step taken (#109): "with the authenticator app",
// "with a recovery code (9 left)".
func (m *Monitor) WebSignIn(t time.Time, ip, user, how string) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if how != "" {
		how = " " + how
	}
	m.Systemf(t, "WEB LOGIN %s signed in as %q%s", ip, user, how)
	platform.LogSignIn(platform.SignInOK, fmt.Sprintf("Web page: %s signed in as %q%s.", ip, user, how))
}

// WebProfileChanged logs a profile change made from the web page (#88): new,
// rename, delete, or monitoring another (written before the restart).
func (m *Monitor) WebProfileChanged(t time.Time, what, by string) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Systemf(t, "PROFILES %s, from the web page by %s", what, by)
}

// WebSignInFailed logs a wrong login to the web page. The password is never
// logged, nor a wrong user name (people type passwords into it by mistake).
func (m *Monitor) WebSignInFailed(t time.Time, ip, why string) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Systemf(t, "WEB LOGIN FAILED %s: %s", ip, why)
	platform.LogSignIn(platform.SignInFailed, fmt.Sprintf("Web page: a login from %s failed (%s).", ip, why))
}
