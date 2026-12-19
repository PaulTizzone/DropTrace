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

// fakeAnalyser has a router, two ISP hops and two targets; the tests write
// their reply history themselves.
func fakeAnalyser(t *testing.T) (*Analyser, *probe, []*probe, []*probe) {
	t.Helper()
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	a := New(cfg, nil, Out{})
	gw := &probe{key: "g:192.168.1.1", kind: "gateway", ip: net.ParseIP("192.168.1.1")}
	h2 := &probe{key: "h2:100.64.1.1", kind: "hop", ttl: 2, ip: net.ParseIP("100.64.1.1")}
	h3 := &probe{key: "h3:203.0.113.1", kind: "hop", ttl: 3, ip: net.ParseIP("203.0.113.1")}
	t1 := &probe{key: "t:8.8.8.8", kind: "target", ip: net.ParseIP("8.8.8.8")}
	t2 := &probe{key: "t:1.1.1.1", kind: "target", ip: net.ParseIP("1.1.1.1")}
	a.order = []*probe{gw, h2, h3, t1, t2}
	a.gwIP = gw.ip
	return a, gw, []*probe{h2, h3}, []*probe{t1, t2}
}

func fill(p *probe, from, to int64, ok bool) {
	for s := from; s < to; s++ {
		p.record(s, ok)
	}
}

const vBase = int64(1_800_000_000)

var vStart, vEnd = vBase + 600, vBase + 660

func (a *Analyser) dropoutVerdict(start, end int64) verdict {
	return a.verdict("dropout", time.Unix(start, 0), time.Unix(end, 0))
}

