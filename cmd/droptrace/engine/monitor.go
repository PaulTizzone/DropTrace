package engine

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

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

const histLen = 7200 // seconds of per-probe history kept in memory (for verdicts)

const sparkLen = 120 // pings shown in each probe's sparkline

// ---- per-probe bookkeeping ----

type Acc struct {
	sent, recv int
	min, max   float64
	sum        float64
	jsum       float64
	jn         int
	last       float64
	hasLast    bool
}

func (a *Acc) Add(ok bool, rtt float64) {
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

func (a *Acc) Stat(name string) logstore.Stat {
	s := logstore.Stat{Name: name, Sent: a.sent, Recv: a.recv}
	if a.recv > 0 {
		s.Min, s.Max, s.Avg = human.Round1(a.min), human.Round1(a.max), human.Round1(a.sum/float64(a.recv))
	}
	if a.jn > 0 {
		s.Jit = human.Round1(a.jsum / float64(a.jn))
	}
	return s
}

type Probe struct {
	Key   string `json:"-"`
	Kind  string `json:"-"` // target, target6, gateway, hop
	IP    net.IP `json:"-"`
	Label string `json:"-"`
	TTL   int    `json:"-"` // hops only

	LastOK    bool    `json:"-"`
	LastRTT   float64 `json:"-"`
	lastAt    time.Time
	consec    int
	down      bool
	downSince time.Time

	hist  [histLen]int8 // 1 replied, 0 missed
	histT [histLen]int64

	acc       Acc
	SentTotal uint64    `json:"-"`
	LostTotal uint64    `json:"-"`
	spark     []float64 // the last sparkLen pings, -1 = lost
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
	}
	if p.Label != "" {
		return p.IP.String() + " (" + p.Label + ")"
	}
	return p.IP.String()
}

// record adds one ping. The history is kept per second; when PING_EVERY is
// under a second, a second only counts as answered if every ping in it was.
func (p *Probe) record(t int64, ok bool, rtt float64) {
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
	p.acc.Add(ok, rtt)
	p.SentTotal++
	if !ok {
		p.LostTotal++
		rtt = -1
	}
	if rtt >= 0 {
		rtt = human.Round2(rtt)
	}
	p.spark = append(p.spark, rtt)
	if len(p.spark) > sparkLen {
		p.spark = p.spark[len(p.spark)-sparkLen:]
	}
}

// rate returns the share of answered pings in [from, to), and how many were sent.
func (p *Probe) rate(from, to int64) (float64, int) {
	ok, n := p.tally(from, to)
	if n == 0 {
		return 0, 0
	}
	return float64(ok) / float64(n), n
}

// tally counts the answered and sent pings in [from, to).
func (p *Probe) tally(from, to int64) (ok, n int) {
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
	Down      bool `json:"-"`
	start     time.Time
	id        string
	Pending   *pendingDrop `json:"-"`
}

// pendingDrop holds a dropout whose end is waiting for its traceroute to finish.
type pendingDrop struct {
	id        string
	start     time.Time
	end       time.Time
	ended     bool
	traceDone bool
	hops      []netprobe.Hop
	verdict   verdict
	evType    string
	Written   bool `json:"-"`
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
	Cfg    *config.Config        `json:"-"`
	Store  *logstore.Store       `json:"-"`
	Pinger *netprobe.Pinger      `json:"-"`
	Notify *analyser.Notifier    `json:"-"`
	Eng    *analyser.RulesEngine `json:"-"`
	IPv6   bool                  `json:"-"`

	Mu          sync.RWMutex `json:"-"`
	Started     time.Time    `json:"-"`
	Probes      []*Probe     `json:"-"`
	GwIP        net.IP       `json:"-"`
	Inet        group        `json:"-"`
	Inet6       group        `json:"-"`
	Minute      int64        `json:"-"`
	minDown     float64      // seconds with no target answering, this minute
	minDown6    float64
	inetAcc     Acc
	inet6Acc    Acc
	Degraded    bool `json:"-"`
	degStart    time.Time
	degWhy      string
	degID       string
	DNSAcc      logstore.CheckStat `json:"-"`
	DNSMsSum    float64            `json:"-"`
	TCPAcc      logstore.CheckStat `json:"-"`
	TCPMsSum    float64            `json:"-"`
	dnsOut      outage
	dnsSysOut   outage
	tcpOut      outage
	tcpHist     []tcpSample
	hopsWatched int           // hops being pinged now (HOP_COUNT, or what "auto" chose)
	LastDNS     []CheckResult `json:"-"`
	LastTCP     []CheckResult `json:"-"`
	PublicIP    string        `json:"-"`
	publicAt    time.Time
	pipFailAt   time.Time
	CGNAT       string `json:"-"` // "yes", "no", or "" when not known: see checkCGNAT
	CGNATDetail string `json:"-"` // what the check found, in words
	cgnatFor    string // the public IP the check last ran for
	cgnatAt     time.Time
	ClockOK     int `json:"-"` // 1 synced, 0 not, -1 unknown
	lastTrace   *logstore.Rec
	routeSig    []string
	Network     *NetworkLive `json:"-"` // the router's network, once checked (network.go)
	recent      []logstore.Rec
	notes       []analyser.Note // the latest alert notes, for the desktop apps
	noteSeq     int64
	day         string
	Cleanup     CleanupResult `json:"-"`

	DropoutsTotal    int     `json:"-"`
	DropoutSecsTotal float64 `json:"-"`
	eventSeq         int

	// Windows extras
	clockWhy   string      // why the clock counts as unsynchronised
	sleepAt    time.Time   // when the computer went to sleep (zero while awake)
	graceUntil time.Time   // after waking up, wait for the network before counting misses
	lastRound  time.Time   // when the last ping round ran
	links      []*linkSpan // recent adapter / Wi-Fi outages, for verdicts
	linkDown   map[string]*linkSpan
	Wifi       WifiLive           `json:"-"` // latest Wi-Fi state
	Base       *analyser.Baseline `json:"-"`
	baseMod    time.Time          // baseline.json's time, to notice `droptrace setup` changing it
	Coll       *collector         `json:"-"` // measuring the baseline
	collRetry  time.Time          // when to try measuring again
	WifiAcc    WifiAcc            `json:"-"` // this minute's Wi-Fi signal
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

type WifiAcc struct {
	Name        string `json:"-"`
	Sum, N, Min int    `json:"-"`
	offSecs     int
	lastOff     time.Time
}

func NewMonitor(cfg *config.Config, store *logstore.Store, pinger *netprobe.Pinger, notify *analyser.Notifier) *Monitor {
	m := &Monitor{Cfg: cfg, Store: store, Pinger: pinger, Notify: notify, ClockOK: -1, linkDown: map[string]*linkSpan{}}
	m.Eng = analyser.NewRulesEngine(cfg, analyser.RulesOut{
		Line:  store.Event,
		Shown: m.shown,
		Incident: func(t time.Time, r logstore.Rec) {
			r.K, r.U = "e", t.Unix()
			store.Data(t, r)
			m.recent = append(m.recent, r)
		},
	})
	m.Inet = group{name: "internet", evType: "dropout"}
	m.Inet6 = group{name: "IPv6", evType: "ipv6"}
	for _, t := range cfg.Targets {
		m.Probes = append(m.Probes, &Probe{Key: "t:" + t.IP.String(), Kind: "target", IP: t.IP, Label: t.Label})
	}
	m.IPv6 = cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && netprobe.HasGlobalIPv6())
	if m.IPv6 && pinger != nil && pinger.Has6() {
		for _, t := range cfg.Targets6 {
			m.Probes = append(m.Probes, &Probe{Key: "t6:" + t.IP.String(), Kind: "target6", IP: t.IP, Label: t.Label})
		}
	} else {
		m.IPv6 = false
	}
	m.loadState()
	return m
}

