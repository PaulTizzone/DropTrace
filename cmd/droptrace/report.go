package main

import (
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A Report is everything the web page and the exports show for a time range,
// built from the .jsonl data files.

type Totals struct {
	Dropouts     int            `json:"dropouts"`
	DownSec      float64        `json:"down_sec"`
	LongestSec   float64        `json:"longest_sec"`
	UptimePct    float64        `json:"uptime_pct"`
	MonitoredSec float64        `json:"monitored_sec"`
	NoDataSec    float64        `json:"no_data_sec"`
	IPv6Dropouts int            `json:"ipv6_dropouts"`
	IPv6DownSec  float64        `json:"ipv6_down_sec"`
	Degraded     int            `json:"degraded"`
	DegradedMin  int            `json:"degraded_min"`
	DNSOutages   int            `json:"dns_outages"`
	TCPOutages   int            `json:"tcp_outages"`
	IPChanges    int            `json:"ip_changes"`
	RouteChanges int            `json:"route_changes"`
	TargetDowns  int            `json:"target_downs"`
	GatewayDowns int            `json:"gateway_downs"`
	AvgLatency   float64        `json:"avg_latency"`
	MinLatency   float64        `json:"min_latency"`
	MaxLatency   float64        `json:"max_latency"`
	P95Latency   float64        `json:"p95_latency"`
	AvgLoss      float64        `json:"avg_loss"`
	AvgJitter    float64        `json:"avg_jitter"`
	DNSAvgMs     float64        `json:"dns_avg_ms"`
	DNSFailPct   float64        `json:"dns_fail_pct"`
	TCPAvgMs     float64        `json:"tcp_avg_ms"`
	Verdicts     map[string]int `json:"verdicts"`
}

type DaySummary struct {
	Day          string  `json:"day"`
	Dropouts     int     `json:"dropouts"`
	DownSec      float64 `json:"down_sec"`
	UptimePct    float64 `json:"uptime_pct"`
	MonitoredSec float64 `json:"monitored_sec"`
	AvgLatency   float64 `json:"avg_latency"`
	Loss         float64 `json:"loss"`
	Jitter       float64 `json:"jitter"`
	DegradedMin  int     `json:"degraded_min"`
}

type Point struct {
	T       int64   `json:"t"`
	Lat     float64 `json:"lat"`
	LatMin  float64 `json:"lmin"`
	LatMax  float64 `json:"lmax"`
	Loss    float64 `json:"loss"`
	Jit     float64 `json:"jit"`
	Down    int     `json:"down"`
	Down6   int     `json:"down6,omitempty"`
	Lat6    float64 `json:"lat6,omitempty"`
	Loss6   float64 `json:"loss6,omitempty"`
	Deg     bool    `json:"deg,omitempty"`
	DNSMs   float64 `json:"dns,omitempty"`
	DNSFail float64 `json:"dnsf,omitempty"`
	TCPMs   float64 `json:"tcp,omitempty"`
	TCPFail float64 `json:"tcpf,omitempty"`
	Has     bool    `json:"has"`
}

type ProbePoint struct {
	T    int64   `json:"t"`
	Avg  float64 `json:"a"`
	Loss float64 `json:"l"`
	Has  bool    `json:"h"`
}

type ProbeInfo struct {
	Key  string  `json:"key"`
	Name string  `json:"name"`
	Kind string  `json:"kind"`
	TTL  int     `json:"ttl,omitempty"`
	Avg  float64 `json:"avg"`
	Loss float64 `json:"loss"`
	Jit  float64 `json:"jit"`
	Sent int     `json:"sent"`
}

type Gap struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Why   string `json:"why,omitempty"` // "asleep" when the computer was asleep
}

// LiveView supplies events that are still going on, which have no end record
// in the files yet: the running monitor itself (in the service), or the status
// file the service writes (in the tray app).
type LiveView interface {
	OpenEvents(now time.Time) []Rec
}

type Report struct {
	From          int64                   `json:"from"`
	To            int64                   `json:"to"`
	Generated     int64                   `json:"generated"`
	Host          string                  `json:"host"`
	Version       string                  `json:"version"`
	TZ            string                  `json:"tz"`
	Step          int64                   `json:"step"`
	Targets       []string                `json:"targets"`
	Totals        Totals                  `json:"totals"`
	Days          []DaySummary            `json:"days"`
	Series        []Point                 `json:"series"`
	Probes        []ProbeInfo             `json:"probes"`
	ProbeData     map[string][]ProbePoint `json:"probe_series"`
	Events        []Rec                   `json:"events"`
	Traces        []Rec                   `json:"traces"`
	SpeedTests    []*SpeedResult          `json:"speed_tests"` // oldest first
	Service       ServiceDetails          `json:"service"`
	ServiceHidden bool                    `json:"service_hidden,omitempty"` // left out: a web page with no login
	Method        ReportMethod            `json:"method"`
	Baseline      *Baseline               `json:"baseline,omitempty"`
	Gaps          []Gap                   `json:"gaps"`
	Thresholds    map[string]float64      `json:"thresholds"`
}

