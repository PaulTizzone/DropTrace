package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const histLen = 7200 // seconds of per-probe history kept in memory (for verdicts)

const sparkLen = 120 // pings shown in each probe's sparkline

// ---- per-probe bookkeeping ----

type acc struct {
	sent, recv int
	min, max   float64
	sum        float64
	jsum       float64
	jn         int
	last       float64
	hasLast    bool
}

func (a *acc) add(ok bool, rtt float64) {
	a.sent++
	if !ok {
		a.hasLast = false
		return
	}
	a.recv++
	if a.recv == 1 || rtt < a.min {
		a.min = rtt
	}
	if rtt > a.max {
		a.max = rtt
	}
	a.sum += rtt
	if a.hasLast {
		a.jsum += math.Abs(rtt - a.last)
		a.jn++
	}
	a.last, a.hasLast = rtt, true
}

func (a *acc) stat(name string) Stat {
	s := Stat{Name: name, Sent: a.sent, Recv: a.recv}
	if a.recv > 0 {
		s.Min, s.Max, s.Avg = round1(a.min), round1(a.max), round1(a.sum/float64(a.recv))
	}
	if a.jn > 0 {
		s.Jit = round1(a.jsum / float64(a.jn))
	}
	return s
}

type probe struct {
	key   string
	kind  string // target, target6, gateway, hop
	ip    net.IP
	label string
	ttl   int // hops only

	lastOK    bool
	lastRTT   float64
	lastAt    time.Time
	consec    int
	down      bool
	downSince time.Time

	hist  [histLen]int8 // 1 replied, 0 missed
	histT [histLen]int64

	acc       acc
	sentTotal uint64
	lostTotal uint64
	spark     []float64 // the last sparkLen pings, -1 = lost
}

func (p *probe) name() string {
	switch p.kind {
	case "hop":
		if p.ip == nil {
			return fmt.Sprintf("hop %d (silent)", p.ttl)
		}
		return fmt.Sprintf("hop %d %s", p.ttl, p.ip)
	case "gateway":
		return "gateway " + p.ip.String()
	}
	if p.label != "" {
		return p.ip.String() + " (" + p.label + ")"
	}
	return p.ip.String()
}

// record adds one ping. The history is kept per second; when PING_EVERY is
// under a second, a second only counts as answered if every ping in it was.
func (p *probe) record(t int64, ok bool, rtt float64) {
	i := t % histLen
	switch {
	case p.histT[i] != t:
		p.histT[i] = t
		p.hist[i] = 0
		if ok {
			p.hist[i] = 1
		}
	case !ok:
		p.hist[i] = 0
	}
	p.acc.add(ok, rtt)
	p.sentTotal++
	if !ok {
		p.lostTotal++
		rtt = -1
	}
	if rtt >= 0 {
		rtt = round2(rtt)
	}
	p.spark = append(p.spark, rtt)
	if len(p.spark) > sparkLen {
		p.spark = p.spark[len(p.spark)-sparkLen:]
	}
}

// rate returns the share of answered pings in [from, to), and how many were sent.
func (p *probe) rate(from, to int64) (float64, int) {
	ok, n := p.tally(from, to)
	if n == 0 {
		return 0, 0
	}
	return float64(ok) / float64(n), n
}

// tally counts the answered and sent pings in [from, to).
func (p *probe) tally(from, to int64) (ok, n int) {
	if to-from > histLen {
		from = to - histLen
	}
	for t := from; t < to; t++ {
		i := t % histLen
		if p.histT[i] != t {
			continue
		}
		n++
		if p.hist[i] == 1 {
			ok++
		}
	}
	return ok, n
}

// ---- dropout groups (all IPv4 targets, all IPv6 targets) ----

type group struct {
	name      string // "internet" or "IPv6"
	evType    string // "dropout" or "ipv6"
	consec    int
	firstFail time.Time
	down      bool
	start     time.Time
	id        string
	pending   *pendingDrop
}

// pendingDrop holds a dropout whose end is waiting for its traceroute to finish.
type pendingDrop struct {
	id        string
	start     time.Time
	end       time.Time
	ended     bool
	traceDone bool
	hops      []Hop
	verdict   verdict
	evType    string
	written   bool
}

type outage struct {
	down  bool
	start time.Time
	id    string
}

type tcpSample struct {
	t  int64
	ok bool
}

type Monitor struct {
	cfg    *Config
	store  *Store
	pinger *Pinger
	notify *Notifier
	eng    *engine
	ipv6   bool

	mu          sync.RWMutex
	started     time.Time
	probes      []*probe
	gwIP        net.IP
	inet        group
	inet6       group
	minute      int64
	minDown     float64 // seconds with no target answering, this minute
	minDown6    float64
	inetAcc     acc
	inet6Acc    acc
	degraded    bool
	degStart    time.Time
	degWhy      string
	degID       string
	dnsAcc      CheckStat
	dnsMsSum    float64
	tcpAcc      CheckStat
	tcpMsSum    float64
	dnsOut      outage
	dnsSysOut   outage
	tcpOut      outage
	tcpHist     []tcpSample
	hopsWatched int // hops being pinged now (HOP_COUNT, or what "auto" chose)
	lastDNS     []checkResult
	lastTCP     []checkResult
	publicIP    string
	publicAt    time.Time
	pipFailAt   time.Time
	cgnat       string // "yes", "no", or "" when not known: see checkCGNAT
	cgnatDetail string // what the check found, in words
	cgnatFor    string // the public IP the check last ran for
	cgnatAt     time.Time
	clockOK     int // 1 synced, 0 not, -1 unknown
	lastTrace   *Rec
	routeSig    []string
	network     *NetworkLive // the router's network, once checked (network.go)
	recent      []Rec
	notes       []Note // the latest alert notes, for the desktop apps
	noteSeq     int64
	day         string
	cleanup     CleanupResult

	dropoutsTotal    int
	dropoutSecsTotal float64
	eventSeq         int

	// Windows extras
	clockWhy   string      // why the clock counts as unsynchronised
	sleepAt    time.Time   // when the computer went to sleep (zero while awake)
	graceUntil time.Time   // after waking up, wait for the network before counting misses
	lastRound  time.Time   // when the last ping round ran
	links      []*linkSpan // recent adapter / Wi-Fi outages, for verdicts
	linkDown   map[string]*linkSpan
	wifi       WifiLive // latest Wi-Fi state
	base       *Baseline
	baseMod    time.Time  // baseline.json's time, to notice `droptrace setup` changing it
	coll       *collector // measuring the baseline
	collRetry  time.Time  // when to try measuring again
	wifiAcc    wifiAcc    // this minute's Wi-Fi signal
}

// linkSpan is a time an adapter (or its Wi-Fi) was disconnected.
type linkSpan struct {
	name, kind, id string
	start, end     time.Time // end is zero while still down
	detail         string
}

// WifiLive is what the dashboard shows about Wi-Fi.
type WifiLive struct {
	Adapter   string `json:"adapter,omitempty"`
	SSID      string `json:"ssid,omitempty"`
	Quality   int    `json:"quality,omitempty"`
	Connected bool   `json:"connected"`
}

type wifiAcc struct {
	name        string
	sum, n, min int
	offSecs     int
	lastOff     time.Time
}

func NewMonitor(cfg *Config, store *Store, pinger *Pinger, notify *Notifier) *Monitor {
	m := &Monitor{cfg: cfg, store: store, pinger: pinger, notify: notify, clockOK: -1, linkDown: map[string]*linkSpan{}}
	m.eng = newEngine(cfg, EngineOut{
		Line:  store.Event,
		Shown: m.shown,
		Incident: func(t time.Time, r Rec) {
			r.K, r.U = "e", t.Unix()
			store.Data(t, r)
			m.recent = append(m.recent, r)
		},
	})
	m.inet = group{name: "internet", evType: "dropout"}
	m.inet6 = group{name: "IPv6", evType: "ipv6"}
	for _, t := range cfg.Targets {
		m.probes = append(m.probes, &probe{key: "t:" + t.IP.String(), kind: "target", ip: t.IP, label: t.Label})
	}
	m.ipv6 = cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && hasGlobalIPv6())
	if m.ipv6 && pinger != nil && pinger.Has6() {
		for _, t := range cfg.Targets6 {
			m.probes = append(m.probes, &probe{key: "t6:" + t.IP.String(), kind: "target6", ip: t.IP, label: t.Label})
		}
	} else {
		m.ipv6 = false
	}
	m.loadState()
	return m
}