// Logf writes to the programs' own details log; shared writes the lines that
// go in the .log every edition writes (docs/log-format.md).
func (m *Monitor) Logf(t time.Time, format string, a ...any) {
	m.Store.Detail(t, fmt.Sprintf(format, a...))
}

func (m *Monitor) Shared(t time.Time, format string, a ...any) {
	m.Store.Log(t, fmt.Sprintf(format, a...))
}

func (m *Monitor) newID(prefix string, t time.Time) string {
	m.eventSeq++
	return fmt.Sprintf("%s-%d-%d", prefix, t.Unix(), m.eventSeq)
}

// event writes an event record, keeps it for the dashboard and sends alerts.
func (m *Monitor) event(t time.Time, r logstore.Rec) {
	r.K = "e"
	r.U = t.Unix()
	m.Store.Data(t, r)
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
func (m *Monitor) shown(t time.Time, r config.Rule, s analyser.Subject, key string, step logstore.IncStep) {
	side := m.Inet.Down && (r.Watch.Kind == config.WatchDNS || r.Watch.Kind == config.WatchTCP || r.Watch.Kind == config.WatchPublicIP)
	if m.noteSeq == 0 {
		m.noteSeq = t.UnixMilli() // a restart can't reuse numbers the desktop app has seen
	}
	m.noteSeq++
	n := analyser.Note{Seq: m.noteSeq, T: step.T, Key: key, Rule: r.Key, Sev: step.Sev, Title: step.Title, Detail: step.Detail, End: step.End, Alert: r.Alert, Side: side}
	m.notes = append(m.notes, n)
	if len(m.notes) > 50 {
		m.notes = m.notes[len(m.notes)-50:]
	}
	m.Notify.Alert(n)
}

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
		m.Logf(t, "GATEWAY CHANGED from %s to %s", gp.IP, ip)
		gp.IP = ip
		gp.Key = "g:" + ip.String()
		gp.hist = [histLen]int8{}
		gp.histT = [histLen]int64{}
		gp.consec, gp.down = 0, false
	} else {
		m.Probes = append(m.Probes, &Probe{Key: "g:" + ip.String(), Kind: "gateway", IP: ip, Label: "your router"})
	}
	m.GwIP = ip
	m.sortProbes()
}

func (m *Monitor) sortProbes() {
	order := map[string]int{"gateway": 0, "hop": 1, "target": 2, "target6": 3}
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
	if !cfg.HopAuto {
		return cfg.HopCount
	}
	n := min(config.MaxAutoHops, cfg.TraceMaxHops)
	for _, h := range hops {
		ip := net.ParseIP(h.IP)
		if ip == nil || netprobe.HomeAddr(ip) || (gw != nil && ip.Equal(gw)) {
			continue
		}
		return min(n, h.TTL+1)
	}
	return n
}