type bucket struct {
	sent, recv   int
	latSum       float64
	min, max     float64
	jitSum       float64
	jitN         int
	down, down6  int
	sent6, recv6 int
	lat6Sum      float64
	deg          bool
	dnsN, dnsOK  int
	dnsMs        float64
	tcpN, tcpOK  int
	tcpMs        float64
	has          bool
}

func (b *bucket) addStat(s *Stat) {
	if s == nil {
		return
	}
	b.has = true
	b.sent += s.Sent
	b.recv += s.Recv
	if s.Recv > 0 {
		b.latSum += s.Avg * float64(s.Recv)
		if b.min == 0 || s.Min < b.min {
			b.min = s.Min
		}
		if s.Max > b.max {
			b.max = s.Max
		}
		b.jitSum += s.Jit
		b.jitN++
	}
}

func chooseStep(span int64) int64 {
	steps := []int64{60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400}
	for _, s := range steps {
		if span/s <= 720 {
			return s
		}
	}
	return 86400
}

func buildReport(cfg *Config, store *Store, from, to time.Time, live LiveView) *Report {
	mins, events := store.ReadRecs(from, to, live != nil)
	f, t := from.Unix(), to.Unix()
	now := time.Now()
	if c := clockNow(); t > c.Unix() {
		t = c.Unix()
	}
	host, _ := os.Hostname()
	if cfg.Origin != nil {
		host = cfg.Origin.Host // the Viewer: the machine the logs came from
	}
	zone, _ := now.Zone()
	rep := &Report{From: from.Unix(), To: to.Unix(), Generated: now.Unix(), Host: host, Version: version, TZ: time.Local.String() + " (" + zone + ")",
		ProbeData: map[string][]ProbePoint{}, Thresholds: map[string]float64{"loss": cfg.DegLoss, "latency": cfg.DegLatency, "jitter": cfg.DegJitter}}
	if rep.TZ == "Local ("+zone+")" {
		rep.TZ = zone
	}
	for _, tg := range cfg.Targets {
		rep.Targets = append(rep.Targets, tg.Name())
	}
	rep.Totals.Verdicts = map[string]int{}
	rep.Service = cfg.Service
	rep.Baseline, _ = loadBaseline(cfg.LogDir)
	rep.Method = reportMethod(cfg, rep.Baseline, events)

	// Live, still-open events from the running monitor (they have no end record yet).
	if live != nil {
		open := live.OpenEvents(now)
		seen := map[string]bool{}
		for _, e := range events {
			seen[e.ID] = true
		}
		for _, e := range open {
			if e.ID != "" && !seen[e.ID] {
				events = append(events, e)
			} else if e.ID != "" {
				for i := range events {
					if events[i].ID == e.ID && events[i].End == 0 {
						events[i] = e
					}
				}
			}
		}
		sort.Slice(events, func(a, b int) bool { return evStart(events[a]) < evStart(events[b]) })
	}

	// ---- time series ----
	step := chooseStep(t - f)
	rep.Step = step
	start := f / step * step
	nb := int((t-start)/step) + 1
	if nb < 1 {
		nb = 1
	}
	buckets := make([]bucket, nb)
	type pacc struct {
		sent, recv int
		latSum     float64
		jitSum     float64
		jitN       int
	}
	probeB := map[string][]pacc{}
	probeTot := map[string]*pacc{}
	names := map[string]string{}
	var total bucket
	var lats []float64
	daily := map[string]*bucket{}
	dayMon := map[string]float64{}
	for _, r := range mins {
		i := int((r.U - start) / step)
		if i < 0 || i >= nb {
			continue
		}
		b := &buckets[i]
		day := time.Unix(r.U, 0).Format(dayFormat)
		db := daily[day]
		if db == nil {
			db = &bucket{}
			daily[day] = db
		}
		dayMon[day] += 60
		for _, x := range []*bucket{b, &total, db} {
			x.addStat(r.I)
			x.down += r.Down
			x.down6 += r.Down6
			x.has = true
			if r.Deg != "" {
				x.deg = true
			}
			if r.I6 != nil {
				x.sent6 += r.I6.Sent
				x.recv6 += r.I6.Recv
				x.lat6Sum += r.I6.Avg * float64(r.I6.Recv)
			}
			if r.DNS != nil {
				x.dnsN += r.DNS.N
				x.dnsOK += r.DNS.OK
				x.dnsMs += r.DNS.Ms * float64(r.DNS.OK)
			}
			if r.TCP != nil {
				x.tcpN += r.TCP.N
				x.tcpOK += r.TCP.OK
				x.tcpMs += r.TCP.Ms * float64(r.TCP.OK)
			}
		}
		if r.Deg != "" {
			rep.Totals.DegradedMin++
		}
		if r.I != nil && r.I.Recv > 0 {
			lats = append(lats, r.I.Avg)
		}
		for k, s := range r.P {
			if s.Name != "" {
				names[k] = s.Name
			}
			pb := probeB[k]
			if pb == nil {
				pb = make([]pacc, nb)
				probeB[k] = pb
			}
			pt := probeTot[k]
			if pt == nil {
				pt = &pacc{}
				probeTot[k] = pt
			}
			for _, a := range []*pacc{&pb[i], pt} {
				a.sent += s.Sent
				a.recv += s.Recv
				a.latSum += s.Avg * float64(s.Recv)
				if s.Recv > 1 {
					a.jitSum += s.Jit
					a.jitN++
				}
			}
		}
	}
	degByDay := map[string]int{}
	for _, r := range mins {
		if r.Deg != "" {
			degByDay[time.Unix(r.U, 0).Format(dayFormat)]++
		}
	}
	rep.Series = make([]Point, nb)
	for i := range buckets {
		b := &buckets[i]
		p := Point{T: start + int64(i)*step, Has: b.has, Down: b.down, Down6: b.down6, Deg: b.deg}
		if b.recv > 0 {
			p.Lat, p.LatMin, p.LatMax = round1(b.latSum/float64(b.recv)), b.min, b.max
		}
		if b.sent > 0 {
			p.Loss = round2(pct(b.sent-b.recv, b.sent))
		}
		if b.jitN > 0 {
			p.Jit = round1(b.jitSum / float64(b.jitN))
		}
		if b.recv6 > 0 {
			p.Lat6 = round1(b.lat6Sum / float64(b.recv6))
		}
		if b.sent6 > 0 {
			p.Loss6 = round2(pct(b.sent6-b.recv6, b.sent6))
		}
		if b.dnsOK > 0 {
			p.DNSMs = round1(b.dnsMs / float64(b.dnsOK))
		}
		if b.dnsN > 0 {
			p.DNSFail = round2(pct(b.dnsN-b.dnsOK, b.dnsN))
		}
		if b.tcpOK > 0 {
			p.TCPMs = round1(b.tcpMs / float64(b.tcpOK))
		}
		if b.tcpN > 0 {
			p.TCPFail = round2(pct(b.tcpN-b.tcpOK, b.tcpN))
		}
		rep.Series[i] = p
	}
	for k, pb := range probeB {
		pts := make([]ProbePoint, nb)
		for i, a := range pb {
			pts[i] = ProbePoint{T: start + int64(i)*step, Has: a.sent > 0}
			if a.recv > 0 {
				pts[i].Avg = round1(a.latSum / float64(a.recv))
			}
			if a.sent > 0 {
				pts[i].Loss = round2(pct(a.sent-a.recv, a.sent))
			}
		}
		rep.ProbeData[k] = pts
		pt := probeTot[k]
		info := ProbeInfo{Key: k, Name: names[k], Kind: probeKind(k), Sent: pt.sent}
		if pt.recv > 0 {
			info.Avg = round1(pt.latSum / float64(pt.recv))
		}
		if pt.sent > 0 {
			info.Loss = round2(pct(pt.sent-pt.recv, pt.sent))
		}
		if pt.jitN > 0 {
			info.Jit = round1(pt.jitSum / float64(pt.jitN))
		}
		if info.Kind == "hop" {
			info.TTL = hopTTL(k)
		}
		ip := probeIP(k)
		switch info.Kind {
		case "hop":
			info.Name = strings.Replace(info.Name, "hop ", "Hop ", 1) + " · " + ip
		case "gateway":
			info.Name = "Router " + ip
		default:
			if info.Name != "" {
				info.Name = info.Name + " · " + ip
			} else {
				info.Name = ip
			}
		}
		rep.Probes = append(rep.Probes, info)
	}
	kindOrder := map[string]int{"gateway": 0, "hop": 1, "target": 2, "target6": 3}
	sort.Slice(rep.Probes, func(a, b int) bool {
		pa, pb := rep.Probes[a], rep.Probes[b]
		if kindOrder[pa.Kind] != kindOrder[pb.Kind] {
			return kindOrder[pa.Kind] < kindOrder[pb.Kind]
		}
		if pa.TTL != pb.TTL {
			return pa.TTL < pb.TTL
		}
		return pa.Sent > pb.Sent
	})

	// ---- gaps: time with no data at all (monitor not running) ----
	prev := int64(0)
	for _, r := range mins {
		if prev != 0 && r.U-prev > 180 {
			g := Gap{Start: prev + 60, End: r.U}
			for _, e := range events {
				// The computer slept for most of this gap: say so, rather than
				// leaving it to look like the monitor was off.
				if e.Type == "sleep" && e.End > e.Start && overlap(e.Start, e.End, g.Start, g.End)*2 >= g.End-g.Start {
					g.Why = "asleep"
				}
			}
			rep.Gaps = append(rep.Gaps, g)
			rep.Totals.NoDataSec += float64(r.U - prev - 60)
		}
		prev = r.U
	}

	// ---- events and totals ----
	clip := func(e Rec) float64 {
		s, en := e.Start, e.End
		if en == 0 {
			en = now.Unix()
		}
		if s < f {
			s = f
		}
		if en > t {
			en = t
		}
		if en < s {
			return 0
		}
		return float64(en - s)
	}
	dayDown := map[string]float64{}
	dayDrops := map[string]int{}
	for _, e := range events {
		switch e.Type {
		case "trace":
			rep.Traces = append(rep.Traces, e)
			continue
		case "speedtest":
			if e.Speed != nil {
				rep.SpeedTests = append(rep.SpeedTests, e.Speed)
			}
			continue
		case "dropout":
			rep.Totals.Dropouts++
			d := clip(e)
			rep.Totals.DownSec += d
			if e.Dur > rep.Totals.LongestSec {
				rep.Totals.LongestSec = e.Dur
			}
			if e.End == 0 && float64(now.Unix()-e.Start) > rep.Totals.LongestSec {
				rep.Totals.LongestSec = float64(now.Unix() - e.Start)
			}
			layer := e.Layer
			if layer == "" {
				layer = "ongoing"
			}
			rep.Totals.Verdicts[layer]++
			day := time.Unix(e.Start, 0).Format(dayFormat)
			dayDown[day] += d
			dayDrops[day]++
		case "ipv6":
			rep.Totals.IPv6Dropouts++
			rep.Totals.IPv6DownSec += clip(e)
		case "degraded":
			rep.Totals.Degraded++
		case "dns", "dns_system":
			if e.Reason != "during-dropout" {
				rep.Totals.DNSOutages++
			}
		case "tcp":
			if e.Reason != "during-dropout" {
				rep.Totals.TCPOutages++
			}
		case "public_ip":
			rep.Totals.IPChanges++
		case "route":
			rep.Totals.RouteChanges++
		case "target":
			rep.Totals.TargetDowns++
		case "gateway":
			rep.Totals.GatewayDowns++
		}
		rep.Events = append(rep.Events, e)
	}
	if len(rep.Traces) > 200 {
		rep.Traces = rep.Traces[len(rep.Traces)-200:]
	}
	rep.Totals.MonitoredSec = float64(len(mins)) * 60
	if rep.Totals.MonitoredSec > 0 {
		up := rep.Totals.MonitoredSec - rep.Totals.DownSec
		if up < 0 {
			up = 0
		}
		rep.Totals.UptimePct = round3(up * 100 / rep.Totals.MonitoredSec)
	}
	if total.recv > 0 {
		rep.Totals.AvgLatency = round1(total.latSum / float64(total.recv))
		rep.Totals.MinLatency, rep.Totals.MaxLatency = total.min, total.max
	}
	if total.sent > 0 {
		rep.Totals.AvgLoss = round2(pct(total.sent-total.recv, total.sent))
	}
	if total.jitN > 0 {
		rep.Totals.AvgJitter = round1(total.jitSum / float64(total.jitN))
	}
	if len(lats) > 0 {
		sort.Float64s(lats)
		rep.Totals.P95Latency = lats[int(float64(len(lats)-1)*0.95)]
	}
	if total.dnsOK > 0 {
		rep.Totals.DNSAvgMs = round1(total.dnsMs / float64(total.dnsOK))
	}
	if total.dnsN > 0 {
		rep.Totals.DNSFailPct = round2(pct(total.dnsN-total.dnsOK, total.dnsN))
	}
	if total.tcpOK > 0 {
		rep.Totals.TCPAvgMs = round1(total.tcpMs / float64(total.tcpOK))
	}

	// ---- per day ----
	for _, day := range daysBetween(firstDay(store.dir, from), time.Unix(t, 0)) {
		db := daily[day]
		ds := DaySummary{Day: day, Dropouts: dayDrops[day], DownSec: dayDown[day], MonitoredSec: dayMon[day], DegradedMin: degByDay[day]}
		if db != nil {
			if db.recv > 0 {
				ds.AvgLatency = round1(db.latSum / float64(db.recv))
			}
			if db.sent > 0 {
				ds.Loss = round2(pct(db.sent-db.recv, db.sent))
			}
			if db.jitN > 0 {
				ds.Jitter = round1(db.jitSum / float64(db.jitN))
			}
		}
		if ds.MonitoredSec > 0 {
			up := ds.MonitoredSec - ds.DownSec
			if up < 0 {
				up = 0
			}
			ds.UptimePct = round3(up * 100 / ds.MonitoredSec)
		}
		rep.Days = append(rep.Days, ds)
	}
	return rep
}