// logf writes to the programs' own details log; shared writes the lines that
// go in the .log every edition writes (docs/log-format.md).
func (m *Monitor) logf(t time.Time, format string, a ...any) {
	m.store.Detail(t, fmt.Sprintf(format, a...))
}

func (m *Monitor) shared(t time.Time, format string, a ...any) {
	m.store.Log(t, fmt.Sprintf(format, a...))
}

func (m *Monitor) newID(prefix string, t time.Time) string {
	m.eventSeq++
	return fmt.Sprintf("%s-%d-%d", prefix, t.Unix(), m.eventSeq)
}

// event writes an event record, keeps it for the dashboard and sends alerts.
func (m *Monitor) event(t time.Time, r Rec) {
	r.K = "e"
	r.U = t.Unix()
	m.store.Data(t, r)
	if !strings.HasSuffix(r.Type, "_start") {
		m.recent = append(m.recent, r)
		if len(m.recent) > 300 {
			m.recent = m.recent[len(m.recent)-300:]
		}
	}
}

// shown turns an event the engine shows into an alert note: kept for the
// desktop apps (in the status) and sent as a webhook. DNS, TCP and public IP
// problems during a dropout are side effects of it, so they never alert.
func (m *Monitor) shown(t time.Time, r Rule, s subject, key string, step IncStep) {
	side := m.inet.down && (r.Watch.Kind == watchDNS || r.Watch.Kind == watchTCP || r.Watch.Kind == watchPublicIP)
	if m.noteSeq == 0 {
		m.noteSeq = t.UnixMilli() // a restart can't reuse numbers the desktop app has seen
	}
	m.noteSeq++
	n := Note{Seq: m.noteSeq, T: step.T, Key: key, Rule: r.Key, Sev: step.Sev, Title: step.Title, Detail: step.Detail, End: step.End, Alert: r.Alert, Side: side}
	m.notes = append(m.notes, n)
	if len(m.notes) > 50 {
		m.notes = m.notes[len(m.notes)-50:]
	}
	m.notify.Alert(n)
}

// ---- gateway and hops ----

func (m *Monitor) gatewayProbe() *probe {
	for _, p := range m.probes {
		if p.kind == "gateway" {
			return p
		}
	}
	return nil
}

func (m *Monitor) refreshGateway(t time.Time) {
	var ip net.IP
	switch m.cfg.Gateway {
	case "off":
		return
	case "auto":
		ip = defaultGateway(m.cfg.Interface)
	default:
		ip = net.ParseIP(m.cfg.Gateway).To4()
	}
	gp := m.gatewayProbe()
	if ip == nil {
		if gp == nil && m.gwIP == nil {
			return
		}
		if gp != nil && m.cfg.Gateway == "auto" && m.gwIP != nil {
			return // keep the last known gateway while there's no default route
		}
		return
	}
	if gp != nil && gp.ip.Equal(ip) {
		return
	}
	if gp != nil {
		m.logf(t, "GATEWAY CHANGED from %s to %s", gp.ip, ip)
		gp.ip = ip
		gp.key = "g:" + ip.String()
		gp.hist = [histLen]int8{}
		gp.histT = [histLen]int64{}
		gp.consec, gp.down = 0, false
	} else {
		m.probes = append(m.probes, &probe{key: "g:" + ip.String(), kind: "gateway", ip: ip, label: "your router"})
	}
	m.gwIP = ip
	m.sortProbes()
}

func (m *Monitor) sortProbes() {
	order := map[string]int{"gateway": 0, "hop": 1, "target": 2, "target6": 3}
	sort.SliceStable(m.probes, func(a, b int) bool {
		pa, pb := m.probes[a], m.probes[b]
		if order[pa.kind] != order[pb.kind] {
			return order[pa.kind] < order[pb.kind]
		}
		return pa.ttl < pb.ttl
	})
}

// maxAutoHops is the most hops HOP_COUNT="auto" watches.
const maxAutoHops = 6

// homeAddr says whether an address is on the customer's side of the line:
// private (RFC 1918, IPv6 ULA) or link-local. A modem or second router in a
// double-NAT setup has one. CGNAT (100.64.0.0/10) belongs to the ISP.
func homeAddr(ip net.IP) bool {
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback())
}

// hopLimit is how many hops of this traceroute to watch: HOP_COUNT, or with
// "auto" up to the first ISP hop (public or CGNAT) and one more, so a break on
// the line can be told from one inside the ISP.
func (m *Monitor) hopLimit(hops []Hop) int {
	return hopLimit(m.cfg, m.gwIP, hops)
}

func hopLimit(cfg *Config, gw net.IP, hops []Hop) int {
	if !cfg.HopAuto {
		return cfg.HopCount
	}
	n := min(maxAutoHops, cfg.TraceMaxHops)
	for _, h := range hops {
		ip := net.ParseIP(h.IP)
		if ip == nil || homeAddr(ip) || (gw != nil && ip.Equal(gw)) {
			continue
		}
		return min(n, h.TTL+1)
	}
	return n
}

// hopsText describes the hops being watched, for the log and the status.
func (m *Monitor) hopsText() string {
	if m.cfg.HopAuto {
		if m.hopsWatched == 0 {
			return "auto"
		}
		return fmt.Sprintf("auto (%d)", m.hopsWatched)
	}
	return fmt.Sprint(m.cfg.HopCount)
}