// hopsText describes the hops being watched, for the log and the status.
func (m *Monitor) hopsText() string {
	if m.Cfg.HopAuto {
		if m.hopsWatched == 0 {
			return "auto"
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
		// A new address at the same hop (load-balanced ISP routers often take
		// turns) keeps the hop's reply history, so it stays usable for verdicts.
		// Per-minute stats and baseline limits follow the address (the key).
		if hp.IP == nil {
			hp.hist, hp.histT = [histLen]int8{}, [histLen]int64{}
		}
		hp.IP = ip
		hp.Key = fmt.Sprintf("h%d:%s", ttl, ip)
		hp.consec, hp.spark, hp.acc = 0, nil, Acc{}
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
	P   *Probe  `json:"-"`
	OK  bool    `json:"-"`
	RTT float64 `json:"-"`
}

func (m *Monitor) Run(ctx context.Context) {
	now := time.Now()
	m.Mu.Lock()
	m.Started = now
	m.day = now.Format(human.DayFormat)
	m.refreshGateway(now)
	names := []string{}
	for _, p := range m.Probes {
		if p.Kind == "target" || p.Kind == "target6" {
			names = append(names, p.name())
		}
	}
	gw := "off"
	if m.GwIP != nil {
		gw = m.GwIP.String()
	}
	m.Shared(now, "%s", logstore.StartedLine(m.Cfg, "app"))
	m.Logf(now, "MONITOR STARTED (version %s; targets %s; gateway %s; hops %s)", about.Version, strings.Join(names, ", "), gw, m.hopsText())
	m.event(now, logstore.Rec{Type: "monitor", Title: "Monitor started", Detail: "version " + about.Version})
	m.Eng.Signal(now, config.WatchSystem, config.CondMonitorStart, false, true, "monitor started (version "+about.Version+")")
	m.Minute = now.Unix() / 60 * 60
	m.checkClock(now)
	m.Mu.Unlock()

	m.Mu.Lock()
	m.loadBaselineFile(now)
	if m.Base == nil && m.Cfg.DynamicSetup {
		m.Coll = NewCollector(now, analyser.BaselineFor(m.Cfg))
		m.Logf(now, "BASELINE measuring the connection for %s (DYNAMIC_SETUP)", human.Dur(m.Coll.dur))
	}
	m.Mu.Unlock()
	m.maintenance(now)
	go m.runTrace("startup", nil)
	go m.traceLoop(ctx)
	if m.Cfg.DNSEvery > 0 {
		go m.dnsLoop(ctx)
	}
	if m.Cfg.TCPEvery > 0 && len(m.Cfg.TCPChecks) > 0 {
		go m.tcpLoop(ctx)
	}
	if m.Cfg.PublicIP {
		go m.publicIPLoop(ctx)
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
			// Each probe's address is copied under the lock: a gateway or hop
			// change rewrites it while pings are out.
			m.Mu.RLock()
			ps := make([]*Probe, 0, len(m.Probes))
			ips := make([]net.IP, 0, len(m.Probes))
			for _, p := range m.Probes {
				if p.IP != nil && (p.Kind != "target6" || m.IPv6) {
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
					r, ok, _ := m.Pinger.Probe(ip, 0, m.Cfg.PingTimeout)
					res[i] = PingResult{P: p, OK: ok && r.Kind == netprobe.KindEcho, RTT: float64(r.RTT.Microseconds()) / 1000}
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
			m.Mu.Lock()
			m.ProcessRound(r.t, r.res)
			m.Mu.Unlock()
		case t := <-maint.C:
			m.maintenance(t)
		}
	}
}

func (m *Monitor) stop(t time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for _, g := range []*group{&m.Inet, &m.Inet6} {
		if g.Down {
			m.endDropout(t, g, true)
		}
		if g.Pending != nil && !g.Pending.Written {
			g.Pending.traceDone = true
			m.writeDropout(t, g.Pending)
		}
	}
	inetUp := !m.Inet.Down
	m.trackOutage(t, &m.dnsOut, false, inetUp, "dns", "DNS OUTAGE", "DNS outage", "every DNS lookup failed on every server", "Ended because the monitor stopped.")
	m.trackOutage(t, &m.dnsSysOut, false, inetUp, "dns_system", "SYSTEM DNS FAILING", "Your usual DNS server failing", "lookups through this machine's normal DNS server failed", "Ended because the monitor stopped.")
	m.trackOutage(t, &m.tcpOut, false, inetUp, "tcp", "TCP FAILING", "TCP connections failing", "every TCP connection check failed", "Ended because the monitor stopped.")
	if m.Degraded {
		m.Degraded = false
		m.event(t, logstore.Rec{Type: "degraded", ID: m.degID, Start: m.degStart.Unix(), End: t.Unix(), Dur: t.Sub(m.degStart).Seconds(), Title: "Degraded connection", Detail: m.degWhy})
	}
	for _, p := range m.Probes {
		if p.down {
			m.handleSingle(t, p, true, map[bool]string{true: "gateway", false: "target"}[p.Kind == "gateway"])
		}
	}
	m.Eng.Tick(t, true)
	m.flushMinute(t)
	m.Eng.Signal(t, config.WatchSystem, config.CondMonitorStart, false, true, "monitor stopped (ran for "+human.Dur(t.Sub(m.Started))+")")
	m.Shared(t, "MONITOR STOPPED (ran for %s)", human.Dur(t.Sub(m.Started)))
	m.Logf(t, "MONITOR STOPPED (ran for %s)", human.Dur(t.Sub(m.Started)))
	m.event(t, logstore.Rec{Type: "monitor", Title: "Monitor stopped", Detail: "ran for " + human.Dur(t.Sub(m.Started))})
	m.saveState()
}

func (m *Monitor) ProcessRound(t time.Time, res []PingResult) {
	minute := t.Unix() / 60 * 60
	if minute != m.Minute {
		m.flushMinute(time.Unix(minute, 0))
		m.Minute = minute
	}
	if !m.sleepAt.IsZero() {
		return // asleep: rounds that slip through while suspending don't count
	}
	// A long pause between rounds means the computer slept (or the process was
	// frozen) without telling us. Treat it like waking up.
	if !m.lastRound.IsZero() && t.Sub(m.lastRound) > max(30*time.Second, 5*m.Cfg.PingEvery) {
		m.afterPause(t, fmt.Sprintf("no pings ran for %s (the computer was asleep or the monitor was held up)", human.Dur(t.Sub(m.lastRound))))
	}
	m.lastRound = t
	if !m.graceUntil.IsZero() {
		anyOK := false
		for _, r := range res {
			if r.OK && (r.P.Kind == "target" || r.P.Kind == "target6") {
				anyOK = true
			}
		}
		if !anyOK && t.Before(m.graceUntil) {
			return // still reconnecting after waking up: don't count these misses
		}
		if anyOK {
			m.Logf(t, "Network back after waking up")
		}
		m.graceUntil = time.Time{}
	}
	sec := t.Unix()
	got := map[*Probe]PingResult{}
	for _, r := range res {
		// A probe may have been replaced while this round ran.
		r.P.record(sec, r.OK, r.RTT)
		if !r.OK && r.P.Kind == "target" {
			line := fmt.Sprintf("MISSED %s: no reply within %s", r.P.name(), human.Secs(m.Cfg.PingTimeout))
			m.Store.Log(t, line)
			m.Store.Hit(t, line)
		}
		r.P.LastOK, r.P.lastAt = r.OK, t
		if r.OK {
			r.P.LastRTT = human.Round1(r.RTT)
		}
		got[r.P] = r
	}
	m.handleGroup(t, &m.Inet, "target", got, &m.inetAcc, &m.minDown)
	if m.IPv6 {
		m.handleGroup(t, &m.Inet6, "target6", got, &m.inet6Acc, &m.minDown6)
	}
	if gp := m.gatewayProbe(); gp != nil {
		if r, ok := got[gp]; ok {
			m.handleSingle(t, gp, r.OK, "gateway")
		}
	}
	m.feedEngine(t, res)
	if m.Coll != nil {
		m.Coll.Round(res)
		if m.Coll.Done(t) {
			m.finishBaseline(t)
		}
	}
}

// feedEngine gives the rules engine this round's pings: each probe, and the
// internet and IPv6 as a whole.
func (m *Monitor) feedEngine(t time.Time, res []PingResult) {
	var v4, v6 []analyser.Sample
	allFail := true
	type fed struct {
		s analyser.Subject
		x analyser.Sample
	}
	var each []fed
	for _, r := range res {
		p := r.P
		x := m.Eng.ProbeSample(p.Key, r.OK, r.RTT)
		each = append(each, fed{analyser.Subject{Key: p.Key, Name: p.name(), Kind: p.Kind, IP: p.IP, TTL: p.TTL}, x})
		switch p.Kind {
		case "target":
			v4 = append(v4, x)
			allFail = allFail && !r.OK
		case "target6":
			v6 = append(v6, x)
		}
	}
	allFail = allFail && len(v4) > 0
	down := m.Inet.Down
	if len(v4) > 0 {
		m.Eng.Ping(t, analyser.Subject{Key: "internet", Name: "internet", Kind: "internet"}, analyser.GroupSample(v4), down, allFail)
	}
	if len(v6) > 0 {
		m.Eng.Ping(t, analyser.Subject{Key: "ipv6", Name: "IPv6", Kind: "ipv6"}, analyser.GroupSample(v6), down, false)
	}
	for _, f := range each {
		m.Eng.Ping(t, f.s, f.x, down, allFail)
	}
	m.Eng.Tick(t, false)
}

// handleGroup works out dropouts for a set of targets: a dropout is only
// declared when every target in the set misses DROP_AFTER pings in a row.
func (m *Monitor) handleGroup(t time.Time, g *group, kind string, got map[*Probe]PingResult, ga *Acc, minDown *float64) {
	var members []PingResult
	for p, r := range got {
		if p.Kind == kind {
			members = append(members, r)
		}
	}
	if len(members) == 0 {
		return
	}
	allFail := true
	for _, r := range members {
		if r.OK {
			allFail = false
		}
	}
	if allFail {
		*minDown += m.Cfg.PingEvery.Seconds()
		if g.consec == 0 {
			g.firstFail = t
		}
		g.consec++
		if !g.Down {
			m.Logf(t, "MISSED all %s targets (no reply within %s)", strings.ToLower(g.name), human.Secs(m.Cfg.PingTimeout))
		}
		if !g.Down && g.consec >= m.Cfg.DropAfter {
			m.startDropout(t, g)
		}
		return
	}
	// At least one target answered: the connection is up.
	for _, r := range members {
		ga.Add(r.OK, r.RTT)
	}
	if g.Down {
		m.endDropout(t, g, false)
	}
	g.consec = 0
	for _, r := range members {
		m.handleSingle(t, r.P, r.OK, kind)
	}
}

// handleSingle logs a single target (or the gateway) going down and up while
// the rest of the connection works.
func (m *Monitor) handleSingle(t time.Time, p *Probe, ok bool, kind string) {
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
			m.Logf(t, "%s %s (down for %s)", what, p.name(), human.Dur(d))
			m.event(t, logstore.Rec{Type: typ, ID: p.Key + "-" + fmt.Sprint(p.downSince.Unix()), Start: p.downSince.Unix(), End: t.Unix(), Dur: d.Seconds(),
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
		m.Logf(t, "MISSED %s (no reply within %s)", p.name(), human.Secs(m.Cfg.PingTimeout))
	}
	if p.consec >= m.Cfg.DropAfter {
		p.down = true
		if kind == "gateway" {
			m.Logf(t, "*** GATEWAY DOWN *** %s stopped answering (%d missed in a row)", p.name(), p.consec)
			m.event(t, logstore.Rec{Type: "gateway_start", ID: p.Key + "-" + fmt.Sprint(p.downSince.Unix()), Start: p.downSince.Unix(), Title: "Router stopped answering", Target: p.name()})
		} else {
			m.Logf(t, "TARGET DOWN %s (%d missed in a row; other targets still answering)", p.name(), p.consec)
			m.event(t, logstore.Rec{Type: "target_start", ID: p.Key + "-" + fmt.Sprint(p.downSince.Unix()), Start: p.downSince.Unix(), Title: "Target unreachable: " + p.name(), Target: p.name()})
		}
	}
}

func (m *Monitor) startDropout(t time.Time, g *group) {
	g.Down = true
	g.start = g.firstFail
	g.id = m.newID(g.evType, g.start)
	title := "Internet dropout"
	if g.evType == "ipv6" {
		title = "IPv6 dropout"
	}
	if g.evType == "dropout" {
		m.Shared(t, "*** DROPOUT DETECTED *** (first missed ping at %s)", g.start.Format("15:04:05"))
	}
	m.Logf(t, "*** %s DETECTED *** (first missed ping at %s; none of the %s targets answered)",
		map[string]string{"dropout": "DROPOUT", "ipv6": "IPV6 DROPOUT"}[g.evType], g.start.Format("15:04:05"), g.name)
	m.event(t, logstore.Rec{Type: g.evType + "_start", ID: g.id, Start: g.start.Unix(), Title: title})
	pd := &pendingDrop{id: g.id, start: g.start, evType: g.evType}
	g.Pending = pd
	m.Eng.Dropout(t, map[string]string{"dropout": "internet", "ipv6": "ipv6"}[g.evType], g.start)
	// Clear single-target states: they're all down together now.
	for _, p := range m.Probes {
		if (g.evType == "dropout" && p.Kind == "target") || (g.evType == "ipv6" && p.Kind == "target6") {
			p.down, p.consec = false, 0
		}
	}
	if g.evType == "dropout" {
		go m.runTrace("dropout", pd)
		if m.Cfg.TCPEvery > 0 && len(m.Cfg.TCPChecks) > 0 {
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
		m.Mu.RLock()
		still := m.Inet.Pending == pd && !pd.ended
		checks, iface := m.Cfg.TCPChecks, m.Cfg.Interface
		m.Mu.RUnlock()
		if !still {
			return
		}
		go func(t0 time.Time) {
			res := RunTCPChecks(checks, iface)
			ok := false
			for _, r := range res {
				ok = ok || r.OK
			}
			m.Mu.Lock()
			m.tcpHist = append(m.tcpHist, tcpSample{t: t0.Unix(), ok: ok})
			m.Mu.Unlock()
		}(time.Now())
		<-tk.C
	}
}

func (m *Monitor) endDropout(t time.Time, g *group, stopping bool) {
	pd := g.Pending
	g.Down = false
	g.consec = 0
	d := t.Sub(g.start)
	if pd == nil {
		return
	}
	pd.end, pd.ended = t, true
	pd.verdict = m.verdict(g, g.start, t)
	if g.evType == "dropout" {
		m.DropoutsTotal++
		m.DropoutSecsTotal += d.Seconds()
	}
	note := ""
	if stopping {
		note = " (the monitor stopped while it was down)"
	}
	if g.evType == "dropout" {
		m.Shared(t, "*** CONNECTION RESTORED *** (down for %s)%s", human.Dur(d), note)
	}
	m.Logf(t, "*** %s *** (down for %s)%s", map[string]string{"dropout": "CONNECTION RESTORED", "ipv6": "IPV6 RESTORED"}[g.evType], human.Dur(d), note)
	m.Logf(t, "VERDICT %s (evidence: %s)", pd.verdict.Text, pd.verdict.Evidence)
	if g.evType == "dropout" && !stopping {
		go m.runTrace("restored", nil)
	}
	if pd.traceDone {
		m.writeDropout(t, pd)
	}
}

func (m *Monitor) writeDropout(t time.Time, pd *pendingDrop) {
	if pd.Written {
		return
	}
	pd.Written = true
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
	m.event(t, logstore.Rec{Type: pd.evType, ID: pd.id, Start: pd.start.Unix(), End: end.Unix(), Dur: human.Round1(end.Sub(pd.start).Seconds()),
		Title: title, Layer: v.Layer, Verdict: v.Text, Evidence: v.Evidence, Hops: pd.hops})
	if pd.evType == "dropout" {
		m.Eng.DropoutEnd(t, end.Sub(pd.start), strings.ToLower(analyser.LayerNames[v.Layer]))
	}
}

// ---- verdicts: where did it break? ----

type verdict struct {
	Layer    string // lan, line, isp, icmp, unknown
	Text     string
	Evidence string // the numbers behind it: replies per probe, TCP checks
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
	reliable := func(p *Probe) bool {
		r, n := p.rate(base, from)
		return n >= 30 && r >= 0.8
	}
	answered := func(p *Probe) bool {
		r, n := p.rate(from, to)
		return n > 0 && r >= 0.5
	}

	// The evidence: replies from the router and each hop during the dropout,
	// and the TCP checks that ran in it.
	var ev []string
	gp := m.gatewayProbe()
	tallyOf := func(name string, p *Probe) {
		ok, n := p.tally(from, to)
		s := fmt.Sprintf("%s %d/%d", name, ok, n)
		if !reliable(p) {
			s += " (not answering reliably before)"
		}
		ev = append(ev, s)
	}
	if gp != nil {
		tallyOf(fmt.Sprintf("router %s", gp.IP), gp)
	}
	// Private hops count as your side only before the first public or CGNAT
	// hop: many ISPs number routers inside their own network privately too.
	ispFrom := 0
	for _, p := range m.Probes {
		if p.Kind == "hop" && p.IP != nil && !(m.GwIP != nil && p.IP.Equal(m.GwIP)) && !netprobe.HomeAddr(p.IP) && (ispFrom == 0 || p.TTL < ispFrom) {
			ispFrom = p.TTL
		}
	}
	var home, isp []*Probe
	for _, p := range m.Probes {
		if p.Kind != "hop" || p.IP == nil || (m.GwIP != nil && p.IP.Equal(m.GwIP)) {
			continue
		}
		tallyOf(fmt.Sprintf("hop %d %s", p.TTL, p.IP), p)
		if !reliable(p) {
			continue
		}
		if netprobe.HomeAddr(p.IP) && (ispFrom == 0 || p.TTL < ispFrom) {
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
	got := func(p *Probe) string {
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
		return v("lan", fmt.Sprintf("Your router (%s) answered %s pings during the dropout, after answering reliably for the 10 minutes before. The pings stopped at or before your router.", gp.IP, got(gp)))
	}
	gwOK := gp != nil && reliable(gp) && answered(gp)
	// Hops with private addresses past your router, before the first ISP
	// address, are still on your side of the line: usually the ISP's modem, or
	// a second router (double NAT).
	side := ""
	if gwOK {
		side = fmt.Sprintf("your router (%s)", gp.IP)
	}
	for _, h := range home {
		if !answered(h) {
			return v("lan", fmt.Sprintf("Your router kept answering, but hop %d (%s), a private address before the ISP's first public address, answered %s pings. The pings stopped at that device on your side of the line (for example a modem or second router) or the cable to it.", h.TTL, h.IP, got(h)))
		}
		side = fmt.Sprintf("hop %d (%s, the last device on your side)", h.TTL, h.IP)
	}
	if len(isp) == 0 {
		if side != "" {
			return v("beyond", fmt.Sprintf("%s kept answering, but none of the internet targets did, so the pings stopped past your network. No ISP hop had answered pings reliably beforehand, so it can't be placed more precisely (between your premises and the ISP, or inside the ISP).", human.CapFirst(side)))
		}
		if gp == nil {
			return v("unknown", "Router monitoring is off, so there's no reading to place the dropout.")
		}
		return v("unknown", "Your router wasn't answering pings reliably before the dropout, so there's no reading to place it.")
	}
	if side == "" {
		side = "your router"
	}
	var lastOK *Probe
	for _, h := range isp {
		if answered(h) {
			lastOK = h
			continue
		}
		if lastOK == nil {
			return v("line", fmt.Sprintf("%s kept answering, but the ISP's first hop (hop %d, %s) answered %s pings. The pings stopped between your premises and that hop.", human.CapFirst(side), h.TTL, h.IP, got(h)))
		}
		return v("isp", fmt.Sprintf("ISP hops answered up to hop %d (%s), but hop %d (%s) answered %s pings. The pings stopped inside the ISP's network, after hop %d.", lastOK.TTL, lastOK.IP, h.TTL, h.IP, got(h), lastOK.TTL))
	}
	return v("isp", fmt.Sprintf("Your router and the ISP's hops up to hop %d (%s) kept answering, but none of the internet targets did. The pings stopped after hop %d. (A hop answering pings shows it's up, not that traffic was passing through it.)", lastOK.TTL, lastOK.IP, lastOK.TTL))
}

// ---- every minute ----

func (m *Monitor) flushMinute(next time.Time) {
	if m.Minute == 0 {
		return
	}
	mt := time.Unix(m.Minute, 0)
	hhmm := mt.Format("15:04")
	rec := logstore.Rec{K: "m", U: m.Minute, P: map[string]logstore.Stat{}, Down: min(60, int(math.Round(m.minDown))), Down6: min(60, int(math.Round(m.minDown6)))}
	logLine := func(name string, s logstore.Stat) {
		if s.Sent == 0 {
			return
		}
		m.Store.Detail(next, SummaryLine(hhmm, name, s))
	}
	// Internet: all IPv4 targets combined, leaving out seconds inside a dropout
	// (those are counted as downtime instead).
	var jits []float64
	for _, p := range m.Probes {
		if p.Kind == "target" && p.acc.jn > 0 {
			jits = append(jits, p.acc.jsum/float64(p.acc.jn))
		}
	}
	is := m.inetAcc.Stat("")
	is.Jit = human.Round1(human.Mean(jits))
	if m.inetAcc.sent > 0 || m.minDown > 0 {
		rec.I = &is
		line := ""
		if m.minDown > 0 {
			line = fmt.Sprintf(" (+%ds with no target answering)", rec.Down)
		}
		logLine("internet"+line, is)
	}
	if m.IPv6 {
		s6 := m.inet6Acc.Stat("")
		var j6 []float64
		for _, p := range m.Probes {
			if p.Kind == "target6" && p.acc.jn > 0 {
				j6 = append(j6, p.acc.jsum/float64(p.acc.jn))
			}
		}
		s6.Jit = human.Round1(human.Mean(j6))
		rec.I6 = &s6
		logLine("ipv6", s6)
	}
	for _, p := range m.Probes {
		if p.IP == nil || p.acc.sent == 0 {
			continue
		}
		label := p.Label
		if p.Kind == "hop" {
			label = fmt.Sprintf("hop %d", p.TTL)
			if p.Label != "" {
				label += " · " + p.Label
			}
		}
		s := p.acc.Stat(label)
		rec.P[p.Key] = s
		if p.Kind == "target" {
			m.Store.Log(next, SummaryLine(hhmm, p.name(), s))
		} else {
			logLine(p.name(), s)
		}
		p.acc = Acc{}
	}
	if m.DNSAcc.N > 0 {
		d := m.DNSAcc
		if d.OK > 0 {
			d.Ms = human.Round1(m.DNSMsSum / float64(d.OK))
		}
		rec.DNS = &d
	}
	if m.TCPAcc.N > 0 {
		c := m.TCPAcc
		if c.OK > 0 {
			c.Ms = human.Round1(m.TCPMsSum / float64(c.OK))
		}
		rec.TCP = &c
	}
	// Degraded: an internet quality rule (loss, latency or jitter) was active.
	why := m.Eng.QualityTitles()
	rec.Deg = why
	// A Wi-Fi disconnection still going counts up to the end of this minute,
	// and carries on into the next.
	carryOff := time.Time{}
	if off := m.WifiAcc.lastOff; !off.IsZero() {
		end := mt.Add(time.Minute)
		if off.Before(end) {
			m.WifiAcc.offSecs += int(end.Sub(off).Seconds())
		}
		carryOff = end
		if off.After(end) {
			carryOff = off
		}
	}
	if w := m.WifiAcc; w.N > 0 || w.offSecs > 0 {
		ws := &logstore.WifiStat{Name: w.Name, Min: w.Min, Off: min(60, w.offSecs)}
		if w.N > 0 {
			ws.Q = w.Sum / w.N
		}
		rec.Wifi = ws
	}
	m.WifiAcc = WifiAcc{lastOff: carryOff}
	m.Store.Data(next, rec)
	if why != "" && !m.Degraded {
		m.Degraded, m.degStart, m.degWhy = true, mt, why
		m.degID = m.newID("degraded", mt)
		m.Logf(next, "*** DEGRADED *** %s (%s)", hhmm, why)
		m.event(next, logstore.Rec{Type: "degraded_start", ID: m.degID, Start: mt.Unix(), Title: "Degraded connection", Detail: why})
	} else if why != "" {
		m.degWhy = why
	} else if why == "" && m.Degraded {
		m.Degraded = false
		d := mt.Sub(m.degStart)
		m.Logf(next, "DEGRADED END (lasted %s)", human.Dur(d))
		m.event(next, logstore.Rec{Type: "degraded", ID: m.degID, Start: m.degStart.Unix(), End: mt.Unix(), Dur: d.Seconds(), Title: "Degraded connection", Detail: m.degWhy})
	}
	m.inetAcc, m.inet6Acc = Acc{}, Acc{}
	m.minDown, m.minDown6 = 0, 0
	m.DNSAcc, m.TCPAcc = logstore.CheckStat{}, logstore.CheckStat{}
	m.DNSMsSum, m.TCPMsSum = 0, 0
	m.checkClock(next)
}

// checkClock asks the system (Windows Time, or the kernel's NTP state on
// Linux) whether the clock is synchronised. It never blocks.
func (m *Monitor) checkClock(t time.Time) {
	ok, why := platform.ClockStatus()
	m.clockWhy = why
	if ok == 0 && m.ClockOK != 0 {
		m.Logf(t, "WARNING the system clock isn't synchronised (%s), so timestamps may drift", why)
		m.Eng.Signal(t, config.WatchSystem, config.CondClock, false, true, "the system clock isn't synchronised ("+why+")")
		m.event(t, logstore.Rec{Type: "clock", Title: "Clock not synchronised", Detail: platform.ClockAdvice(why)})
	} else if ok == 1 && m.ClockOK == 0 {
		m.Logf(t, "Clock synchronised again")
	}
	m.ClockOK = ok
}

// maintenance runs every minute: gateway changes, compressing and cleanup.
func (m *Monitor) maintenance(t time.Time) {
	if n, err := m.Store.TakeWriteErr(); err != nil {
		platform.LogWarn(fmt.Sprintf("%d writes to the logs in %s failed in the last minute, so some evidence is missing: %v", n, m.Cfg.LogDir, err))
	}
	m.Mu.Lock()
	m.refreshGateway(t)
	day := t.Format(human.DayFormat)
	newDay := day != m.day
	m.day = day
	first := m.Cleanup.At.IsZero()
	runCleanup := newDay || first || t.Sub(m.Cleanup.At) >= 10*time.Minute
	m.Mu.Unlock()
	if newDay || first {
		m.Store.CompressOld(day)
	}
	if runCleanup {
		r := RunCleanupPass(m.Cfg, m.Store, t)
		m.Mu.Lock()
		if r.Warn != "" && r.Warn != m.Cleanup.Warn {
			m.Logf(t, "WARNING %s", r.Warn)
		}
		m.Eng.Signal(t, config.WatchSystem, config.CondDisk, r.LowSpace, false, "free disk space below DISK_MIN_FREE ("+m.Cfg.DiskMinFree.String()+")")
		m.Cleanup = r
		for _, line := range r.Log {
			m.Shared(t, "%s", line)
		}
		for _, line := range r.Other {
			m.Logf(t, "%s", line)
		}
		if len(r.Deleted) > 0 {
			m.event(t, logstore.Rec{Type: "cleanup", Title: "Old logs cleaned up", Detail: strings.Join(r.Log, "; ")})
		}
		m.Mu.Unlock()
	}
	m.checkNetwork(t)
	m.Mu.Lock()
	m.loadBaselineFile(t)
	if m.Coll == nil && m.Base == nil && m.Cfg.DynamicSetup && !m.collRetry.IsZero() && !t.Before(m.collRetry) {
		m.Coll = NewCollector(t, analyser.BaselineFor(m.Cfg))
		m.Logf(t, "BASELINE measuring the connection for %s (trying again)", human.Dur(m.Coll.dur))
	}
	m.Mu.Unlock()
	// Drop TCP samples older than the in-memory history.
	m.Mu.Lock()
	cut := t.Unix() - histLen
	i := 0
	for i < len(m.tcpHist) && m.tcpHist[i].t < cut {
		i++
	}
	m.tcpHist = m.tcpHist[i:]
	m.Mu.Unlock()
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
			down := m.Inet.Down
			m.Mu.RUnlock()
			if !down {
				m.runTrace("scheduled", nil)
			}
		}
	}
}

func (m *Monitor) runTrace(reason string, pd *pendingDrop) {
	if m.Pinger == nil { // only in tests
		if pd != nil {
			m.Mu.Lock()
			pd.traceDone = true
			if pd.ended {
				m.writeDropout(time.Now(), pd)
			}
			m.Mu.Unlock()
		}
		return
	}
	dst := m.Cfg.Targets[0].IP
	started := time.Now()
	if m.Pinger.Unprivileged() {
		m.Mu.Lock()
		if reason == "startup" {
			m.Logf(started, "NOTE traceroutes and hop monitoring need raw ICMP sockets, which this app doesn't have (it pings without special rights); targets and your router are still pinged")
		}
		if pd != nil {
			pd.traceDone = true
			if pd.ended {
				m.writeDropout(started, pd)
			}
		}
		m.Mu.Unlock()
		return
	}
	hops := m.Pinger.Traceroute(dst, m.Cfg.TraceMaxHops)
	t := time.Now()
	m.Mu.Lock()
	defer m.Mu.Unlock()
	traceText, summary := TraceEntry(reason, dst.String(), m.Cfg.TraceMaxHops, hops)
	m.Store.Log(started, traceText)
	if reason == "dropout" || reason == "restored" {
		m.Store.Hit(started, traceText)
	}
	rec := logstore.Rec{Type: "trace", ID: m.newID("trace", started), Reason: reason, Target: dst.String(), Hops: hops, Title: "Traceroute (" + reason + ")", Detail: summary}
	m.Store.Data(t, logstore.Rec{K: "e", U: started.Unix(), Type: rec.Type, ID: rec.ID, Reason: reason, Target: rec.Target, Hops: hops, Title: rec.Title, Detail: summary})
	rec.K, rec.U = "e", started.Unix()
	m.lastTrace = &rec
	if pd != nil {
		pd.hops, pd.traceDone = hops, true
		if pd.ended {
			m.writeDropout(t, pd)
		}
	}
	if (reason == "scheduled" || reason == "startup") && !m.Inet.Down {
		m.updateHops(t, hops)
		if len(hops) > 0 && hops[len(hops)-1].Reached {
			m.checkRoute(t, hops)
		}
	}
}

func (m *Monitor) checkRoute(t time.Time, hops []netprobe.Hop) {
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
			m.Logf(t, "ROUTE CHANGED: %s", d)
			m.event(t, logstore.Rec{Type: "route", Title: "Route changed", Detail: d, Hops: hops})
			m.Eng.Signal(t, config.WatchRoute, config.CondChanges, false, true, d)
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
	if m.Pinger == nil || m.Pinger.Unprivileged() || pub == nil || pub.To4() == nil {
		return
	}
	m.Mu.RLock()
	due := !m.Inet.Down && (ip != m.cgnatFor || (m.CGNAT == "" && time.Since(m.cgnatAt) > time.Hour))
	gw := m.GwIP
	m.Mu.RUnlock()
	if !due {
		return
	}
	hops := m.Pinger.Traceroute(pub, min(m.Cfg.TraceMaxHops, 8))
	state, detail := classifyCGNAT(pub, gw, hops)
	t := time.Now()
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.cgnatFor, m.cgnatAt = ip, t
	if state == m.CGNAT && detail == m.CGNATDetail {
		return
	}
	was := m.CGNAT
	m.CGNAT, m.CGNATDetail = state, detail
	switch state {
	case "yes":
		m.Logf(t, "CGNAT: %s", detail)
		m.event(t, logstore.Rec{Type: "cgnat", Title: "Public IP not on your equipment (CGNAT)", Detail: detail})
	case "no":
		m.Logf(t, "NO CGNAT: %s", detail)
	default:
		if was != "" {
			m.Logf(t, "CGNAT check: the trace to the public IP %s got no answer, so it can't tell", ip)
		}
	}
}

// classifyCGNAT reads a traceroute to the public IP: "no" when the public IP
// answered before any ISP (public or CGNAT) address, "yes" when an ISP address
// answered before it (or it never answered), "" when nothing past your own
// network answered.
func classifyCGNAT(pub, gw net.IP, hops []netprobe.Hop) (string, string) {
	var isp *netprobe.Hop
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
		if isp == nil && !netprobe.HomeAddr(ip) && !(gw != nil && ip.Equal(gw)) {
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
	Format   int      `json:"format"` // StateFormat (config/migrate.go)
	PublicIP string   `json:"public_ip"`
	Route    []string `json:"route"`
}

func (m *Monitor) statePath() string { return filepath.Join(m.Cfg.LogDir, ".state.json") }

func (m *Monitor) loadState() {
	b, err := os.ReadFile(m.statePath())
	if err != nil {
		return
	}
	var s savedState
	if json.Unmarshal(b, &s) == nil {
		m.PublicIP, m.routeSig = s.PublicIP, s.Route
	}
}

func (m *Monitor) saveState() {
	b, _ := json.Marshal(savedState{Format: config.StateFormat, PublicIP: m.PublicIP, Route: m.routeSig})
	tmp := m.statePath() + ".tmp"
	if os.WriteFile(tmp, b, 0o640) == nil {
		platform.ReplaceFile(tmp, m.statePath()) // removes tmp if it fails
	}
}

// ---- Windows extras: sleep, adapters and Wi-Fi ----

// Suspend is called when Windows says the computer is going to sleep.
func (m *Monitor) Suspend(t time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if !m.sleepAt.IsZero() {
		return
	}
	m.flushMinute(t)
	m.Minute = 0
	m.sleepAt = t
	m.Logf(t, "SYSTEM SLEEP (the computer is going to sleep, so monitoring pauses)")
	m.saveState()
}

// Resume is called when Windows says the computer has woken up.
func (m *Monitor) Resume(t time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.sleepAt.IsZero() {
		return
	}
	from := m.sleepAt
	m.sleepAt = time.Time{}
	d := t.Sub(from)
	m.Logf(t, "SYSTEM RESUMED (asleep for %s; not counted as up or down)", human.Dur(d))
	m.event(t, logstore.Rec{Type: "sleep", ID: m.newID("sleep", from), Start: from.Unix(), End: t.Unix(), Dur: human.Round1(d.Seconds()),
		Title: "Computer asleep", Detail: "Nothing was monitored while the computer slept, so this time isn't counted as up or down."})
	m.Minute = t.Unix() / 60 * 60
	m.afterPause(t, "")
}

// afterPause gets ready for the network to come back after a sleep or a
// freeze: half-counted misses are forgotten, and for up to a minute misses
// aren't counted until a target answers (Wi-Fi often needs a few seconds).
func (m *Monitor) afterPause(t time.Time, why string) {
	if why != "" {
		m.Logf(t, "WARNING %s; waiting for the network before counting missed pings", why)
	}
	m.graceUntil = t.Add(60 * time.Second)
	m.lastRound = t
	m.Eng.Reset()
	if m.Coll != nil {
		m.Coll = NewCollector(t.Add(60*time.Second), analyser.BaselineFor(m.Cfg)) // start again once the network is back
	}
	for _, g := range []*group{&m.Inet, &m.Inet6} {
		if !g.Down {
			g.consec = 0
		}
	}
	for _, p := range m.Probes {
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
	m.Mu.Lock()
	defer m.Mu.Unlock()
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
			m.Logf(t, "*** WIFI DISCONNECTED *** %s %s", ev.Adapter, paren(ev.Detail))
			m.WifiAcc.lastOff = t
		} else {
			m.Logf(t, "*** ADAPTER DOWN *** %s %s", ev.Adapter, paren(ev.Detail))
		}
		m.event(t, logstore.Rec{Type: ev.Kind + "_start", ID: ls.id, Start: t.Unix(), Title: title, Target: ev.Adapter, Detail: ev.Detail})
		m.Eng.Signal(t, config.WatchAdapter, config.CondGoesDown, true, false, strings.TrimSpace(ev.Adapter+" "+paren(ev.Detail)))
		return
	}
	if ls == nil {
		if ev.Kind == "wifi" && ev.Detail != "" {
			m.Logf(t, "WIFI CONNECTED %s %s", ev.Adapter, paren(ev.Detail))
		}
		return
	}
	ls.end = t
	delete(m.linkDown, key)
	d := t.Sub(ls.start)
	if ev.Kind == "wifi" {
		m.Logf(t, "WIFI CONNECTED %s %s (disconnected for %s)", ev.Adapter, paren(ev.Detail), human.Dur(d))
		if !m.WifiAcc.lastOff.IsZero() {
			m.WifiAcc.offSecs += int(t.Sub(m.WifiAcc.lastOff).Seconds())
			m.WifiAcc.lastOff = time.Time{}
		}
	} else {
		m.Logf(t, "ADAPTER UP %s (down for %s)", ev.Adapter, human.Dur(d))
	}
	m.event(t, logstore.Rec{Type: ev.Kind, ID: ls.id, Start: ls.start.Unix(), End: t.Unix(), Dur: human.Round1(d.Seconds()), Title: title, Target: ev.Adapter, Detail: ls.detail})
	if len(m.linkDown) == 0 {
		m.Eng.Signal(t, config.WatchAdapter, config.CondGoesDown, false, false, ev.Adapter+" connected again")
	}
}

// WifiSignal records the current Wi-Fi state, about every 10 seconds.
func (m *Monitor) WifiSignal(w WifiLive) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Wifi = w
	if w.Connected && w.Quality > 0 {
		a := &m.WifiAcc
		a.Name = w.Adapter
		a.Sum += w.Quality
		a.N++
		if a.Min == 0 || w.Quality < a.Min {
			a.Min = w.Quality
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

// SummaryLine is a minute's SUMMARY line for one probe.
func SummaryLine(hhmm, name string, s logstore.Stat) string {
	line := fmt.Sprintf("SUMMARY %s %s - sent %d, replies %d, lost %d (%.1f%%)", hhmm, name, s.Sent, s.Recv, s.Sent-s.Recv, s.Loss())
	if s.Recv > 0 {
		line += fmt.Sprintf(", rtt min/avg/max %s/%s/%s ms, jitter %s ms", human.Ms(s.Min), human.Ms(s.Avg), human.Ms(s.Max), human.Ms(s.Jit))
	}
	return line
}

// TraceEntry is a traceroute's TRACEROUTE entry in the shared log, and how it
// ended ("reached the target", "stopped after hop 3 (10.0.0.1)", "no hop answered").
func TraceEntry(reason, dst string, maxHops int, hops []netprobe.Hop) (string, string) {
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
		fmt.Fprintf(&b, "\n    %2d  %-15s  %s ms%s", h.TTL, h.IP, human.Ms(human.Round1(h.RTTms)), extra)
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

// WebLockedOut logs a web page lockout and raises EVENT_WEB_LOCKOUT.
func (m *Monitor) WebLockedOut(t time.Time, ip string, n int, d time.Duration) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	detail := fmt.Sprintf("%s got the web page's login wrong %d times, locked out for %s", ip, n, human.Dur(d))
	m.Logf(t, "WEB LOGIN LOCKED OUT %s", detail)
	platform.LogSignIn(platform.SignInLocked, "Web page: "+detail+".")
	m.Eng.Signal(t, config.WatchSystem, config.CondWebLockout, false, true, detail)
}

// WebSignIn logs a right login to the web page (once per address an hour:
// see signInLog), in the details log and the system's log.
func (m *Monitor) WebSignIn(t time.Time, ip, user string) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Logf(t, "WEB LOGIN %s signed in as %q", ip, user)
	platform.LogSignIn(platform.SignInOK, fmt.Sprintf("Web page: %s signed in as %q.", ip, user))
}

// WebSignInFailed logs a wrong login to the web page. The password is never
// logged, nor a wrong user name (people type passwords into it by mistake).
func (m *Monitor) WebSignInFailed(t time.Time, ip, why string) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Logf(t, "WEB LOGIN FAILED %s: %s", ip, why)
	platform.LogSignIn(platform.SignInFailed, fmt.Sprintf("Web page: a login from %s failed (%s).", ip, why))
}
