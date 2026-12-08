package engine

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/trigger"
)

// The analyser, reading only the raw log, reaches what the engine concludes
// while it measures: the same events log, the same events and minutes, the
// same alerts. (Kept until the engine stops concluding, #31 step 3.)
func TestAnalyserMatchesEngine(t *testing.T) {
	m, gw, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Notify = &analyser.Notifier{}
	m.Pinger = nil
	m.Cfg.TCPChecks = nil // no TCP checks every 2s: the test writes them
	m.Eng = analyser.NewRulesEngine(m.Cfg, analyser.RulesOut{Line: m.Store.Events, Shown: m.shown, Incident: func(t time.Time, r logstore.Rec) {
		r.K, r.U = "e", t.Unix()
		m.Store.Data(t, r)
	}})
	// Labels as NewMonitor and updateHops give them.
	for _, p := range tgts {
		for _, c := range m.Cfg.Targets {
			if c.IP.Equal(p.IP) {
				p.Label = c.Label
			}
		}
	}
	gw.Label = "your router"
	m.Probes[1].Label = "shared range"

	t0 := time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	m.Mu.Lock()
	m.Started = t0
	m.Store.StartRaw(t0, logstore.SettingsLine(m.Cfg, false))
	m.event(t0, logstore.Rec{Type: "monitor", Title: "Monitor started", Detail: "version " + about.Version})
	m.Eng.Signal(t0, config.WatchSystem, config.CondMonitorStart, false, true, "monitor started (version "+about.Version+")")
	m.Minute = t0.Unix() / 60 * 60
	m.Mu.Unlock()

	// state says how each probe answers at second s.
	type reply struct {
		ok  bool
		rtt float64
	}
	var state func(s int, p *Probe) reply
	round := func(s int) {
		m.Mu.Lock()
		var res []PingResult
		for _, p := range m.Probes {
			if p.IP == nil {
				continue
			}
			r := state(s, p)
			fail := ""
			if !r.ok {
				fail = logstore.NoReply
			}
			res = append(res, PingResult{P: p, IP: p.IP, OK: r.ok, RTT: r.rtt, Fail: fail})
		}
		down := m.Inet.Down()
		m.ProcessRound(at(s), res)
		started := !down && m.Inet.Down()
		m.Mu.Unlock()
		if started {
			time.Sleep(20 * time.Millisecond) // the dropout's (stubbed) traceroute
		}
	}
	locked := func(fn func()) {
		m.Mu.Lock()
		defer m.Mu.Unlock()
		fn()
	}
	dns := func(s int, ok bool) {
		res := []CheckResult{{Label: "google.com via 1.1.1.1", Server: "1.1.1.1", OK: ok, Ms: 14.2}, {Label: "google.com via system", Server: "system", OK: ok, Ms: 9.1}}
		for i := range res {
			if !ok {
				res[i].Ms, res[i].Err = 0, "timed out"
			}
		}
		locked(func() { m.Store.Raw(at(s), checksLine("DNS", res)); m.processDNS(at(s), res) })
	}
	tcp := func(s int, ok, dropout bool) {
		res := []CheckResult{{Label: "1.1.1.1:443", OK: ok, Ms: 11.3}}
		if !ok {
			res[0].Ms, res[0].Err = 0, "timed out"
		}
		locked(func() {
			if dropout {
				m.Store.Raw(at(s), checksLine("TCP "+logstore.DuringDropout, res))
				m.tcpHist = append(m.tcpHist, tcpSample{t: at(s).Unix(), ok: ok})
				return
			}
			m.Store.Raw(at(s), checksLine("TCP", res))
			m.processTCP(at(s), res)
		})
	}
	publicIP := func(s int, ip string) {
		locked(func() { m.Store.Raw(at(s), logstore.PublicIPLine(ip, "")); m.processPublicIP(at(s), ip, nil) })
	}
	trace := func(s int, reason string, hops []netprobe.Hop) {
		locked(func() { m.traceDone(reason, net.ParseIP("8.8.8.8"), at(s), at(s), hops, nil) })
	}
	cgnat := func(s int, pub string, hops []netprobe.Hop) {
		text, _ := logstore.TraceLine("public IP", pub, 8, hops)
		m.Store.Raw(at(s), text)
		st, detail := classify(pub, hops)
		locked(func() { m.cgnatDone(at(s), pub, st, detail) })
	}
	route := func(h2 string) []netprobe.Hop {
		return []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2, IP: h2, RTTms: 5.2}, {TTL: 3, IP: "203.0.113.1", RTTms: 8.1}, {TTL: 4, IP: "8.8.8.8", RTTms: 12.3, Reached: true}}
	}

	normal := func(s int, p *Probe) reply {
		switch p.Kind {
		case "gateway":
			return reply{true, 0.4}
		case "hop":
			return reply{true, 5.2 + float64(p.TTL)}
		}
		return reply{true, 12.3 + float64(s%3)/10}
	}
	state = normal
	trace(0, "startup", route("100.64.1.1"))
	for s := 0; s < 3400; s++ {
		switch {
		case s >= 700 && s < 730: // one target on its own
			state = func(s int, p *Probe) reply {
				if p.IP.Equal(tgts[0].IP) {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 800 && s < 860: // past hop 2: inside the ISP
			state = func(s int, p *Probe) reply {
				if p.Kind == "target" || (p.Kind == "hop" && p.TTL == 3) {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 900 && s < 1000: // the router on its own
			state = func(s int, p *Probe) reply {
				if p.Kind == "gateway" {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 1100 && s < 1130, s >= 2000 && s < 2010, s >= 2150 && s < 2160, s >= 3300:
			state = func(int, *Probe) reply { return reply{} }
		case s >= 3200 && s < 3230: // only pings lost: TCP works
			state = func(s int, p *Probe) reply {
				if p.Kind == "target" {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 2400 && s < 2700: // slow
			state = func(s int, p *Probe) reply {
				if p.Kind == "target" {
					return reply{true, 900.5}
				}
				return normal(s, p)
			}
		case s >= 2800 && s < 2815: // the adapter goes down
			state = func(int, *Probe) reply { return reply{} }
		default:
			state = normal
		}
		switch s {
		case 30, 3290:
			dns(s, true)
		case 60, 3290 + 1:
			tcp(s, true, false)
		case 90:
			publicIP(s, "203.0.113.7")
		case 100:
			cgnat(s, "203.0.113.7", []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2, IP: "100.64.1.1", RTTms: 5.2}, {TTL: 3, IP: "203.0.113.7", RTTms: 7.0, Reached: true}})
		case 805, 830:
			dns(s, false)
			tcp(s, false, false)
		case 802, 804, 806:
			tcp(s, false, true)
		case 3202, 3204, 3206:
			tcp(s, true, true)
		case 870:
			dns(s, true)
			tcp(s, true, false)
		case 1200:
			m.Suspend(at(s))
		case 1800:
			m.Resume(at(s))
		case 2200:
			publicIP(s, "203.0.113.9")
		case 2300:
			trace(s, "scheduled", route("100.64.1.2"))
		case 2801:
			m.Link(at(s), LinkEvent{Adapter: "Ethernet", Kind: "adapter", Detail: "cable unplugged"})
		case 2810:
			m.Link(at(s), LinkEvent{Adapter: "Ethernet", Kind: "adapter", Up: true})
		case 2900:
			m.Link(at(s), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi"})
		case 2905:
			m.Link(at(s), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: true})
		case 3000, 3030, 3060:
			dns(s, false) // pings fine: a DNS outage of its own
		case 3090:
			dns(s, true)
		case 3100, 3130:
			tcp(s, false, false)
		case 3160:
			tcp(s, true, false)
		}
		if (s >= 1200 && s < 1800) || (s >= 2010 && s < 2150) {
			continue // asleep; then no rounds at all (a gap)
		}
		if s >= 1800 && s < 1820 {
			state = func(int, *Probe) reply { return reply{} } // Wi-Fi reconnecting after the sleep
		}
		round(s)
	}
	m.stop(at(3400))
	m.Store.Close()

	// The analyser, over the raw log the engine wrote.
	var lines []string
	var recs []logstore.Rec
	var notes []analyser.Note
	a := analyser.New(m.Cfg, nil, analyser.Out{
		Line: func(t time.Time, text string) {
			lines = append(lines, "["+t.Format("2006-01-02 15:04:05 -0700")+"] "+text)
		},
		Rec:  func(r logstore.Rec) { recs = append(recs, r) },
		Note: func(n analyser.Note) { notes = append(notes, n) },
	})
	f, err := os.Open(m.Cfg.LogDir + "/droptrace-2026-12-04.log")
	if err != nil {
		t.Fatal(err)
	}
	logstore.ReadRaw(f, func(e logstore.RawEntry) bool { a.Feed(e); return true })
	f.Close()

	evLog, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.events.log")
	want := strings.Split(strings.TrimRight(string(evLog), "\n"), "\n")
	if a, b := strings.Join(want, "\n"), strings.Join(lines, "\n"); a != b {
		t.Errorf("events log differs:\n%s", diff(want, lines))
	}

	var engRecs []logstore.Rec
	jf, _ := os.Open(m.Cfg.LogDir + "/droptrace-2026-12-04.jsonl")
	sc := bufio.NewScanner(jf)
	sc.Buffer(nil, 1<<22)
	for sc.Scan() {
		var r logstore.Rec
		json.Unmarshal(sc.Bytes(), &r)
		engRecs = append(engRecs, r)
	}
	jf.Close()
	// One difference is meant: when a hop's address changes (the route
	// changed), the engine dropped that minute's pings to the old address;
	// the analyser keeps them.
	engKeys := map[int64]map[string]bool{}
	for _, r := range engRecs {
		if r.K == "m" {
			engKeys[r.U] = map[string]bool{}
			for k := range r.P {
				engKeys[r.U][k] = true
			}
		}
	}
	kept := 0
	for _, r := range recs {
		for k := range r.P {
			if r.K == "m" && strings.HasPrefix(k, "h") && !engKeys[r.U][k] {
				delete(r.P, k)
				kept++
			}
		}
	}
	if kept != 1 {
		t.Errorf("the analyser should keep one minute's pings to a hop's old address, not %d", kept)
	}
	if e, g := canon(engRecs), canon(recs); strings.Join(e, "\n") != strings.Join(g, "\n") {
		t.Errorf("records differ:\n%s", diff(e, g))
	}
	var en, an []string
	for _, n := range m.notes {
		n.Seq = 0
		en = append(en, fmt.Sprintf("%+v", n))
	}
	for _, n := range notes {
		n.Seq = 0
		an = append(an, fmt.Sprintf("%+v", n))
	}
	if len(an) > len(en) {
		an = an[len(an)-len(en):] // the engine keeps the latest 50
	}
	if strings.Join(en, "\n") != strings.Join(an, "\n") {
		t.Errorf("alerts differ:\n%s", diff(en, an))
	}
	kinds := map[string]int{}
	for _, r := range recs {
		kinds[r.Type+"/"+r.Layer]++
	}
	t.Logf("%d events log lines, %d records: %v", len(lines), len(recs), kinds)
}

func classify(pub string, hops []netprobe.Hop) (string, string) {
	return trigger.ClassifyCGNAT(net.ParseIP(pub), net.ParseIP("192.168.1.1"), hops)
}

var engineID = regexp.MustCompile(`^((?:dropout|ipv6|degraded|dns|dns_system|tcp|trace|sleep|adapter|wifi)-\d+)-\d+$`)

// canon writes records for comparing: the engine's IDs without their
// per-run counter, Wi-Fi minutes without the adapter's name (the engine only
// knows it from the signal), and events without when they were written.
func canon(rs []logstore.Rec) []string {
	var out []string
	for _, r := range rs {
		r.ID = engineID.ReplaceAllString(r.ID, "$1")
		if r.Wifi != nil {
			w := *r.Wifi
			w.Name = ""
			r.Wifi = &w
		}
		if r.K == "e" {
			r.U = 0
		}
		b, _ := json.Marshal(r)
		out = append(out, string(b))
	}
	sort.Strings(out)
	return out
}

func diff(want, got []string) string {
	var b strings.Builder
	n := 0
	for i := 0; i < max(len(want), len(got)) && n < 12; i++ {
		var w, g string
		if i < len(want) {
			w = want[i]
		}
		if i < len(got) {
			g = got[i]
		}
		if w != g {
			fmt.Fprintf(&b, "engine:   %s\nanalyser: %s\n", w, g)
			n++
		}
	}
	fmt.Fprintf(&b, "(%d and %d in all)", len(want), len(got))
	return b.String()
}
