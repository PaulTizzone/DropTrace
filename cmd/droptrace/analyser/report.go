// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

var LayerNames = map[string]string{
	"lan":     "Local network",
	"line":    "Router to ISP",
	"isp":     "Inside the ISP or beyond",
	"beyond":  "Past your network",
	"icmp":    "Pings only",
	"unknown": "Unknown",
}

// LayerHelp says what each place a dropout's pings stopped means: the PDF's
// note under "Where the pings stopped" and the AI export's guide.
var LayerHelp = []struct{ Key, Text string }{
	{"lan", "your router (or a device on your side before the ISP) stopped answering too, or this computer's Wi-Fi or adapter went down."},
	{"line", "your side kept answering but the ISP's first hop didn't."},
	{"isp", "your side and the ISP's first hops kept answering, but nothing further did."},
	{"beyond", "your side kept answering, but no ISP hop was answering pings beforehand, so it can't be narrowed down further."},
	{"icmp", "pings failed but TCP connections still worked."},
	{"unknown", "your router wasn't answering pings reliably beforehand, or router monitoring is off, so there's no reading to place it."},
}

// LayerNote is LayerHelp as one paragraph.
func LayerNote() string {
	var parts []string
	for _, l := range LayerHelp {
		parts = append(parts, LayerNames[l.Key]+": "+l.Text)
	}
	return strings.Join(parts, " ")
}

// PingNote goes under "Where the pings stopped" in the reports (the
// dashboard has its own copy, PING_NOTE in app.js): each probe's pings are
// separate packets, so random loss can make one hop look down.
const PingNote = "Each hop is pinged separately, and routers answer pings to themselves at low priority, so random packet loss can make one hop look down while traffic still passed it. Read this as where the pings stopped, with each incident's evidence."

// A Report is everything the web page and the exports show for a time range,
// built from what the analyser concludes from the raw logs (Records).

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
	TLSOutages   int            `json:"tls_outages"`
	MTUChanges   int            `json:"mtu_changes"`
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
	Recv int     `json:"recv"`
}

// Unread is a stretch of the log this version doesn't read: it's in
// another log format.
type Unread struct {
	From   int64  `json:"from"`
	To     int64  `json:"to"` // the last entry left out
	Format int    `json:"format"`
	By     string `json:"by"`             // what wrote it: "DropTrace v0.5.0-beta, app"
	Text   string `json:"text,omitempty"` // what to say about it (UnreadText)
}

// UnreadText says what was left out, and why, from what the log says.
func UnreadText(u Unread) string {
	when := "From " + time.Unix(u.From, 0).Format("2006-01-02 15:04") + " to " + time.Unix(u.To, 0).Format("2006-01-02 15:04")
	switch {
	case u.Format > config.LogFormat:
		return fmt.Sprintf("%s, the log was written by a newer DropTrace (%s, log format %d) and is left out: the newest DropTrace reads it.", when, u.By, u.Format)
	}
	return fmt.Sprintf("%s, the log is in log format %d (%s) and is left out: this version reads log format %d only.", when, u.Format, u.By, config.LogFormat)
}

type Gap struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Why   string `json:"why,omitempty"` // "asleep" when the computer was asleep; "unread" when the log is in another format
}

// LiveView supplies events that are still going on, which have no end record
// in the files yet: the running monitor itself (in the service), or the status
// file the service writes (in the tray app).
type LiveView interface {
	OpenEvents(now time.Time) []logstore.Rec
}