// updateHops points hop monitoring at the first hops of a traceroute.
func (m *Monitor) updateHops(t time.Time, hops []Hop) {
	if m.cfg.HopCount == 0 {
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
	for _, p := range append([]*probe(nil), m.probes...) {
		if p.kind == "hop" && p.ttl > limit {
			m.removeProbe(p)
		}
	}
	reached := false
	for ttl := 1; ttl <= limit; ttl++ {
		var ip net.IP
		if ttl <= len(hops) && hops[ttl-1].IP != "" && !hops[ttl-1].Reached {
			ip = net.ParseIP(hops[ttl-1].IP)
		}
		var hp *probe
		for _, p := range m.probes {
			if p.kind == "hop" && p.ttl == ttl {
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
			hp = &probe{kind: "hop", ttl: ttl}
			m.probes = append(m.probes, hp)
		}
		if (hp.ip == nil && ip == nil) || (hp.ip != nil && ip != nil && hp.ip.Equal(ip)) {
			continue
		}
		if ip == nil && hp.ip != nil {
			continue // a hop that went quiet in one traceroute keeps its last address
		}
		// A new address at the same hop (load-balanced ISP routers often take
		// turns) keeps the hop's reply history, so it stays usable for verdicts.
		// Per-minute stats and baseline limits follow the address (the key).
		if hp.ip == nil {
			hp.hist, hp.histT = [histLen]int8{}, [histLen]int64{}
		}
		hp.ip = ip
		hp.key = fmt.Sprintf("h%d:%s", ttl, ip)
		hp.consec, hp.spark, hp.acc = 0, nil, acc{}
		if m.gwIP != nil && ip != nil && ip.Equal(m.gwIP) {
			hp.label = "your router"
		} else if ip != nil && isCGNAT(ip.String()) {
			hp.label = "shared range"
		} else if ip != nil && ip.IsPrivate() {
			hp.label = "private"
		} else {
			hp.label = ""
		}
	}
	m.sortProbes()
}

func (m *Monitor) removeProbe(p *probe) {
	for i, q := range m.probes {
		if q == p {
			m.probes = append(m.probes[:i], m.probes[i+1:]...)
			return
		}
	}
}

// ---- the main loop ----

type pingResult struct {
	p   *probe
	ok  bool
	rtt float64
}

func (m *Monitor) Run(ctx context.Context) {
	now := time.Now()
	m.mu.Lock()
	m.started = now
	m.day = now.Format(dayFormat)
	m.refreshGateway(now)
	names := []string{}
	for _, p := range m.probes {
		if p.kind == "target" || p.kind == "target6" {
			names = append(names, p.name())
		}
	}
	gw := "off"
	if m.gwIP != nil {
		gw = m.gwIP.String()
	}
	m.shared(now, "%s", startedLine(m.cfg, "app"))
	m.logf(now, "MONITOR STARTED (version %s; targets %s; gateway %s; hops %s)", version, strings.Join(names, ", "), gw, m.hopsText())
	m.event(now, Rec{Type: "monitor", Title: "Monitor started", Detail: "version " + version})
	m.eng.signal(now, watchSystem, condMonitorStart, false, true, "monitor started (version "+version+")")
	m.minute = now.Unix() / 60 * 60
	m.checkClock(now)
	m.mu.Unlock()

	m.mu.Lock()
	m.loadBaselineFile(now)
	if m.base == nil && m.cfg.DynamicSetup {
		m.coll = newCollector(now, baselineFor(m.cfg))
		m.logf(now, "BASELINE measuring the connection for %s (DYNAMIC_SETUP)", fmtDur(m.coll.dur))
	}
	m.mu.Unlock()
	m.maintenance(now)
	go m.runTrace("startup", nil)
	go m.traceLoop(ctx)
	if m.cfg.DNSEvery > 0 {
		go m.dnsLoop(ctx)
	}
	if m.cfg.TCPEvery > 0 && len(m.cfg.TCPChecks) > 0 {
		go m.tcpLoop(ctx)
	}
	if m.cfg.PublicIP {
		go m.publicIPLoop(ctx)
	}

	type round struct {
		t   time.Time
		res []pingResult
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
			next := time.Now().Truncate(m.cfg.PingEvery).Add(m.cfg.PingEvery)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(next)):
			}
			// Each probe's address is copied under the lock: a gateway or hop
			// change rewrites it while pings are out.
			m.mu.RLock()
			ps := make([]*probe, 0, len(m.probes))
			ips := make([]net.IP, 0, len(m.probes))
			for _, p := range m.probes {
				if p.ip != nil && (p.kind != "target6" || m.ipv6) {
					ps, ips = append(ps, p), append(ips, p.ip)
				}
			}
			m.mu.RUnlock()
			res := make([]pingResult, len(ps))
			var wg sync.WaitGroup
			for i, p := range ps {
				wg.Add(1)
				go func(i int, p *probe, ip net.IP) {
					defer wg.Done()
					r, ok, _ := m.pinger.Probe(ip, 0, m.cfg.PingTimeout)
					res[i] = pingResult{p: p, ok: ok && r.Kind == kindEcho, rtt: float64(r.RTT.Microseconds()) / 1000}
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
			m.stop(time.Now())
			return
		case r := <-results:
			m.mu.Lock()
			m.processRound(r.t, r.res)
			m.mu.Unlock()
		case t := <-maint.C:
			m.maintenance(t)
		}
	}
}

func (m *Monitor) stop(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range []*group{&m.inet, &m.inet6} {
		if g.down {
			m.endDropout(t, g, true)
		}
		if g.pending != nil && !g.pending.written {
			g.pending.traceDone = true
			m.writeDropout(t, g.pending)
		}
	}
	inetUp := !m.inet.down
	m.trackOutage(t, &m.dnsOut, false, inetUp, "dns", "DNS OUTAGE", "DNS outage", "every DNS lookup failed on every server", "Ended because the monitor stopped.")
	m.trackOutage(t, &m.dnsSysOut, false, inetUp, "dns_system", "SYSTEM DNS FAILING", "Your usual DNS server failing", "lookups through this machine's normal DNS server failed", "Ended because the monitor stopped.")
	m.trackOutage(t, &m.tcpOut, false, inetUp, "tcp", "TCP FAILING", "TCP connections failing", "every TCP connection check failed", "Ended because the monitor stopped.")
	if m.degraded {
		m.degraded = false
		m.event(t, Rec{Type: "degraded", ID: m.degID, Start: m.degStart.Unix(), End: t.Unix(), Dur: t.Sub(m.degStart).Seconds(), Title: "Degraded connection", Detail: m.degWhy})
	}
	for _, p := range m.probes {
		if p.down {
			m.handleSingle(t, p, true, map[bool]string{true: "gateway", false: "target"}[p.kind == "gateway"])
		}
	}
	m.eng.tick(t, true)
	m.flushMinute(t)
	m.eng.signal(t, watchSystem, condMonitorStart, false, true, "monitor stopped (ran for "+fmtDur(t.Sub(m.started))+")")
	m.shared(t, "MONITOR STOPPED (ran for %s)", fmtDur(t.Sub(m.started)))
	m.logf(t, "MONITOR STOPPED (ran for %s)", fmtDur(t.Sub(m.started)))
	m.event(t, Rec{Type: "monitor", Title: "Monitor stopped", Detail: "ran for " + fmtDur(t.Sub(m.started))})
	m.saveState()
}

func (m *Monitor) processRound(t time.Time, res []pingResult) {
	minute := t.Unix() / 60 * 60
	if minute != m.minute {
		m.flushMinute(time.Unix(minute, 0))
		m.minute = minute
	}
	if !m.sleepAt.IsZero() {
		return // asleep: rounds that slip through while suspending don't count
	}
	// A long pause between rounds means the computer slept (or the process was
	// frozen) without telling us. Treat it like waking up.
	if !m.lastRound.IsZero() && t.Sub(m.lastRound) > max(30*time.Second, 5*m.cfg.PingEvery) {
		m.afterPause(t, fmt.Sprintf("no pings ran for %s (the computer was asleep or the monitor was held up)", fmtDur(t.Sub(m.lastRound))))
	}
	m.lastRound = t
	if !m.graceUntil.IsZero() {
		anyOK := false
		for _, r := range res {
			if r.ok && (r.p.kind == "target" || r.p.kind == "target6") {
				anyOK = true
			}
		}
		if !anyOK && t.Before(m.graceUntil) {
			return // still reconnecting after waking up: don't count these misses
		}
		if anyOK {
			m.logf(t, "Network back after waking up")
		}
		m.graceUntil = time.Time{}
	}
	sec := t.Unix()
	got := map[*probe]pingResult{}
	for _, r := range res {
		// A probe may have been replaced while this round ran.
		r.p.record(sec, r.ok, r.rtt)
		if !r.ok && r.p.kind == "target" {
			line := fmt.Sprintf("MISSED %s: no reply within %s", r.p.name(), fmtSecs(m.cfg.PingTimeout))
			m.store.Log(t, line)
			m.store.Hit(t, line)
		}
		r.p.lastOK, r.p.lastAt = r.ok, t
		if r.ok {
			r.p.lastRTT = round1(r.rtt)
		}
		got[r.p] = r
	}
	m.handleGroup(t, &m.inet, "target", got, &m.inetAcc, &m.minDown)
	if m.ipv6 {
		m.handleGroup(t, &m.inet6, "target6", got, &m.inet6Acc, &m.minDown6)
	}
	if gp := m.gatewayProbe(); gp != nil {
		if r, ok := got[gp]; ok {
			m.handleSingle(t, gp, r.ok, "gateway")
		}
	}
	m.feedEngine(t, res)
	if m.coll != nil {
		m.coll.round(res)
		if m.coll.done(t) {
			m.finishBaseline(t)
		}
	}
}

// feedEngine gives the rules engine this round's pings: each probe, and the
// internet and IPv6 as a whole.
func (m *Monitor) feedEngine(t time.Time, res []pingResult) {
	var v4, v6 []sample
	allFail := true
	type fed struct {
		s subject
		x sample
	}
	var each []fed
	for _, r := range res {
		p := r.p
		x := m.eng.probeSample(p.key, r.ok, r.rtt)
		each = append(each, fed{subject{key: p.key, name: p.name(), kind: p.kind, ip: p.ip, ttl: p.ttl}, x})
		switch p.kind {
		case "target":
			v4 = append(v4, x)
			allFail = allFail && !r.ok
		case "target6":
			v6 = append(v6, x)
		}
	}
	allFail = allFail && len(v4) > 0
	down := m.inet.down
	if len(v4) > 0 {
		m.eng.ping(t, subject{key: "internet", name: "internet", kind: "internet"}, groupSample(v4), down, allFail)
	}
	if len(v6) > 0 {
		m.eng.ping(t, subject{key: "ipv6", name: "IPv6", kind: "ipv6"}, groupSample(v6), down, false)
	}
	for _, f := range each {
		m.eng.ping(t, f.s, f.x, down, allFail)
	}
	m.eng.tick(t, false)
}

// handleGroup works out dropouts for a set of targets: a dropout is only
// declared when every target in the set misses DROP_AFTER pings in a row.
func (m *Monitor) handleGroup(t time.Time, g *group, kind string, got map[*probe]pingResult, ga *acc, minDown *float64) {
	var members []pingResult
	for p, r := range got {
		if p.kind == kind {
			members = append(members, r)
		}
	}
	if len(members) == 0 {
		return
	}
	allFail := true
	for _, r := range members {
		if r.ok {
			allFail = false
		}
	}
	if allFail {
		*minDown += m.cfg.PingEvery.Seconds()
		if g.consec == 0 {
			g.firstFail = t
		}
		g.consec++
		if !g.down {
			m.logf(t, "MISSED all %s targets (no reply within %s)", strings.ToLower(g.name), fmtSecs(m.cfg.PingTimeout))
		}
		if !g.down && g.consec >= m.cfg.DropAfter {
			m.startDropout(t, g)
		}
		return
	}
	// At least one target answered: the connection is up.
	for _, r := range members {
		ga.add(r.ok, r.rtt)
	}
	if g.down {
		m.endDropout(t, g, false)
	}
	g.consec = 0
	for _, r := range members {
		m.handleSingle(t, r.p, r.ok, kind)
	}
}

// handleSingle logs a single target (or the gateway) going down and up while
// the rest of the connection works.
func (m *Monitor) handleSingle(t time.Time, p *probe, ok bool, kind string) {
	if ok {
		if p.down {
			d := t.Sub(p.downSince)
			p.down = false
			what := "TARGET UP"
			typ := "target"
			if kind == "gateway" {
				what, typ = "GATEWAY UP", "gateway"
			}
			title := "Target unreachable: " + p.name()
			if kind == "gateway" {
				title = "Router stopped answering"
			}
			m.logf(t, "%s %s (down for %s)", what, p.name(), fmtDur(d))
			m.event(t, Rec{Type: typ, ID: p.key + "-" + fmt.Sprint(p.downSince.Unix()), Start: p.downSince.Unix(), End: t.Unix(), Dur: d.Seconds(),
				Title: title, Target: p.name()})
		}
		p.consec = 0
		return
	}
	if p.consec == 0 {
		p.downSince = t
	}
	p.consec++
	if p.down {
		return
	}
	if kind == "gateway" {
		m.logf(t, "MISSED %s (no reply within %s)", p.name(), fmtSecs(m.cfg.PingTimeout))
	}
	if p.consec >= m.cfg.DropAfter {
		p.down = true
		if kind == "gateway" {
			m.logf(t, "*** GATEWAY DOWN *** %s stopped answering (%d missed in a row)", p.name(), p.consec)
			m.event(t, Rec{Type: "gateway_start", ID: p.key + "-" + fmt.Sprint(p.downSince.Unix()), Start: p.downSince.Unix(), Title: "Router stopped answering", Target: p.name()})
		} else {
			m.logf(t, "TARGET DOWN %s (%d missed in a row; other targets still answering)", p.name(), p.consec)
			m.event(t, Rec{Type: "target_start", ID: p.key + "-" + fmt.Sprint(p.downSince.Unix()), Start: p.downSince.Unix(), Title: "Target unreachable: " + p.name(), Target: p.name()})
		}
	}
}

func (m *Monitor) startDropout(t time.Time, g *group) {
	g.down = true
	g.start = g.firstFail
	g.id = m.newID(g.evType, g.start)
	title := "Internet dropout"
	if g.evType == "ipv6" {
		title = "IPv6 dropout"
	}
	if g.evType == "dropout" {
		m.shared(t, "*** DROPOUT DETECTED *** (first missed ping at %s)", g.start.Format("15:04:05"))
	}
	m.logf(t, "*** %s DETECTED *** (first missed ping at %s; none of the %s targets answered)",
		map[string]string{"dropout": "DROPOUT", "ipv6": "IPV6 DROPOUT"}[g.evType], g.start.Format("15:04:05"), g.name)
	m.event(t, Rec{Type: g.evType + "_start", ID: g.id, Start: g.start.Unix(), Title: title})
	pd := &pendingDrop{id: g.id, start: g.start, evType: g.evType}
	g.pending = pd
	m.eng.dropout(t, map[string]string{"dropout": "internet", "ipv6": "ipv6"}[g.evType], g.start)
	// Clear single-target states: they're all down together now.
	for _, p := range m.probes {
		if (g.evType == "dropout" && p.kind == "target") || (g.evType == "ipv6" && p.kind == "target6") {
			p.down, p.consec = false, 0
		}
	}
	if g.evType == "dropout" {
		go m.runTrace("dropout", pd)
		if m.cfg.TCPEvery > 0 && len(m.cfg.TCPChecks) > 0 {
			go m.tcpBurst(pd)
		}
	} else {
		pd.traceDone = true
	}
}

// tcpBurst starts the TCP checks every 2 s while a dropout lasts (the usual
// ones are 30 s apart, so a short dropout would have none). The verdict uses
// them to tell a real outage from pings alone being dropped.
func (m *Monitor) tcpBurst(pd *pendingDrop) {
	tk := time.NewTicker(2 * time.Second)
	defer tk.Stop()
	for {
		m.mu.RLock()
		still := m.inet.pending == pd && !pd.ended
		checks, iface := m.cfg.TCPChecks, m.cfg.Interface
		m.mu.RUnlock()
		if !still {
			return
		}
		go func(t0 time.Time) {
			res := runTCPChecks(checks, iface)
			ok := false
			for _, r := range res {
				ok = ok || r.OK
			}
			m.mu.Lock()
			m.tcpHist = append(m.tcpHist, tcpSample{t: t0.Unix(), ok: ok})
			m.mu.Unlock()
		}(time.Now())
		<-tk.C
	}
}

func (m *Monitor) endDropout(t time.Time, g *group, stopping bool) {
	pd := g.pending
	g.down = false
	g.consec = 0
	d := t.Sub(g.start)
	if pd == nil {
		return
	}
	pd.end, pd.ended = t, true
	pd.verdict = m.verdict(g, g.start, t)
	if g.evType == "dropout" {
		m.dropoutsTotal++
		m.dropoutSecsTotal += d.Seconds()
	}
	note := ""
	if stopping {
		note = " (the monitor stopped while it was down)"
	}
	if g.evType == "dropout" {
		m.shared(t, "*** CONNECTION RESTORED *** (down for %s)%s", fmtDur(d), note)
	}
	m.logf(t, "*** %s *** (down for %s)%s", map[string]string{"dropout": "CONNECTION RESTORED", "ipv6": "IPV6 RESTORED"}[g.evType], fmtDur(d), note)
	m.logf(t, "VERDICT %s (evidence: %s)", pd.verdict.Text, pd.verdict.Evidence)
	if g.evType == "dropout" && !stopping {
		go m.runTrace("restored", nil)
	}
	if pd.traceDone {
		m.writeDropout(t, pd)
	}
}

func (m *Monitor) writeDropout(t time.Time, pd *pendingDrop) {
	if pd.written {
		return
	}
	pd.written = true
	v := pd.verdict
	if len(pd.hops) > 0 && v.Layer != "lan" {
		last := -1
		for i, h := range pd.hops {
			if h.IP != "" {
				last = i
			}
		}
		if last >= 0 {
			v.Text += fmt.Sprintf(" The traceroute taken during the dropout got as far as hop %d (%s).", pd.hops[last].TTL, pd.hops[last].IP)
		} else {
			v.Text += " The traceroute taken during the dropout got no answer from any hop."
		}
	}
	title := "Internet dropout"
	if pd.evType == "ipv6" {
		title = "IPv6 dropout"
	}
	end := pd.end
	if !pd.ended {
		end = t
	}
	m.event(t, Rec{Type: pd.evType, ID: pd.id, Start: pd.start.Unix(), End: end.Unix(), Dur: round1(end.Sub(pd.start).Seconds()),
		Title: title, Layer: v.Layer, Verdict: v.Text, Evidence: v.Evidence, Hops: pd.hops})
	if pd.evType == "dropout" {
		m.eng.dropoutEnd(t, end.Sub(pd.start), strings.ToLower(layerNames[v.Layer]))
	}
}

// ---- verdicts: where did it break? ----

type verdict struct {
	Layer    string // lan, line, isp, icmp, unknown
	Text     string
	Evidence string // the numbers behind it: replies per probe, TCP checks
}

var layerNames = map[string]string{
	"lan":     "Local network",
	"line":    "Router to ISP",
	"isp":     "Inside the ISP or beyond",
	"beyond":  "Past your network",
	"icmp":    "Pings only",
	"unknown": "Unknown",
}

// verdict places a dropout by where the pings stopped: which probes kept
// answering during it. Its text states what was measured (replies per probe),
// not guesses at causes, and it carries the numbers it's based on.
func (m *Monitor) verdict(g *group, start, end time.Time) verdict {
	from, to := start.Unix(), end.Unix()
	if to <= from {
		to = from + 1
	}
	base := from - 600
	reliable := func(p *probe) bool {
		r, n := p.rate(base, from)
		return n >= 30 && r >= 0.8
	}
	answered := func(p *probe) bool {
		r, n := p.rate(from, to)
		return n > 0 && r >= 0.5
	}

	// The evidence: replies from the router and each hop during the dropout,
	// and the TCP checks that ran in it.
	var ev []string
	gp := m.gatewayProbe()
	tallyOf := func(name string, p *probe) {
		ok, n := p.tally(from, to)
		s := fmt.Sprintf("%s %d/%d", name, ok, n)
		if !reliable(p) {
			s += " (not answering reliably before)"
		}
		ev = append(ev, s)
	}
	if gp != nil {
		tallyOf(fmt.Sprintf("router %s", gp.ip), gp)
	}
	// Private hops count as your side only before the first public or CGNAT
	// hop: many ISPs number routers inside their own network privately too.
	ispFrom := 0
	for _, p := range m.probes {
		if p.kind == "hop" && p.ip != nil && !(m.gwIP != nil && p.ip.Equal(m.gwIP)) && !homeAddr(p.ip) && (ispFrom == 0 || p.ttl < ispFrom) {
			ispFrom = p.ttl
		}
	}
	var home, isp []*probe
	for _, p := range m.probes {
		if p.kind != "hop" || p.ip == nil || (m.gwIP != nil && p.ip.Equal(m.gwIP)) {
			continue
		}
		tallyOf(fmt.Sprintf("hop %d %s", p.ttl, p.ip), p)
		if !reliable(p) {
			continue
		}
		if homeAddr(p.ip) && (ispFrom == 0 || p.ttl < ispFrom) {
			home = append(home, p)
		} else {
			isp = append(isp, p)
		}
	}
	tcpOK, tcpN := 0, 0
	for _, s := range m.tcpHist {
		if s.t >= from && s.t < to {
			tcpN++
			if s.ok {
				tcpOK++
			}
		}
	}
	if tcpN > 0 {
		ev = append(ev, fmt.Sprintf("TCP %d/%d worked", tcpOK, tcpN))
	}
	ev = append(ev, fmt.Sprintf("replies counted over %ds", to-from))
	v := func(layer, text string) verdict {
		return verdict{layer, text, strings.Join(ev, ", ")}
	}
	got := func(p *probe) string {
		ok, n := p.tally(from, to)
		return fmt.Sprintf("%d of %d", ok, n)
	}

	if lk := m.linkDuring(start, end); lk != nil {
		what := "network adapter " + lk.name + " went down"
		if lk.kind == "wifi" {
			what = "Wi-Fi (" + lk.name + ") disconnected"
		}
		ev = append([]string{what}, ev...)
		return v("lan", fmt.Sprintf("This computer's %s during the dropout.", what))
	}
	// Most of the TCP checks during the dropout (it runs them every 2 s while
	// it lasts) working means real traffic flowed and only pings were lost.
	if g.evType == "dropout" && tcpN >= 2 && tcpOK*2 > tcpN {
		return v("icmp", fmt.Sprintf("Pings to every target failed, but %d of the %d TCP connection checks during this time worked: traffic other than pings was getting through.", tcpOK, tcpN))
	}
	if gp != nil && reliable(gp) && !answered(gp) {
		return v("lan", fmt.Sprintf("Your router (%s) answered %s pings during the dropout, after answering reliably for the 10 minutes before. The pings stopped at or before your router.", gp.ip, got(gp)))
	}
	gwOK := gp != nil && reliable(gp) && answered(gp)
	// Hops with private addresses past your router, before the first ISP
	// address, are still on your side of the line: usually the ISP's modem, or
	// a second router (double NAT).
	side := ""
	if gwOK {
		side = fmt.Sprintf("your router (%s)", gp.ip)
	}
	for _, h := range home {
		if !answered(h) {
			return v("lan", fmt.Sprintf("Your router kept answering, but hop %d (%s), a private address before the ISP's first public address, answered %s pings. The pings stopped at that device on your side of the line (for example a modem or second router) or the cable to it.", h.ttl, h.ip, got(h)))
		}
		side = fmt.Sprintf("hop %d (%s, the last device on your side)", h.ttl, h.ip)
	}
	if len(isp) == 0 {
		if side != "" {
			return v("beyond", fmt.Sprintf("%s kept answering, but none of the internet targets did, so the pings stopped past your network. No ISP hop had answered pings reliably beforehand, so it can't be placed more precisely (between your premises and the ISP, or inside the ISP).", capFirst(side)))
		}
		if gp == nil {
			return v("unknown", "Router monitoring is off, so there's no reading to place the dropout.")
		}
		return v("unknown", "Your router wasn't answering pings reliably before the dropout, so there's no reading to place it.")
	}
	if side == "" {
		side = "your router"
	}
	var lastOK *probe
	for _, h := range isp {
		if answered(h) {
			lastOK = h
			continue
		}
		if lastOK == nil {
			return v("line", fmt.Sprintf("%s kept answering, but the ISP's first hop (hop %d, %s) answered %s pings. The pings stopped between your premises and that hop.", capFirst(side), h.ttl, h.ip, got(h)))
		}
		return v("isp", fmt.Sprintf("ISP hops answered up to hop %d (%s), but hop %d (%s) answered %s pings. The pings stopped inside the ISP's network, after hop %d.", lastOK.ttl, lastOK.ip, h.ttl, h.ip, got(h), lastOK.ttl))
	}
	return v("isp", fmt.Sprintf("Your router and the ISP's hops up to hop %d (%s) kept answering, but none of the internet targets did. The pings stopped after hop %d. (A hop answering pings shows it's up, not that traffic was passing through it.)", lastOK.ttl, lastOK.ip, lastOK.ttl))
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ---- every minute ----

func (m *Monitor) flushMinute(next time.Time) {
	if m.minute == 0 {
		return
	}
	mt := time.Unix(m.minute, 0)
	hhmm := mt.Format("15:04")
	rec := Rec{K: "m", U: m.minute, P: map[string]Stat{}, Down: min(60, int(math.Round(m.minDown))), Down6: min(60, int(math.Round(m.minDown6)))}
	logLine := func(name string, s Stat) {
		if s.Sent == 0 {
			return
		}
		m.store.Detail(next, summaryLine(hhmm, name, s))
	}
	// Internet: all IPv4 targets combined, leaving out seconds inside a dropout
	// (those are counted as downtime instead).
	var jits []float64
	for _, p := range m.probes {
		if p.kind == "target" && p.acc.jn > 0 {
			jits = append(jits, p.acc.jsum/float64(p.acc.jn))
		}
	}
	is := m.inetAcc.stat("")
	is.Jit = round1(mean(jits))
	if m.inetAcc.sent > 0 || m.minDown > 0 {
		rec.I = &is
		line := ""
		if m.minDown > 0 {
			line = fmt.Sprintf(" (+%ds with no target answering)", rec.Down)
		}
		logLine("internet"+line, is)
	}
	if m.ipv6 {
		s6 := m.inet6Acc.stat("")
		var j6 []float64
		for _, p := range m.probes {
			if p.kind == "target6" && p.acc.jn > 0 {
				j6 = append(j6, p.acc.jsum/float64(p.acc.jn))
			}
		}
		s6.Jit = round1(mean(j6))
		rec.I6 = &s6
		logLine("ipv6", s6)
	}
	for _, p := range m.probes {
		if p.ip == nil || p.acc.sent == 0 {
			continue
		}
		label := p.label
		if p.kind == "hop" {
			label = fmt.Sprintf("hop %d", p.ttl)
			if p.label != "" {
				label += " · " + p.label
			}
		}
		s := p.acc.stat(label)
		rec.P[p.key] = s
		if p.kind == "target" {
			m.store.Log(next, summaryLine(hhmm, p.name(), s))
		} else {
			logLine(p.name(), s)
		}
		p.acc = acc{}
	}
	if m.dnsAcc.N > 0 {
		d := m.dnsAcc
		if d.OK > 0 {
			d.Ms = round1(m.dnsMsSum / float64(d.OK))
		}
		rec.DNS = &d
	}
	if m.tcpAcc.N > 0 {
		c := m.tcpAcc
		if c.OK > 0 {
			c.Ms = round1(m.tcpMsSum / float64(c.OK))
		}
		rec.TCP = &c
	}
	// Degraded: an internet quality rule (loss, latency or jitter) was active.
	why := m.eng.qualityTitles()
	rec.Deg = why
	// A Wi-Fi disconnection still going counts up to the end of this minute,
	// and carries on into the next.
	carryOff := time.Time{}
	if off := m.wifiAcc.lastOff; !off.IsZero() {
		end := mt.Add(time.Minute)
		if off.Before(end) {
			m.wifiAcc.offSecs += int(end.Sub(off).Seconds())
		}
		carryOff = end
		if off.After(end) {
			carryOff = off
		}
	}
	if w := m.wifiAcc; w.n > 0 || w.offSecs > 0 {
		ws := &WifiStat{Name: w.name, Min: w.min, Off: min(60, w.offSecs)}
		if w.n > 0 {
			ws.Q = w.sum / w.n
		}
		rec.Wifi = ws
	}
	m.wifiAcc = wifiAcc{lastOff: carryOff}
	m.store.Data(next, rec)
	if why != "" && !m.degraded {
		m.degraded, m.degStart, m.degWhy = true, mt, why
		m.degID = m.newID("degraded", mt)
		m.logf(next, "*** DEGRADED *** %s (%s)", hhmm, why)
		m.event(next, Rec{Type: "degraded_start", ID: m.degID, Start: mt.Unix(), Title: "Degraded connection", Detail: why})
	} else if why != "" {
		m.degWhy = why
	} else if why == "" && m.degraded {
		m.degraded = false
		d := mt.Sub(m.degStart)
		m.logf(next, "DEGRADED END (lasted %s)", fmtDur(d))
		m.event(next, Rec{Type: "degraded", ID: m.degID, Start: m.degStart.Unix(), End: mt.Unix(), Dur: d.Seconds(), Title: "Degraded connection", Detail: m.degWhy})
	}
	m.inetAcc, m.inet6Acc = acc{}, acc{}
	m.minDown, m.minDown6 = 0, 0
	m.dnsAcc, m.tcpAcc = CheckStat{}, CheckStat{}
	m.dnsMsSum, m.tcpMsSum = 0, 0
	m.checkClock(next)
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

// checkClock asks the system (Windows Time, or the kernel's NTP state on
// Linux) whether the clock is synchronised. It never blocks.
func (m *Monitor) checkClock(t time.Time) {
	ok, why := clockStatus()
	m.clockWhy = why
	if ok == 0 && m.clockOK != 0 {
		m.logf(t, "WARNING the system clock isn't synchronised (%s), so timestamps may drift", why)
		m.eng.signal(t, watchSystem, condClock, false, true, "the system clock isn't synchronised ("+why+")")
		m.event(t, Rec{Type: "clock", Title: "Clock not synchronised", Detail: clockAdvice(why)})
	} else if ok == 1 && m.clockOK == 0 {
		m.logf(t, "Clock synchronised again")
	}
	m.clockOK = ok
}

// maintenance runs every minute: gateway changes, compressing and cleanup.
func (m *Monitor) maintenance(t time.Time) {
	if n, err := m.store.TakeWriteErr(); err != nil {
		logWarn(fmt.Sprintf("%d writes to the logs in %s failed in the last minute, so some evidence is missing: %v", n, m.cfg.LogDir, err))
	}
	m.mu.Lock()
	m.refreshGateway(t)
	day := t.Format(dayFormat)
	newDay := day != m.day
	m.day = day
	first := m.cleanup.At.IsZero()
	runCleanup := newDay || first || t.Sub(m.cleanup.At) >= 10*time.Minute
	m.mu.Unlock()
	if newDay || first {
		m.store.CompressOld(day)
	}
	if runCleanup {
		r := runCleanupPass(m.cfg, m.store, t)
		m.mu.Lock()
		if r.Warn != "" && r.Warn != m.cleanup.Warn {
			m.logf(t, "WARNING %s", r.Warn)
		}
		m.eng.signal(t, watchSystem, condDisk, r.LowSpace, false, "free disk space below DISK_MIN_FREE ("+m.cfg.DiskMinFree.String()+")")
		m.cleanup = r
		for _, line := range r.Log {
			m.shared(t, "%s", line)
		}
		for _, line := range r.Other {
			m.logf(t, "%s", line)
		}
		if len(r.Deleted) > 0 {
			m.event(t, Rec{Type: "cleanup", Title: "Old logs cleaned up", Detail: strings.Join(r.Log, "; ")})
		}
		m.mu.Unlock()
	}
	m.checkNetwork(t)
	m.mu.Lock()
	m.loadBaselineFile(t)
	if m.coll == nil && m.base == nil && m.cfg.DynamicSetup && !m.collRetry.IsZero() && !t.Before(m.collRetry) {
		m.coll = newCollector(t, baselineFor(m.cfg))
		m.logf(t, "BASELINE measuring the connection for %s (trying again)", fmtDur(m.coll.dur))
	}
	m.mu.Unlock()
	// Drop TCP samples older than the in-memory history.
	m.mu.Lock()
	cut := t.Unix() - histLen
	i := 0
	for i < len(m.tcpHist) && m.tcpHist[i].t < cut {
		i++
	}
	m.tcpHist = m.tcpHist[i:]
	m.mu.Unlock()
}

// ---- traceroutes ----

func (m *Monitor) traceLoop(ctx context.Context) {
	tk := time.NewTicker(m.cfg.TraceEvery)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			m.mu.RLock()
			down := m.inet.down
			m.mu.RUnlock()
			if !down {
				m.runTrace("scheduled", nil)
			}
		}
	}
}

func (m *Monitor) runTrace(reason string, pd *pendingDrop) {
	if m.pinger == nil { // only in tests
		if pd != nil {
			m.mu.Lock()
			pd.traceDone = true
			if pd.ended {
				m.writeDropout(time.Now(), pd)
			}
			m.mu.Unlock()
		}
		return
	}
	dst := m.cfg.Targets[0].IP
	started := time.Now()
	if m.pinger.Unprivileged() {
		m.mu.Lock()
		if reason == "startup" {
			m.logf(started, "NOTE traceroutes and hop monitoring need raw ICMP sockets, which this app doesn't have (it pings without special rights); targets and your router are still pinged")
		}
		if pd != nil {
			pd.traceDone = true
			if pd.ended {
				m.writeDropout(started, pd)
			}
		}
		m.mu.Unlock()
		return
	}
	hops := m.pinger.Traceroute(dst, m.cfg.TraceMaxHops)
	t := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	traceText, summary := traceEntry(reason, dst.String(), m.cfg.TraceMaxHops, hops)
	m.store.Log(started, traceText)
	if reason == "dropout" || reason == "restored" {
		m.store.Hit(started, traceText)
	}
	rec := Rec{Type: "trace", ID: m.newID("trace", started), Reason: reason, Target: dst.String(), Hops: hops, Title: "Traceroute (" + reason + ")", Detail: summary}
	m.store.Data(t, Rec{K: "e", U: started.Unix(), Type: rec.Type, ID: rec.ID, Reason: reason, Target: rec.Target, Hops: hops, Title: rec.Title, Detail: summary})
	rec.K, rec.U = "e", started.Unix()
	m.lastTrace = &rec
	if pd != nil {
		pd.hops, pd.traceDone = hops, true
		if pd.ended {
			m.writeDropout(t, pd)
		}
	}
	if (reason == "scheduled" || reason == "startup") && !m.inet.down {
		m.updateHops(t, hops)
		if len(hops) > 0 && hops[len(hops)-1].Reached {
			m.checkRoute(t, hops)
		}
	}
}

func (m *Monitor) checkRoute(t time.Time, hops []Hop) {
	n := max(m.hopsWatched, 3) + 3
	sig := make([]string, 0, n)
	for i := 0; i < n && i < len(hops); i++ {
		sig = append(sig, hops[i].IP)
	}
	if m.routeSig != nil {
		var changes []string
		for i := 0; i < len(sig) && i < len(m.routeSig); i++ {
			if sig[i] != "" && m.routeSig[i] != "" && sig[i] != m.routeSig[i] {
				changes = append(changes, fmt.Sprintf("hop %d %s → %s", i+1, m.routeSig[i], sig[i]))
			}
		}
		if len(changes) > 0 {
			d := strings.Join(changes, ", ")
			m.logf(t, "ROUTE CHANGED: %s", d)
			m.event(t, Rec{Type: "route", Title: "Route changed", Detail: d, Hops: hops})
			m.eng.signal(t, watchRoute, condChanges, false, true, d)
		}
	}
	// Keep known addresses for hops that were silent this time.
	for i := range sig {
		if sig[i] == "" && i < len(m.routeSig) {
			sig[i] = m.routeSig[i]
		}
	}
	m.routeSig = sig
	m.saveState()
}

// checkCGNAT traces the route to this connection's own public IP. If the
// public IP answers before any ISP address, it's on your own equipment (no
// carrier-grade NAT). If the route goes into the ISP first, the public IP is
// on the ISP's equipment, which is what carrier-grade NAT looks like. An ISP
// router numbered in 100.64.0.0/10 alone proves neither: ISPs use that range
// inside their networks for customers with public IPs too. Runs when the
// public IP is first seen or changes, and hourly while it can't tell.
func (m *Monitor) checkCGNAT(ip string) {
	pub := net.ParseIP(ip)
	if m.pinger == nil || m.pinger.Unprivileged() || pub == nil || pub.To4() == nil {
		return
	}
	m.mu.RLock()
	due := !m.inet.down && (ip != m.cgnatFor || (m.cgnat == "" && time.Since(m.cgnatAt) > time.Hour))
	gw := m.gwIP
	m.mu.RUnlock()
	if !due {
		return
	}
	hops := m.pinger.Traceroute(pub, min(m.cfg.TraceMaxHops, 8))
	state, detail := classifyCGNAT(pub, gw, hops)
	t := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cgnatFor, m.cgnatAt = ip, t
	if state == m.cgnat && detail == m.cgnatDetail {
		return
	}
	was := m.cgnat
	m.cgnat, m.cgnatDetail = state, detail
	switch state {
	case "yes":
		m.logf(t, "CGNAT: %s", detail)
		m.event(t, Rec{Type: "cgnat", Title: "Public IP not on your equipment (CGNAT)", Detail: detail})
	case "no":
		m.logf(t, "NO CGNAT: %s", detail)
	default:
		if was != "" {
			m.logf(t, "CGNAT check: the trace to the public IP %s got no answer, so it can't tell", ip)
		}
	}
}

// classifyCGNAT reads a traceroute to the public IP: "no" when the public IP
// answered before any ISP (public or CGNAT) address, "yes" when an ISP address
// answered before it (or it never answered), "" when nothing past your own
// network answered.
func classifyCGNAT(pub, gw net.IP, hops []Hop) (string, string) {
	var isp *Hop
	for i := range hops {
		h := &hops[i]
		ip := net.ParseIP(h.IP)
		if ip == nil {
			continue
		}
		if h.Reached || ip.Equal(pub) {
			if isp == nil {
				return "no", fmt.Sprintf("your public IP (%s) answered at hop %d, before any ISP address, so it's on your own equipment: no carrier-grade NAT", pub, h.TTL)
			}
			break
		}
		if isp == nil && !homeAddr(ip) && !(gw != nil && ip.Equal(gw)) {
			isp = h
		}
	}
	if isp != nil {
		return "yes", fmt.Sprintf("the route to your public IP (%s) went through hop %d (%s), an ISP address, so the public IP isn't on your own equipment. Carrier-grade NAT looks like this (so does a VPN on this computer)", pub, isp.TTL, isp.IP)
	}
	return "", ""
}

// ---- saved state (survives restarts) ----

type savedState struct {
	Format   int      `json:"format"` // stateFormat (migrate.go)
	PublicIP string   `json:"public_ip"`
	Route    []string `json:"route"`
}

func (m *Monitor) statePath() string { return filepath.Join(m.cfg.LogDir, ".state.json") }

func (m *Monitor) loadState() {
	b, err := os.ReadFile(m.statePath())
	if err != nil {
		return
	}
	var s savedState
	if json.Unmarshal(b, &s) == nil {
		m.publicIP, m.routeSig = s.PublicIP, s.Route
	}
}

func (m *Monitor) saveState() {
	b, _ := json.Marshal(savedState{Format: stateFormat, PublicIP: m.publicIP, Route: m.routeSig})
	tmp := m.statePath() + ".tmp"
	if os.WriteFile(tmp, b, 0o640) == nil {
		replaceFile(tmp, m.statePath()) // removes tmp if it fails
	}
}

// ---- Windows extras: sleep, adapters and Wi-Fi ----

// Suspend is called when Windows says the computer is going to sleep.
func (m *Monitor) Suspend(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.sleepAt.IsZero() {
		return
	}
	m.flushMinute(t)
	m.minute = 0
	m.sleepAt = t
	m.logf(t, "SYSTEM SLEEP (the computer is going to sleep, so monitoring pauses)")
	m.saveState()
}

// Resume is called when Windows says the computer has woken up.
func (m *Monitor) Resume(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sleepAt.IsZero() {
		return
	}
	from := m.sleepAt
	m.sleepAt = time.Time{}
	d := t.Sub(from)
	m.logf(t, "SYSTEM RESUMED (asleep for %s; not counted as up or down)", fmtDur(d))
	m.event(t, Rec{Type: "sleep", ID: m.newID("sleep", from), Start: from.Unix(), End: t.Unix(), Dur: round1(d.Seconds()),
		Title: "Computer asleep", Detail: "Nothing was monitored while the computer slept, so this time isn't counted as up or down."})
	m.minute = t.Unix() / 60 * 60
	m.afterPause(t, "")
}

// afterPause gets ready for the network to come back after a sleep or a
// freeze: half-counted misses are forgotten, and for up to a minute misses
// aren't counted until a target answers (Wi-Fi often needs a few seconds).
func (m *Monitor) afterPause(t time.Time, why string) {
	if why != "" {
		m.logf(t, "WARNING %s; waiting for the network before counting missed pings", why)
	}
	m.graceUntil = t.Add(60 * time.Second)
	m.lastRound = t
	m.eng.reset()
	if m.coll != nil {
		m.coll = newCollector(t.Add(60*time.Second), baselineFor(m.cfg)) // start again once the network is back
	}
	for _, g := range []*group{&m.inet, &m.inet6} {
		if !g.down {
			g.consec = 0
		}
	}
	for _, p := range m.probes {
		if !p.down {
			p.consec = 0
		}
	}
}

// LinkEvent is a change seen by the adapter watcher.
type LinkEvent struct {
	Adapter string // name in Network Connections
	Kind    string // "adapter" or "wifi"
	Up      bool
	Detail  string // e.g. "cable unplugged", or the Wi-Fi network name
}

// Link records an adapter or Wi-Fi going down or coming back.
func (m *Monitor) Link(t time.Time, ev LinkEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := ev.Kind + ":" + ev.Adapter
	ls := m.linkDown[key]
	title := "Network adapter down: " + ev.Adapter
	if ev.Kind == "wifi" {
		title = "Wi-Fi disconnected: " + ev.Adapter
	}
	if !ev.Up {
		if ls != nil {
			return
		}
		ls = &linkSpan{name: ev.Adapter, kind: ev.Kind, start: t, detail: ev.Detail}
		ls.id = m.newID(ev.Kind, t)
		m.linkDown[key] = ls
		m.links = append(m.links, ls)
		if len(m.links) > 200 {
			m.links = m.links[len(m.links)-200:]
		}
		if ev.Kind == "wifi" {
			m.logf(t, "*** WIFI DISCONNECTED *** %s %s", ev.Adapter, paren(ev.Detail))
			m.wifiAcc.lastOff = t
		} else {
			m.logf(t, "*** ADAPTER DOWN *** %s %s", ev.Adapter, paren(ev.Detail))
		}
		m.event(t, Rec{Type: ev.Kind + "_start", ID: ls.id, Start: t.Unix(), Title: title, Target: ev.Adapter, Detail: ev.Detail})
		m.eng.signal(t, watchAdapter, condGoesDown, true, false, strings.TrimSpace(ev.Adapter+" "+paren(ev.Detail)))
		return
	}
	if ls == nil {
		if ev.Kind == "wifi" && ev.Detail != "" {
			m.logf(t, "WIFI CONNECTED %s %s", ev.Adapter, paren(ev.Detail))
		}
		return
	}
	ls.end = t
	delete(m.linkDown, key)
	d := t.Sub(ls.start)
	if ev.Kind == "wifi" {
		m.logf(t, "WIFI CONNECTED %s %s (disconnected for %s)", ev.Adapter, paren(ev.Detail), fmtDur(d))
		if !m.wifiAcc.lastOff.IsZero() {
			m.wifiAcc.offSecs += int(t.Sub(m.wifiAcc.lastOff).Seconds())
			m.wifiAcc.lastOff = time.Time{}
		}
	} else {
		m.logf(t, "ADAPTER UP %s (down for %s)", ev.Adapter, fmtDur(d))
	}
	m.event(t, Rec{Type: ev.Kind, ID: ls.id, Start: ls.start.Unix(), End: t.Unix(), Dur: round1(d.Seconds()), Title: title, Target: ev.Adapter, Detail: ls.detail})
	if len(m.linkDown) == 0 {
		m.eng.signal(t, watchAdapter, condGoesDown, false, false, ev.Adapter+" connected again")
	}
}

// WifiSignal records the current Wi-Fi state, about every 10 seconds.
func (m *Monitor) WifiSignal(w WifiLive) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wifi = w
	if w.Connected && w.Quality > 0 {
		a := &m.wifiAcc
		a.name = w.Adapter
		a.sum += w.Quality
		a.n++
		if a.min == 0 || w.Quality < a.min {
			a.min = w.Quality
		}
	}
}