func probeKind(key string) string {
	switch {
	case strings.HasPrefix(key, "t6:"):
		return "target6"
	case strings.HasPrefix(key, "t:"):
		return "target"
	case strings.HasPrefix(key, "g:"):
		return "gateway"
	case strings.HasPrefix(key, "h"):
		return "hop"
	}
	return "other"
}

func probeIP(key string) string {
	if i := strings.IndexByte(key, ':'); i >= 0 {
		return key[i+1:]
	}
	return key
}

func hopTTL(key string) int {
	n := 0
	for _, c := range key[1:] {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }
func round3(f float64) float64 { return float64(int64(f*1000+0.5)) / 1000 }

// openEvents lists events that have started but not ended, for the live view.
func (m *Monitor) openEvents(now time.Time) []Rec {
	var out []Rec
	for _, g := range []*group{&m.inet, &m.inet6} {
		if g.down {
			title := "Internet dropout"
			if g.evType == "ipv6" {
				title = "IPv6 dropout"
			}
			out = append(out, Rec{K: "e", Type: g.evType, ID: g.id, Start: g.start.Unix(), Title: title, Dur: round1(now.Sub(g.start).Seconds()), Detail: "still going"})
		}
	}
	if m.degraded {
		out = append(out, Rec{K: "e", Type: "degraded", ID: m.degID, Start: m.degStart.Unix(), Title: "Degraded connection", Detail: m.degWhy, Dur: round1(now.Sub(m.degStart).Seconds())})
	}
	for _, o := range []struct {
		o     *outage
		typ   string
		title string
	}{{&m.dnsOut, "dns", "DNS outage"}, {&m.dnsSysOut, "dns_system", "Your usual DNS server failing"}, {&m.tcpOut, "tcp", "TCP connections failing"}} {
		if o.o.down {
			out = append(out, Rec{K: "e", Type: o.typ, ID: o.o.id, Start: o.o.start.Unix(), Title: o.title, Dur: round1(now.Sub(o.o.start).Seconds()), Detail: "still going"})
		}
	}
	for _, l := range m.linkDown {
		title := "Network adapter down: " + l.name
		if l.kind == "wifi" {
			title = "Wi-Fi disconnected: " + l.name
		}
		out = append(out, Rec{K: "e", Type: l.kind, ID: l.id, Start: l.start.Unix(), Title: title, Target: l.name, Dur: round1(now.Sub(l.start).Seconds()), Detail: "still going"})
	}
	for _, p := range m.probes {
		if p.down {
			typ, title := "target", "Target unreachable: "+p.name()
			if p.kind == "gateway" {
				typ, title = "gateway", "Router stopped answering"
			}
			out = append(out, Rec{K: "e", Type: typ, ID: p.key + "-" + itoa64(p.downSince.Unix()), Start: p.downSince.Unix(), Title: title, Target: p.name(), Dur: round1(now.Sub(p.downSince).Seconds()), Detail: "still going"})
		}
	}
	return out
}

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

func overlap(a1, a2, b1, b2 int64) int64 {
	s, e := a1, a2
	if b1 > s {
		s = b1
	}
	if b2 < e {
		e = b2
	}
	if e < s {
		return 0
	}
	return e - s
}

// OpenEvents is the running monitor's view of what's still going on.
func (m *Monitor) OpenEvents(now time.Time) []Rec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.openEvents(now)
}