type Report struct {
	From          int64                   `json:"from"`
	To            int64                   `json:"to"`
	Generated     int64                   `json:"generated"`
	AsAt          int64                   `json:"as_at"`           // the end of what's known: now, or in the Viewer the end of its logs
	Host          string                  `json:"host"`            // the computers that recorded it, as text
	Hosts         []HostRun               `json:"hosts,omitempty"` // each computer, from when it took over
	Version       string                  `json:"version"`
	TZ            string                  `json:"tz"`
	Period        string                  `json:"period"` // from and to (or now, if sooner) in the logs' time zone, as the page states it
	Step          int64                   `json:"step"`
	Targets       []string                `json:"targets"`
	Totals        Totals                  `json:"totals"`
	Unit          string                  `json:"unit"` // what each bar is: hour, day, week or month (#129)
	Bars          []Bar                   `json:"bars"`
	Series        []Point                 `json:"series"`
	Probes        []ProbeInfo             `json:"probes"`
	ProbeData     map[string][]ProbePoint `json:"probe_series"`
	Events        []logstore.Rec          `json:"events"`
	Facts         []Fact                  `json:"facts"` // what was measured, with no verdicts (#44)
	FactsNote     string                  `json:"facts_note"`
	Patterns      []string                `json:"patterns,omitempty"` // when the dropouts happened, in numbers (#93)
	PatternsNote  string                  `json:"patterns_note"`
	Traces        []logstore.Rec          `json:"traces"`                 // the newest 200
	TracesTotal   int                     `json:"traces_total"`           // how many the period has
	SpeedTests    []*logstore.SpeedResult `json:"speed_tests"`            // oldest first
	SpeedMissed   []logstore.SpeedMissed  `json:"speed_missed,omitempty"` // scheduled tests that gave no result (#162)
	SpeedRanges   []SpeedRange            `json:"speed_ranges,omitempty"` // the tests in the busy hours and at other times
	SpeedNote     string                  `json:"speed_ranges_note,omitempty"`
	Service       config.ServiceDetails   `json:"service"`
	ServiceHidden bool                    `json:"service_hidden,omitempty"` // left out: a web page with no login
	Diagnostics   []DiagEntry             `json:"diagnostics"`              // the person's own entries from before the report's end, newest first (#100)
	// The marked entries' figures from either side (AddBeforeSince), and how
	// many more marked entries were left out (#138).
	BeforeSince     []BeforeSince      `json:"before_since,omitempty"`
	BeforeSinceMore int                `json:"before_since_more,omitempty"`
	Method          ReportMethod       `json:"method"`
	Baseline        *Baseline          `json:"baseline,omitempty"`       // the one in force as the period ends
	Baselines       []BaselineUse      `json:"baselines,omitempty"`      // each in force in the period, oldest first (#151)
	BaselineNotes   []string           `json:"baseline_notes,omitempty"` // when it changed, in words
	Gaps            []Gap              `json:"gaps"`
	Unread          []Unread           `json:"unread,omitempty"` // the log left out: it's in another format
	Thresholds      map[string]float64 `json:"thresholds"`

	// photo reads a Diagnostics entry's photo by its hash (#106), for the
	// PDF: read only when it's drawn.
	photo func(hash string) ([]byte, error)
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

func (b *bucket) addStat(s *logstore.Stat) {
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

func probeSeen(sent, recv int, latSum, jitSum float64, jitN int) ProbeSeen {
	s := ProbeSeen{Sent: sent}
	if recv > 0 {
		s.Avg = human.Round1(latSum / float64(recv))
	}
	if sent > 0 {
		s.Loss = human.Round2(human.Pct(sent-recv, sent))
	}
	if jitN > 0 {
		s.Jit = human.Round1(jitSum / float64(jitN))
	}
	return s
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

func BuildReport(cfg *config.Config, store *logstore.Store, from, to time.Time, live LiveView) *Report {
	mins, events, hosts, unread, drops := records(cfg, store.Dir, from, to, live != nil)
	f, t := from.Unix(), to.Unix()
	now := human.ClockNow() // in the Viewer, when its logs end: what was still going then is timed up to that
	t = min(t, now.Unix())
	// The computers the logs say recorded the period; without a DROPTRACE
	// line, the one the Viewer was told, or this one. In the Viewer the
	// version is the one that recorded the logs too, not the Viewer's.
	host, _ := os.Hostname()
	version := about.Version
	if o := cfg.Origin; o != nil {
		host = o.Host
		if o.Version != "" {
			version = o.Version
		}
	}
	if len(hosts) > 0 {
		host = HostsText(hosts)
	}
	zone, _ := now.Zone()
	for i := range unread {
		unread[i].Text = UnreadText(unread[i])
	}
	rep := &Report{From: from.Unix(), To: to.Unix(), Generated: time.Now().Unix(), AsAt: now.Unix(), Host: host, Hosts: hosts, Unread: unread, Version: version, TZ: time.Local.String() + " (" + zone + ")",
		ProbeData: map[string][]ProbePoint{}, Thresholds: map[string]float64{"loss": cfg.DegLoss, "latency": cfg.DegLatency, "jitter": cfg.DegJitter}}
	if rep.TZ == "Local ("+zone+")" {
		rep.TZ = zone
	}
	for _, tg := range cfg.Targets {
		rep.Targets = append(rep.Targets, tg.Name())
	}
	rep.Period = PeriodText(from, to, now)
	rep.Totals.Verdicts = map[string]int{}
	rep.Service = cfg.Service
	rep.Diagnostics = DiagForReport(LoadDiagnostics(cfg.LogDir), t)
	logDir := cfg.LogDir
	rep.photo = func(h string) ([]byte, error) { return ReadDiagPhoto(logDir, h) }
	if rep.Diagnostics == nil {
		rep.Diagnostics = []DiagEntry{}
	}
	if bl, _ := LoadBaseline(cfg.LogDir); bl != nil {
		rep.Baselines = bl.InForce(f, t)
		rep.Baseline = rep.Baselines[len(rep.Baselines)-1].Baseline
	}
	rep.Method = reportMethod(cfg, rep.Baselines, events)
	rep.Method.setDrops(drops)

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
		sort.Slice(events, func(a, b int) bool { return logstore.EvStart(events[a]) < logstore.EvStart(events[b]) })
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
	var busy, rest hourSplit // the busy hours and the rest, for the patterns
	var lats []float64
	useTot, useB := make([]map[string]*pacc, len(rep.Baselines)), make([]bucket, len(rep.Baselines))
	for i := range useTot {
		useTot[i] = map[string]*pacc{}
	}
	use := 0 // the baseline in force
	for _, r := range mins {
		i := int((r.U - start) / step)
		if i < 0 || i >= nb {
			continue
		}
		for use+1 < len(rep.Baselines) && r.U >= rep.Baselines[use+1].From {
			use++
		}
		if use < len(useB) {
			useB[use].addStat(r.I)
			if r.U < rep.Baselines[use].Baseline.Measured {
				rep.Baselines[use].Before++
			}
		}
		b := &buckets[i]
		hs := &rest
		if busyHour(time.Unix(r.U, 0).Hour()) {
			hs = &busy
		}
		hs.mon += 60
		hs.down += float64(r.Down)
		hs.b.addStat(r.I)
		for _, x := range []*bucket{b, &total} {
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
			into := []*pacc{&pb[i], pt}
			if use < len(useTot) {
				ut := useTot[use][k]
				if ut == nil {
					ut = &pacc{}
					useTot[use][k] = ut
				}
				into = append(into, ut)
			}
			for _, a := range into {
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
	for i := range rep.Baselines {
		seen := rep.Baselines[i].Seen
		for k, a := range useTot[i] {
			seen[k] = probeSeen(a.sent, a.recv, a.latSum, a.jitSum, a.jitN)
		}
		if b := &useB[i]; b.has {
			seen["internet"] = probeSeen(b.sent, b.recv, b.latSum, b.jitSum, b.jitN)
		}
	}
	rep.BaselineNotes = baselineNotes(rep.Baselines)
	rep.Series = make([]Point, nb)
	for i := range buckets {
		b := &buckets[i]
		p := Point{T: start + int64(i)*step, Has: b.has, Down: b.down, Down6: b.down6, Deg: b.deg}
		if b.recv > 0 {
			p.Lat, p.LatMin, p.LatMax = human.Round1(b.latSum/float64(b.recv)), b.min, b.max
		}
		if b.sent > 0 {
			p.Loss = human.Round2(human.Pct(b.sent-b.recv, b.sent))
		}
		if b.jitN > 0 {
			p.Jit = human.Round1(b.jitSum / float64(b.jitN))
		}
		if b.recv6 > 0 {
			p.Lat6 = human.Round1(b.lat6Sum / float64(b.recv6))
		}
		if b.sent6 > 0 {
			p.Loss6 = human.Round2(human.Pct(b.sent6-b.recv6, b.sent6))
		}
		if b.dnsOK > 0 {
			p.DNSMs = human.Round1(b.dnsMs / float64(b.dnsOK))
		}
		if b.dnsN > 0 {
			p.DNSFail = human.Round2(human.Pct(b.dnsN-b.dnsOK, b.dnsN))
		}
		if b.tcpOK > 0 {
			p.TCPMs = human.Round1(b.tcpMs / float64(b.tcpOK))
		}
		if b.tcpN > 0 {
			p.TCPFail = human.Round2(human.Pct(b.tcpN-b.tcpOK, b.tcpN))
		}
		rep.Series[i] = p
	}
	for k, pb := range probeB {
		pts := make([]ProbePoint, nb)
		for i, a := range pb {
			pts[i] = ProbePoint{T: start + int64(i)*step, Has: a.sent > 0}
			if a.recv > 0 {
				pts[i].Avg = human.Round1(a.latSum / float64(a.recv))
			}
			if a.sent > 0 {
				pts[i].Loss = human.Round2(human.Pct(a.sent-a.recv, a.sent))
			}
		}
		rep.ProbeData[k] = pts
		pt := probeTot[k]
		info := ProbeInfo{Key: k, Name: names[k], Kind: probeKind(k), Sent: pt.sent, Recv: pt.recv}
		if pt.recv > 0 {
			info.Avg = human.Round1(pt.latSum / float64(pt.recv))
		}
		if pt.sent > 0 {
			info.Loss = human.Round2(human.Pct(pt.sent-pt.recv, pt.sent))
		}
		if pt.jitN > 0 {
			info.Jit = human.Round1(pt.jitSum / float64(pt.jitN))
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
		case "lan":
			if info.Name != "" {
				info.Name = info.Name + " · " + ip
			} else {
				info.Name = "LAN " + ip
			}
		default:
			if info.Name != "" {
				info.Name = info.Name + " · " + ip
			} else {
				info.Name = ip
			}
		}
		rep.Probes = append(rep.Probes, info)
	}
	kindOrder := map[string]int{"gateway": 0, "lan": 1, "hop": 2, "target": 3, "target6": 4}
	order := map[string]int{} // the targets as they're listed in TARGETS, then any others the logs have
	for i, tg := range slices.Concat(cfg.Targets, cfg.Targets6) {
		order["t:"+tg.IP.String()] = i - len(cfg.Targets) - len(cfg.Targets6)
	}
	sort.Slice(rep.Probes, func(a, b int) bool {
		pa, pb := rep.Probes[a], rep.Probes[b]
		if kindOrder[pa.Kind] != kindOrder[pb.Kind] {
			return kindOrder[pa.Kind] < kindOrder[pb.Kind]
		}
		if pa.TTL != pb.TTL {
			return pa.TTL < pb.TTL
		}
		if pa.Sent != pb.Sent {
			return pa.Sent > pb.Sent
		}
		if order[pa.Key] != order[pb.Key] {
			return order[pa.Key] < order[pb.Key]
		}
		return pa.Key < pb.Key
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
			var left int64 // left out: the log there is in another format
			for _, u := range unread {
				left += overlap(u.From, u.To+1, g.Start, g.End)
			}
			if left*2 >= g.End-g.Start {
				g.Why = "unread"
			} else {
				rep.Totals.NoDataSec += float64(r.U - prev - 60)
			}
			rep.Gaps = append(rep.Gaps, g)
		}
		prev = r.U
	}

	// ---- events and totals ----
	clip := func(e logstore.Rec) float64 {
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
	markSpeedTests(events)
	for _, e := range events {
		switch e.Type {
		case "trace":
			rep.Traces = append(rep.Traces, e)
			continue
		case "speedtest":
			if e.Speed != nil {
				rep.SpeedTests = append(rep.SpeedTests, e.Speed)
			} else if e.Missed != nil {
				rep.SpeedMissed = append(rep.SpeedMissed, *e.Missed)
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
		case "ipv6":
			rep.Totals.IPv6Dropouts++
			rep.Totals.IPv6DownSec += clip(e)
		case "degraded":
			if !e.NotCounted {
				rep.Totals.Degraded++
			}
		case "dns", "dns_system":
			if e.Reason != "during-dropout" {
				rep.Totals.DNSOutages++
			}
		case "tcp":
			if e.Reason != "during-dropout" {
				rep.Totals.TCPOutages++
			}
		case "tls":
			if e.Reason != "during-dropout" {
				rep.Totals.TLSOutages++
			}
		case "mtu":
			rep.Totals.MTUChanges++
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
	rep.Facts, rep.FactsNote = facts(rep.Events), FactsNote
	rep.Patterns, rep.PatternsNote = patterns(busy, rest, rep.Events, now.Unix()), PatternsNote
	if rep.SpeedRanges = speedRanges(rep.SpeedTests); len(rep.SpeedRanges) > 0 {
		rep.SpeedNote = SpeedRangesNote
	}
	rep.TracesTotal = len(rep.Traces)
	if len(rep.Traces) > 200 {
		rep.Traces = rep.Traces[len(rep.Traces)-200:]
	}
	rep.Totals.MonitoredSec = float64(len(mins)) * 60
	if rep.Totals.MonitoredSec > 0 {
		up := rep.Totals.MonitoredSec - rep.Totals.DownSec
		if up < 0 {
			up = 0
		}
		rep.Totals.UptimePct = human.Round3(up * 100 / rep.Totals.MonitoredSec)
	}
	if total.recv > 0 {
		rep.Totals.AvgLatency = human.Round1(total.latSum / float64(total.recv))
		rep.Totals.MinLatency, rep.Totals.MaxLatency = total.min, total.max
	}
	if total.sent > 0 {
		rep.Totals.AvgLoss = human.Round2(human.Pct(total.sent-total.recv, total.sent))
	}
	if total.jitN > 0 {
		rep.Totals.AvgJitter = human.Round1(total.jitSum / float64(total.jitN))
	}
	if len(lats) > 0 {
		sort.Float64s(lats)
		rep.Totals.P95Latency = lats[int(float64(len(lats)-1)*0.95)]
	}
	if total.dnsOK > 0 {
		rep.Totals.DNSAvgMs = human.Round1(total.dnsMs / float64(total.dnsOK))
	}
	if total.dnsN > 0 {
		rep.Totals.DNSFailPct = human.Round2(human.Pct(total.dnsN-total.dnsOK, total.dnsN))
	}
	if total.tcpOK > 0 {
		rep.Totals.TCPAvgMs = human.Round1(total.tcpMs / float64(total.tcpOK))
	}

	// ---- by hour, day, week or month ----
	rep.Unit = periodUnit(from, time.Unix(t, 0))
	first := max(f, logstore.FirstDay(store.Dir, from).Unix())
	rep.Bars = newBars(rep.Unit, first, t)
	fillBars(rep.Bars, mins, events, f, t, now.Unix())
	return rep
}

// speedSlack is how long after a speed test what it set off can still end:
// rules that count repeats over a window, and an incident's quiet minute.
const speedSlack = 90

// markSpeedTests notes the incidents and degraded spells a DropTrace speed
// test ran during (#75): the test loads the line on purpose, so the latency it
// causes was measured, but isn't the line's fault. One made only of what
// happened during a test (no dropout in it) isn't counted.
func markSpeedTests(events []logstore.Rec) {
	var spans [][2]int64
	for _, e := range events {
		if e.Type == "speedtest" && e.Speed != nil {
			s, en := e.Speed.Span()
			spans = append(spans, [2]int64{s, en})
		}
	}
	if len(spans) == 0 {
		return
	}
	inTest := func(t int64) bool {
		for _, sp := range spans {
			if t >= sp[0] && t <= sp[1]+speedSlack {
				return true
			}
		}
		return false
	}
	for i := range events {
		e := &events[i]
		if e.Type != "incident" && e.Type != "degraded" {
			continue
		}
		start, end := logstore.EvStart(*e), e.End
		if end == 0 {
			end = start
		}
		k := -1
		for j, sp := range spans {
			if start <= sp[1] && end >= sp[0] {
				k = j
				break
			}
		}
		if k < 0 {
			continue
		}
		e.During = "a DropTrace speed test (" + time.Unix(spans[k][0], 0).Format("15:04:05") + " to " + time.Unix(spans[k][1], 0).Format("15:04:05") + ")"
		only := inTest(start) && inTest(end)
		if e.Type == "incident" {
			only = true
			for _, st := range e.Steps {
				if !st.End && !inTest(st.T) {
					only = false
				}
			}
			for _, d := range events {
				if d.Type == "dropout" && d.Start >= e.Start-10 && d.Start <= end {
					only = false // a dropout is one, speed test or not
				}
			}
		}
		e.NotCounted = only
	}
}

// DuringText is the note on what a speed test ran during.
func DuringText(e logstore.Rec) string {
	if e.During == "" {
		return ""
	}
	s := "Measured during " + e.During
	if e.NotCounted {
		s += ", which loads the line on purpose: not counted"
	}
	return s + "."
}

func probeKind(key string) string {
	switch {
	case strings.HasPrefix(key, "t6:"):
		return "target6"
	case strings.HasPrefix(key, "t:"):
		return "target"
	case strings.HasPrefix(key, "g:"):
		return "gateway"
	case strings.HasPrefix(key, "l:"):
		return "lan"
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

// HostsText names the computers that recorded a period: "office-pc", or
// "office-pc until 4 Dec 2026 09:12, then laptop".
func HostsText(hosts []HostRun) string {
	var b strings.Builder
	for i, h := range hosts {
		switch {
		case i == 0:
		case i == len(hosts)-1:
			b.WriteString(", then ")
		default:
			b.WriteString(", ")
		}
		b.WriteString(h.Host)
		if i < len(hosts)-1 {
			b.WriteString(" until " + time.Unix(hosts[i+1].From, 0).Format("2 Jan 2006 15:04"))
		}
	}
	return b.String()
}

// PeriodText states a period to the minute in the logs' time zone, ending at
// now if that's sooner: "Wed 9 Dec 2026 22:00 to Thu 10 Dec 2026 06:00 AEDT",
// with each end's zone when they differ (a daylight saving change between).
func PeriodText(from, to, now time.Time) string {
	if to.After(now) {
		to = now
	}
	const day = "Mon 2 Jan 2006 15:04"
	from, to = from.In(time.Local), to.In(time.Local)
	fz, _ := from.Zone()
	tz, _ := to.Zone()
	if fz != tz {
		return from.Format(day) + " " + fz + " to " + to.Format(day) + " " + tz
	}
	return from.Format(day) + " to " + to.Format(day) + " " + tz
}

// HostNames is just the computers' names, for a page footer.
func HostNames(rep *Report) string {
	if len(rep.Hosts) == 0 {
		return rep.Host
	}
	var names []string
	for _, h := range rep.Hosts {
		if !slices.Contains(names, h.Host) {
			names = append(names, h.Host)
		}
	}
	return strings.Join(names, ", ")
}