func TestVerdicts(t *testing.T) {
	setup := func(gwOK, h2OK, h3OK bool) verdict {
		a, gw, hops, tgts := fakeAnalyser(t)
		for _, p := range a.order {
			fill(p, vBase, vStart, true)
		}
		fill(gw, vStart, vEnd, gwOK)
		fill(hops[0], vStart, vEnd, h2OK)
		fill(hops[1], vStart, vEnd, h3OK)
		for _, p := range tgts {
			fill(p, vStart, vEnd, false)
		}
		return a.dropoutVerdict(vStart, vEnd)
	}
	if v := setup(false, false, false); v.Layer != "lan" {
		t.Errorf("router down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(true, false, false); v.Layer != "line" {
		t.Errorf("first ISP hop down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(true, true, false); v.Layer != "isp" || !strings.Contains(v.Text, "hop 3") {
		t.Errorf("hop 3 down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(true, true, true); v.Layer != "isp" {
		t.Errorf("all hops up: got %s (%s)", v.Layer, v.Text)
	}
}

func TestVerdictIgnoresHopsThatNeverAnswer(t *testing.T) {
	a, gw, hops, tgts := fakeAnalyser(t)
	fill(gw, vBase, vEnd, true)
	fill(hops[0], vBase, vEnd, false) // an ISP router that ignores pings
	fill(hops[1], vBase, vEnd, true)
	for _, p := range tgts {
		fill(p, vBase, vStart, true)
		fill(p, vStart, vEnd, false)
	}
	if v := a.dropoutVerdict(vStart, vEnd); v.Layer != "isp" {
		t.Errorf("silent hop should be ignored: got %s (%s)", v.Layer, v.Text)
	}
}

// A Wi-Fi drop during a dropout is a local fault, whatever the router did.
func TestVerdictWifiDrop(t *testing.T) {
	a, gw, _, tgts := fakeAnalyser(t)
	fill(gw, vBase, vEnd, true)
	for _, p := range tgts {
		fill(p, vBase, vStart, true)
	}
	a.link(time.Unix(vStart+2, 0), "wifi", "Wi-Fi", false, "")
	a.link(time.Unix(vEnd-5, 0), "wifi", "Wi-Fi", true, "")
	if v := a.dropoutVerdict(vStart, vEnd); v.Layer != "lan" || !strings.Contains(v.Text, "Wi-Fi") {
		t.Errorf("got %s (%s)", v.Layer, v.Text)
	}
	if v := a.dropoutVerdict(vEnd+3600, vEnd+3660); strings.Contains(v.Text, "Wi-Fi") {
		t.Errorf("an old Wi-Fi drop shouldn't explain a later dropout: %s", v.Text)
	}
}

// #103: a link drop too brief for the 3-second look counts like the adapter
// going down. #102, #104: the traffic before, and the adapter's errors and
// address changes, are shown beside it and don't change the verdict.
func TestVerdictAdapterHealth(t *testing.T) {
	a, gw, hops, tgts := fakeAnalyser(t)
	for _, p := range a.order {
		fill(p, vBase, vStart, true)
	}
	fill(gw, vStart, vEnd, true)
	for _, p := range hops {
		fill(p, vStart, vEnd, true)
	}
	for _, p := range tgts {
		fill(p, vStart, vEnd, false)
	}
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	a.trafficLine(at(vStart-20), logstore.Traffic{Adapter: "eth0", In: 9, Out: 9})
	a.trafficLine(at(vStart-4), logstore.Traffic{Adapter: "eth0", In: 1.2, Out: 18.4, PeakIn: 3.1, PeakOut: 41})
	a.adapterHealth(at(vStart-30), logstore.AdapterHealth{Adapter: "eth0", What: "errors", Secs: 60, Receive: 12, CRC: 3, Send: 0})
	a.adapterHealth(at(vStart-3000), logstore.AdapterHealth{Adapter: "eth0", What: "errors", Secs: 60, Receive: 99, CRC: -1})
	a.address(at(vStart+30), logstore.Address{Adapter: "eth0", IPv6: true, Now: []string{"2001:db8:2::/64"}, Was: []string{"2001:db8:1::/64"}, Changed: true})
	v := a.dropoutVerdict(vStart, vEnd)
	if v.Layer != "isp" {
		t.Errorf("errors and an address change changed the verdict: %s (%s)", v.Layer, v.Text)
	}
	for _, want := range []string{"eth0 traffic in the 10s before: in 1.20 out 18.40 Mbps, busiest second in 3.10 out 41.00",
		"eth0 counted 12 receive (3 CRC) and 0 send errors in the 1m",
		"eth0 IPv6 prefix changed to 2001:db8:2::/64 (was 2001:db8:1::/64)"} {
		if !strings.Contains(v.Evidence, want) {
			t.Errorf("evidence lacks %q: %s", want, v.Evidence)
		}
	}
	if strings.Contains(v.Evidence, "99 receive") || strings.Contains(v.Evidence, "in 9.00") {
		t.Errorf("evidence from long before: %s", v.Evidence)
	}
	a.adapterHealth(at(vStart+10), logstore.AdapterHealth{Adapter: "eth0", What: "dropped", Drops: 2})
	if v := a.dropoutVerdict(vStart, vEnd); v.Layer != "lan" || !strings.Contains(v.Text, "eth0's link dropped 2 times between 3-second checks") {
		t.Errorf("short drop: %s (%s)", v.Layer, v.Text)
	}
}

func TestVerdictPingsOnly(t *testing.T) {
	a, _, _, _ := fakeAnalyser(t)
	a.tcpHist = []tcpSample{{t: vBase + 610, ok: true}, {t: vBase + 612, ok: true}, {t: vBase + 614, ok: false}}
	v := a.dropoutVerdict(vStart, vEnd)
	if v.Layer != "icmp" {
		t.Errorf("most TCP checks working during the dropout should give icmp, got %s", v.Layer)
	}
	if !strings.Contains(v.Evidence, "TCP 2/3 worked") {
		t.Errorf("evidence = %q", v.Evidence)
	}
	// One success isn't enough, nor is a minority.
	a.tcpHist = []tcpSample{{t: vBase + 610, ok: true}}
	if v := a.dropoutVerdict(vStart, vEnd); v.Layer == "icmp" {
		t.Error("a single TCP success shouldn't give icmp")
	}
	a.tcpHist = []tcpSample{{t: vBase + 610, ok: true}, {t: vBase + 612, ok: false}, {t: vBase + 614, ok: false}}
	if v := a.dropoutVerdict(vStart, vEnd); v.Layer == "icmp" {
		t.Error("TCP mostly failing shouldn't give icmp")
	}
}

// Double NAT: the ISP's modem (a private address past your router) keeps
// answering when the line drops. That's the line, not inside the ISP.
func TestVerdictDoubleNAT(t *testing.T) {
	setup := func(modemOK, ispOK bool) verdict {
		a, gw, _, tgts := fakeAnalyser(t)
		modem := &probe{key: "h2:192.168.0.1", kind: "hop", ttl: 2, ip: net.ParseIP("192.168.0.1")}
		isp := &probe{key: "h3:100.64.1.1", kind: "hop", ttl: 3, ip: net.ParseIP("100.64.1.1")}
		a.order = []*probe{gw, modem, isp, tgts[0], tgts[1]}
		for _, p := range a.order {
			fill(p, vBase, vStart, true)
		}
		fill(gw, vStart, vEnd, true)
		fill(modem, vStart, vEnd, modemOK)
		fill(isp, vStart, vEnd, ispOK)
		for _, p := range tgts {
			fill(p, vStart, vEnd, false)
		}
		return a.dropoutVerdict(vStart, vEnd)
	}
	if v := setup(true, false); v.Layer != "line" || !strings.Contains(v.Text, "192.168.0.1") {
		t.Errorf("modem up, ISP hop down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(false, false); v.Layer != "lan" {
		t.Errorf("modem down: got %s (%s)", v.Layer, v.Text)
	}
	v := setup(true, false)
	if !strings.Contains(v.Evidence, "router 192.168.1.1 60/60") || !strings.Contains(v.Evidence, "hop 3 100.64.1.1 0/60") {
		t.Errorf("evidence = %q", v.Evidence)
	}
}

// A private hop after the ISP's first public or CGNAT-range hop is one of the
// ISP's own routers: it going quiet is inside the ISP, not your network.
func TestVerdictPrivateHopInsideISP(t *testing.T) {
	a, gw, _, tgts := fakeAnalyser(t)
	isp := &probe{key: "h2:100.64.1.1", kind: "hop", ttl: 2, ip: net.ParseIP("100.64.1.1")}
	core := &probe{key: "h3:10.20.0.1", kind: "hop", ttl: 3, ip: net.ParseIP("10.20.0.1")}
	a.order = []*probe{gw, isp, core, tgts[0], tgts[1]}
	for _, p := range a.order {
		fill(p, vBase, vStart, true)
	}
	fill(gw, vStart, vEnd, true)
	fill(isp, vStart, vEnd, true)
	fill(core, vStart, vEnd, false)
	for _, p := range tgts {
		fill(p, vStart, vEnd, false)
	}
	v := a.dropoutVerdict(vStart, vEnd)
	if v.Layer != "isp" || !strings.Contains(v.Text, "10.20.0.1") {
		t.Errorf("private hop past the ISP's first hop: got %s (%s)", v.Layer, v.Text)
	}
	for _, w := range []string{"most likely", "usually", "probably"} {
		if strings.Contains(v.Text, w) {
			t.Errorf("verdict text guesses (%q): %s", w, v.Text)
		}
	}
}

// With no ISP hop answering beforehand, a dropout with your side still up
// can't be split between the line and the ISP: Past your network.
func TestVerdictPastYourNetwork(t *testing.T) {
	a, gw, _, tgts := fakeAnalyser(t)
	a.order = []*probe{gw, tgts[0], tgts[1]}
	fill(gw, vBase, vEnd, true)
	for _, p := range tgts {
		fill(p, vBase, vStart, true)
		fill(p, vStart, vEnd, false)
	}
	if v := a.dropoutVerdict(vStart, vEnd); v.Layer != "beyond" || LayerNames[v.Layer] != "Past your network" {
		t.Errorf("no ISP hops watched: got %s (%s)", v.Layer, v.Text)
	}
}

// With PING_EVERY under a second, a second only counts as answered if every
// ping in it was; over a second, empty seconds don't count either way.
func TestRecordSubSecond(t *testing.T) {
	p := &probe{}
	p.record(100, true)
	p.record(100, false)
	p.record(101, false)
	p.record(101, true)
	p.record(102, true)
	p.record(102, true)
	if r, n := p.rate(100, 103); n != 3 || r < 0.33 || r > 0.34 {
		t.Errorf("rate = %v over %d seconds, want 1/3 over 3", r, n)
	}
	q := &probe{}
	q.record(200, true)
	q.record(202, false)
	if r, n := q.rate(200, 204); n != 2 || r != 0.5 {
		t.Errorf("rate = %v over %d, want 0.5 over 2 (gaps between pings don't count)", r, n)
	}
}

// A hop whose address changes (load-balanced routers) keeps its history.
func TestHopKeepsHistoryWhenAddressChanges(t *testing.T) {
	a, _, hops, _ := fakeAnalyser(t)
	h2 := hops[0]
	t0 := vBase
	fill(h2, t0-100, t0, true)
	a.readdress(h2, net.ParseIP("203.0.113.5"))
	if _, n := h2.tally(t0-100, t0); n != 100 || h2.ip.String() != "203.0.113.5" || h2.key != "h2:203.0.113.5" {
		t.Errorf("after the change: %d samples, ip %s, key %s", n, h2.ip, h2.key)
	}
}

// Every target has to miss DROP_AFTER pings in a row for a dropout; one
// target failing on its own is that target down.
func TestDropoutNeedsAllTargets(t *testing.T) {
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var recs []logstore.Rec
	a := New(cfg, nil, Out{Rec: func(r logstore.Rec) { recs = append(recs, r) }})
	now := time.Unix(vBase, 0)
	round := func(i int, okA, okB bool) {
		r := func(ip string, ok bool) logstore.Reply {
			if ok {
				return logstore.Reply{IP: ip, RTT: 5}
			}
			return logstore.Reply{IP: ip, Fail: logstore.NoReply}
		}
		a.ping(now.Add(time.Duration(i)*time.Second), []logstore.Reply{r("8.8.8.8", okA), r("1.1.1.1", okB)})
	}
	a.start(now, "test")
	for i := range 10 {
		round(i, false, true)
	}
	if a.inet.Down() || a.DropoutsTotal != 0 {
		t.Fatal("a dropout was declared while one target still answered")
	}
	if p := a.probes["t:8.8.8.8"]; p == nil || !p.st.Down() {
		t.Error("the failing target should be marked down")
	}
	for i := 10; i < 13; i++ {
		round(i, false, false)
	}
	if !a.inet.Down() {
		t.Fatal("no dropout after every target failed")
	}
	round(13, true, true)
	if a.inet.Down() || a.DropoutsTotal != 1 {
		t.Fatal("the dropout didn't end")
	}
	found := false
	for _, e := range recs {
		if e.Type == "dropout" && e.Dur == 3 {
			found = true
		}
	}
	if !found {
		t.Errorf("no dropout record lasting 3 s: %+v", recs)
	}
}

// A deciding hop that answered some pings, or one further along that kept
// answering, is flagged in the text (the evidence stays numbers): random loss can make a hop look down.
func TestVerdictLossFlags(t *testing.T) {
	a, gw, hops, tgts := fakeAnalyser(t)
	for _, p := range a.order {
		fill(p, vBase, vStart, true)
	}
	fill(gw, vStart, vEnd, true)
	for s := vStart; s < vEnd; s++ {
		hops[0].record(s, (s-vStart)%4 == 0) // hop 2: a quarter answered
	}
	fill(hops[1], vStart, vEnd, true) // hop 3 kept answering
	for _, p := range tgts {
		fill(p, vStart, vEnd, false)
	}
	v := a.dropoutVerdict(vStart, vEnd)
	if v.Layer != "line" || !strings.Contains(v.Text, "appear to have stopped") {
		t.Fatalf("got %s (%s)", v.Layer, v.Text)
	}
	if !strings.Contains(v.Text, "Hop 2 answered some of its pings, so this could be packet loss") ||
		!strings.Contains(v.Text, "Hop 3, further along, kept answering") {
		t.Errorf("text missing the loss flags: %s", v.Text)
	}
	if strings.Contains(v.Evidence, "could be") || !strings.Contains(v.Evidence, "internet targets 0/120") {
		t.Errorf("evidence should be the numbers only: %s", v.Evidence)
	}

	// A clean break (no replies, nothing further answering) has no flag.
	a, gw, hops, tgts = fakeAnalyser(t)
	for _, p := range a.order {
		fill(p, vBase, vStart, true)
	}
	fill(gw, vStart, vEnd, true)
	fill(hops[0], vStart, vEnd, false)
	fill(hops[1], vStart, vEnd, false)
	for _, p := range tgts {
		fill(p, vStart, vEnd, false)
	}
	if v := a.dropoutVerdict(vStart, vEnd); strings.Contains(v.Text, "could be") {
		t.Errorf("clean break flagged: %s", v.Text)
	}
}

// A restart keeps the probes' reply history (#71): a dropout soon after one
// is placed with the replies from before it, and the router doesn't read as
// "not answering reliably" when it was.
func TestVerdictAfterRestart(t *testing.T) {
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var recs []logstore.Rec
	a := New(cfg, nil, Out{Rec: func(r logstore.Rec) { recs = append(recs, r) }})
	at := func(i int) time.Time { return time.Unix(vBase+int64(i), 0) }
	round := func(i int, targets bool) {
		r := func(probe, ip string, ok bool) logstore.Reply {
			if ok {
				return logstore.Reply{Probe: probe, IP: ip, RTT: 5}
			}
			return logstore.Reply{Probe: probe, IP: ip, Fail: logstore.NoReply}
		}
		a.ping(at(i), []logstore.Reply{r("", "8.8.8.8", targets), r("", "1.1.1.1", targets), r("router", "192.168.1.1", true)})
	}
	a.start(at(0), "test")
	for i := 0; i < 420; i++ {
		round(i, true)
	}
	a.stop(at(420), "7m")
	a.start(at(425), "test")
	for i := 425; i < 436; i++ {
		round(i, true)
	}
	for i := 436; i < 466; i++ {
		round(i, false)
	}
	round(466, true)
	var d *logstore.Rec
	for i := range recs {
		if recs[i].Type == "dropout" {
			d = &recs[i]
		}
	}
	if d == nil {
		t.Fatal("no dropout record")
	}
	if d.Layer != "beyond" || strings.Contains(d.Evidence, "reliably") || !strings.Contains(d.Verdict, "No ISP hop was being pinged") {
		t.Errorf("after a restart: layer %q, verdict %q, evidence %q", d.Layer, d.Verdict, d.Evidence)
	}
}

// Too few pings before a dropout is said as that, not as a probe that wasn't
// answering (#71).
func TestVerdictTooFewPings(t *testing.T) {
	a, gw, _, tgts := fakeAnalyser(t)
	a.order = []*probe{gw, tgts[0], tgts[1]}
	fill(gw, vStart-11, vEnd, true)
	for _, p := range tgts {
		fill(p, vStart-11, vStart, true)
		fill(p, vStart, vEnd, false)
	}
	v := a.dropoutVerdict(vStart, vEnd)
	if v.Layer != "unknown" || !strings.Contains(v.Text, "pinged only 11 times") || strings.Contains(v.Text, "wasn't answering") {
		t.Errorf("too few pings: got %s (%s)", v.Layer, v.Text)
	}
	if !strings.Contains(v.Evidence, "router 192.168.1.1 60/60 (pinged 11 times in the 10 minutes before: too few to judge)") {
		t.Errorf("evidence: %s", v.Evidence)
	}
}

// A TCP outage ends at the first TCP check that works, the checks every 2 s
// during a dropout included, not at the next usual check (#74).
func TestTCPOutageEndsAtFirstWorkingCheck(t *testing.T) {
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var recs []logstore.Rec
	ruleEnd := int64(-1)
	a := New(cfg, nil, Out{Rec: func(r logstore.Rec) { recs = append(recs, r) }, Line: func(t time.Time, l string) {
		if strings.HasPrefix(l, "EVENT END medium TCP failing") && ruleEnd < 0 {
			ruleEnd = t.Unix() - vBase
		}
	}})
	at := func(i int) time.Time { return time.Unix(vBase+int64(i), 0) }
	fail := []logstore.Check{{Label: "1.1.1.1:443", Err: "timed out"}}
	ok := []logstore.Check{{Label: "1.1.1.1:443", OK: true, Ms: 12}}
	a.start(at(0), "test")
	a.tcp(at(10), fail, false)
	a.tcp(at(28), fail, true)
	a.tcp(at(30), ok, true)
	if ruleEnd != 30 {
		t.Errorf("the TCP failing rule's event ended at +%d, want +30 (the first check that worked)", ruleEnd)
	}
	a.tcp(at(32), ok, true)
	a.tcp(at(60), ok, false)
	n := 0
	for _, r := range recs {
		if r.Type == "tcp" {
			n++
			if r.End != vBase+30 {
				t.Errorf("TCP outage ended at +%d, want +30 (the first check that worked)", r.End-vBase)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d TCP outage records, want 1", n)
	}
}

// A TCP check that starts during the outage and opens its connection seconds
// later, once the connection's back, ends the outage when the connection
// opened, not when the check started (#98): the line has the start time.
func TestTCPOutageEndsWhenConnectionOpened(t *testing.T) {
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var recs []logstore.Rec
	ruleEnd, ended := int64(-1), int64(-1)
	a := New(cfg, nil, Out{Rec: func(r logstore.Rec) { recs = append(recs, r) }, Line: func(t time.Time, l string) {
		if strings.HasPrefix(l, "EVENT END medium TCP failing") && ruleEnd < 0 {
			ruleEnd = t.Unix() - vBase
		}
		if strings.HasPrefix(l, "TCP FAILING ENDED") {
			ended = t.Unix() - vBase
		}
	}})
	at := func(i int) time.Time { return time.Unix(vBase+int64(i), 0) }
	fail := []logstore.Check{{Label: "1.1.1.1:443", Err: "timed out"}, {Label: "8.8.8.8:443", Err: "timed out"}}
	slow := []logstore.Check{{Label: "1.1.1.1:443", OK: true, Ms: 4106.3}, {Label: "8.8.8.8:443", OK: true, Ms: 5107}}
	a.start(at(0), "test")
	a.tcp(at(10), fail, false)
	a.tcp(at(28), fail, true)
	a.tcp(at(30), slow, true) // started at +30, the first connection opened at +34.1, the last at +35.1
	if ended != 34 {
		t.Errorf("TCP FAILING ENDED at +%d, want +34 (when the first connection opened)", ended)
	}
	if ruleEnd != 35 {
		t.Errorf("the TCP failing rule's event ended at +%d, want +35 (when every connection had opened)", ruleEnd)
	}
	for _, r := range recs {
		if r.Type == "tcp" && r.End != vBase+34 {
			t.Errorf("TCP outage record ended at +%d, want +34", r.End-vBase)
		}
	}

	// The usual checks every TCP_EVERY follow the same rule.
	a.tcp(at(100), fail, false)
	ended = -1
	a.tcp(at(130), slow, false)
	if ended != 134 {
		t.Errorf("after a usual check, TCP FAILING ENDED at +%d, want +134", ended)
	}
}

// LAN_ADDRESSES (#91): a device on your side a traceroute never shows, such
// as a bridged modem at 192.168.1.2, splits "your side" from the line.
func TestVerdictLanAddress(t *testing.T) {
	setup := func(lanOK, h2OK bool, label string, before bool) verdict {
		a, gw, hops, tgts := fakeAnalyser(t)
		l := &probe{key: "l:192.168.1.2", kind: "lan", ip: net.ParseIP("192.168.1.2"), label: label}
		a.order = append([]*probe{gw, l}, a.order[1:]...)
		for _, p := range a.order {
			fill(p, vBase, vStart, true)
		}
		if !before {
			fill(l, vBase, vStart, false) // never answered: routers vary in passing traffic to a modem's address
		}
		fill(gw, vStart, vEnd, true)
		fill(l, vStart, vEnd, lanOK)
		fill(hops[0], vStart, vEnd, h2OK)
		fill(hops[1], vStart, vEnd, false)
		for _, p := range tgts {
			fill(p, vStart, vEnd, false)
		}
		return a.dropoutVerdict(vStart, vEnd)
	}
	// The modem answered, the ISP's first hop didn't: the line.
	if v := setup(true, false, "modem", true); v.Layer != "line" || !strings.Contains(v.Text, "LAN address 192.168.1.2 (modem, on your side) kept answering") ||
		!strings.Contains(v.Evidence, "router 192.168.1.1 60/60, LAN 192.168.1.2 60/60, hop 2") {
		t.Errorf("modem up, first ISP hop down: %s (%s) [%s]", v.Layer, v.Text, v.Evidence)
	}
	// The modem stopped too: your side.
	if v := setup(false, false, "", true); v.Layer != "lan" || !strings.Contains(v.Text, "Your router kept answering, but LAN address 192.168.1.2 answered 0 of 60 pings") ||
		!strings.Contains(v.Text, "LAN_ADDRESSES") || strings.Contains(v.Text, "further along") {
		t.Errorf("modem down: %s (%s)", v.Layer, v.Text)
	}
	// It stopped while the ISP's first hop kept answering: the #42 note.
	if v := setup(false, true, "modem", true); v.Layer != "lan" || !strings.Contains(v.Text, "Hop 2, further along, kept answering") {
		t.Errorf("modem down, ISP hop up: %s (%s)", v.Layer, v.Text)
	}
	// One that never answered before doesn't place anything.
	if v := setup(false, false, "", false); v.Layer != "line" || !strings.Contains(v.Evidence, "LAN 192.168.1.2 0/60 (not answering reliably before)") {
		t.Errorf("a LAN address that never answered: %s (%s) [%s]", v.Layer, v.Text, v.Evidence)
	}
}