// linkDuring finds an adapter or Wi-Fi outage that overlapped a dropout
// (a few seconds' slack either side, since the two are noticed separately).
func (m *Monitor) linkDuring(start, end time.Time) *linkSpan {
	for i := len(m.links) - 1; i >= 0; i-- {
		l := m.links[i]
		e := l.end
		if e.IsZero() {
			e = end
		}
		if l.start.Before(end.Add(5*time.Second)) && e.After(start.Add(-5*time.Second)) {
			return l
		}
	}
	return nil
}

func paren(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

// startedLine is the shared log's MONITOR STARTED line (docs/log-format.md).
func startedLine(cfg *Config, edition string) string {
	names := make([]string, 0, len(cfg.Targets))
	for _, t := range cfg.Targets {
		names = append(names, t.Name())
	}
	return fmt.Sprintf("MONITOR STARTED (DropTrace %s, %s, log format %d; targets %s; ping every %s, timeout %s; traceroute every %s, %d hops max; dropout after %d missed in a row)",
		version, edition, logFormat, strings.Join(names, ", "), fmtSecs(cfg.PingEvery), fmtSecs(cfg.PingTimeout), fmtSecs(cfg.TraceEvery), cfg.TraceMaxHops, cfg.DropAfter)
}

// summaryLine is a minute's SUMMARY line for one probe.
func summaryLine(hhmm, name string, s Stat) string {
	line := fmt.Sprintf("SUMMARY %s %s - sent %d, replies %d, lost %d (%.1f%%)", hhmm, name, s.Sent, s.Recv, s.Sent-s.Recv, s.Loss())
	if s.Recv > 0 {
		line += fmt.Sprintf(", rtt min/avg/max %s/%s/%s ms, jitter %s ms", fmtMs(s.Min), fmtMs(s.Avg), fmtMs(s.Max), fmtMs(s.Jit))
	}
	return line
}

// traceEntry is a traceroute's TRACEROUTE entry in the shared log, and how it
// ended ("reached the target", "stopped after hop 3 (10.0.0.1)", "no hop answered").
func traceEntry(reason, dst string, maxHops int, hops []Hop) (string, string) {
	var b strings.Builder
	last := ""
	for _, h := range hops {
		if h.IP == "" {
			fmt.Fprintf(&b, "\n    %2d  *", h.TTL)
			continue
		}
		last = fmt.Sprintf("hop %d (%s)", h.TTL, h.IP)
		extra := ""
		if h.Unreach {
			extra = "  !unreachable"
		}
		fmt.Fprintf(&b, "\n    %2d  %-15s  %s ms%s", h.TTL, h.IP, fmtMs(round1(h.RTTms)), extra)
	}
	summary := "reached the target"
	if len(hops) == 0 || !hops[len(hops)-1].Reached {
		summary = "no hop answered"
		if last != "" {
			summary = "stopped after " + last
		}
	}
	return fmt.Sprintf("TRACEROUTE (%s) to %s, %d hops max: %s%s", reason, dst, maxHops, summary, b.String()), summary
}
