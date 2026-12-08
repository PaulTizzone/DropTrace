package engine

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

func fill(p *Probe, from, to int64, ok bool) {
	for s := from; s < to; s++ {
		p.record(s, ok, 5)
	}
}

func TestVerdicts(t *testing.T) {
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	setup := func(gwOK, h2OK, h3OK bool) verdict {
		m, gw, hops, tgts := FakeMonitor(t)
		for _, p := range m.Probes {
			fill(p, base, start, true)
		}
		fill(gw, start, end, gwOK)
		fill(hops[0], start, end, h2OK)
		fill(hops[1], start, end, h3OK)
		for _, p := range tgts {
			fill(p, start, end, false)
		}
		return m.verdict(&m.Inet, time.Unix(start, 0), time.Unix(end, 0))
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
	m, gw, hops, tgts := FakeMonitor(t)
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	fill(gw, base, end, true)
	fill(hops[0], base, end, false) // an ISP router that ignores pings
	fill(hops[1], base, end, true)
	for _, p := range tgts {
		fill(p, base, start, true)
		fill(p, start, end, false)
	}
	if v := m.verdict(&m.Inet, time.Unix(start, 0), time.Unix(end, 0)); v.Layer != "isp" {
		t.Errorf("silent hop should be ignored: got %s (%s)", v.Layer, v.Text)
	}
}

// A Wi-Fi drop during a dropout is a local fault, whatever the router did.
func TestVerdictWifiDrop(t *testing.T) {
	m, gw, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	defer m.Store.Close()
	m.Notify = &analyser.Notifier{}
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	fill(gw, base, end, true)
	for _, p := range tgts {
		fill(p, base, start, true)
	}
	m.Link(time.Unix(start+2, 0), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: false, Detail: "HomeNet"})
	m.Link(time.Unix(end-5, 0), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: true, Detail: "HomeNet"})
	if v := m.verdict(&m.Inet, time.Unix(start, 0), time.Unix(end, 0)); v.Layer != "lan" || !strings.Contains(v.Text, "Wi-Fi") {
		t.Errorf("got %s (%s)", v.Layer, v.Text)
	}
	if v := m.verdict(&m.Inet, time.Unix(end+3600, 0), time.Unix(end+3660, 0)); strings.Contains(v.Text, "Wi-Fi") {
		t.Errorf("an old Wi-Fi drop shouldn't explain a later dropout: %s", v.Text)
	}
}

// After waking from sleep, misses aren't counted until the network is back,
// and the sleep shows as its own gap reason rather than downtime.
func TestSleepIsNotADropout(t *testing.T) {
	m, _, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Notify = &analyser.Notifier{}
	now := time.Now().Truncate(time.Minute).Add(-30 * time.Minute)
	round := func(at time.Time, ok bool) {
		m.Mu.Lock()
		m.ProcessRound(at, []PingResult{{P: tgts[0], OK: ok, RTT: 5}, {P: tgts[1], OK: ok, RTT: 5}})
		m.Mu.Unlock()
	}
	for i := 0; i < 70; i++ {
		round(now.Add(time.Duration(i)*time.Second), true)
	}
	m.Suspend(now.Add(70 * time.Second))
	wake := now.Add(20 * time.Minute)
	m.Resume(wake)
	for i := 0; i < 20; i++ { // Wi-Fi takes 20 seconds to reconnect
		round(wake.Add(time.Duration(i)*time.Second), false)
	}
	for i := 20; i < 200; i++ {
		round(wake.Add(time.Duration(i)*time.Second), true)
	}
	if m.DropoutsTotal != 0 || m.Inet.Down() {
		t.Fatal("waking up was counted as a dropout")
	}
	m.Store.Close()
	rep := analyser.BuildReport(m.Cfg, m.Store, now.Add(-time.Minute), wake.Add(5*time.Minute), nil)
	if len(rep.Gaps) != 1 || rep.Gaps[0].Why != "asleep" {
		t.Errorf("gaps = %+v", rep.Gaps)
	}
	// And a frozen process (no sleep notice) gets the same grace.
	m2, _, _, t2 := FakeMonitor(t)
	m2.Store, _ = logstore.NewStore(m2.Cfg.LogDir)
	defer m2.Store.Close()
	m2.Notify = &analyser.Notifier{}
	m2.Mu.Lock()
	m2.ProcessRound(now, []PingResult{{P: t2[0], OK: true, RTT: 5}, {P: t2[1], OK: true, RTT: 5}})
	for i := 0; i < 5; i++ {
		m2.ProcessRound(now.Add(time.Duration(300+i)*time.Second), []PingResult{{P: t2[0], OK: false, RTT: 0}, {P: t2[1], OK: false, RTT: 0}})
	}
	m2.Mu.Unlock()
	if m2.Inet.Down() {
		t.Error("a pause between rounds was counted as a dropout")
	}
}

func TestStatusFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := StatusSnapshot{Version: "test", Now: time.Now().Unix(), Internet: GroupLive{Down: true, Since: time.Now().Unix() - 30},
		Ongoing: []logstore.Rec{{K: "e", Type: "dropout", ID: "d1", Start: time.Now().Unix() - 30}}}
	if err := WriteStatus(StatusPath(dir), s); err != nil {
		t.Fatal(err)
	}
	got, fresh := ReadStatus(dir)
	if got == nil || !fresh || !got.Internet.Down {
		t.Fatalf("read back %+v fresh %v", got, fresh)
	}
	if ev := (StatusLive{got}).OpenEvents(time.Now()); len(ev) != 1 || ev[0].Dur < 29 {
		t.Errorf("open events = %+v", ev)
	}
	s.Now -= 60
	WriteStatus(StatusPath(dir), s)
	if _, fresh := ReadStatus(dir); fresh {
		t.Error("a minute-old status file should count as stale")
	}
	s.Now, s.Stopped = time.Now().Unix(), true
	WriteStatus(StatusPath(dir), s)
	if _, fresh := ReadStatus(dir); fresh {
		t.Error("a stopped monitor's status should not count as running")
	}
}

func TestVerdictPingsOnly(t *testing.T) {
	m, _, _, _ := FakeMonitor(t)
	base := int64(1_800_000_000)
	m.tcpHist = []tcpSample{{t: base + 610, ok: true}, {t: base + 612, ok: true}, {t: base + 614, ok: false}}
	v := m.verdict(&m.Inet, time.Unix(base+600, 0), time.Unix(base+660, 0))
	if v.Layer != "icmp" {
		t.Errorf("most TCP checks working during the dropout should give icmp, got %s", v.Layer)
	}
	if !strings.Contains(v.Evidence, "TCP 2/3 worked") {
		t.Errorf("evidence = %q", v.Evidence)
	}
	// One success isn't enough, nor is a minority.
	m.tcpHist = []tcpSample{{t: base + 610, ok: true}}
	if v := m.verdict(&m.Inet, time.Unix(base+600, 0), time.Unix(base+660, 0)); v.Layer == "icmp" {
		t.Error("a single TCP success shouldn't give icmp")
	}
	m.tcpHist = []tcpSample{{t: base + 610, ok: true}, {t: base + 612, ok: false}, {t: base + 614, ok: false}}
	if v := m.verdict(&m.Inet, time.Unix(base+600, 0), time.Unix(base+660, 0)); v.Layer == "icmp" {
		t.Error("TCP mostly failing shouldn't give icmp")
	}
}

// Double NAT: the ISP's modem (a private address past your router) keeps
// answering when the line drops. That's the line, not inside the ISP.
func TestVerdictDoubleNAT(t *testing.T) {
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	setup := func(modemOK, ispOK bool) verdict {
		m, gw, _, tgts := FakeMonitor(t)
		modem := &Probe{Key: "h2:192.168.0.1", Kind: "hop", TTL: 2, IP: net.ParseIP("192.168.0.1")}
		isp := &Probe{Key: "h3:100.64.1.1", Kind: "hop", TTL: 3, IP: net.ParseIP("100.64.1.1")}
		m.Probes = []*Probe{gw, modem, isp, tgts[0], tgts[1]}
		for _, p := range m.Probes {
			fill(p, base, start, true)
		}
		fill(gw, start, end, true)
		fill(modem, start, end, modemOK)
		fill(isp, start, end, ispOK)
		for _, p := range tgts {
			fill(p, start, end, false)
		}
		return m.verdict(&m.Inet, time.Unix(start, 0), time.Unix(end, 0))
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

// HOP_COUNT=auto watches up to the first ISP hop and one more.
func TestHopLimitAuto(t *testing.T) {
	m, _, _, _ := FakeMonitor(t)
	m.Cfg.HopAuto, m.Cfg.HopCount = true, config.MaxAutoHops
	route := func(ips ...string) []netprobe.Hop {
		var hs []netprobe.Hop
		for i, ip := range ips {
			hs = append(hs, netprobe.Hop{TTL: i + 1, IP: ip})
		}
		return hs
	}
	if n := m.hopLimit(route("192.168.1.1", "100.64.0.1", "203.0.113.1", "203.0.113.2")); n != 3 {
		t.Errorf("single NAT: %d, want 3", n)
	}
	if n := m.hopLimit(route("192.168.1.1", "192.168.0.1", "", "203.0.113.1", "203.0.113.2")); n != 5 {
		t.Errorf("double NAT with a silent hop: %d, want 5", n)
	}
	if n := m.hopLimit(route("192.168.1.1", "10.0.0.1", "10.1.0.1", "10.2.0.1", "10.3.0.1", "10.4.0.1", "8.8.8.8")); n != config.MaxAutoHops {
		t.Errorf("all private: %d, want %d", n, config.MaxAutoHops)
	}
	m.Cfg.HopAuto, m.Cfg.HopCount = false, 2
	if n := m.hopLimit(route("192.168.1.1", "100.64.0.1", "203.0.113.1")); n != 2 {
		t.Errorf("a set number: %d, want 2", n)
	}
}

// A hop whose address changes (load-balanced routers) keeps its history.
func TestHopKeepsHistoryWhenAddressChanges(t *testing.T) {
	m, _, _, _ := FakeMonitor(t)
	m.Probes = nil
	m.Cfg.HopAuto, m.Cfg.HopCount = false, 3
	t0 := time.Unix(1_800_000_000, 0)
	m.updateHops(t0, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "203.0.113.1"}, {TTL: 3, IP: "203.0.113.9"}})
	var h2 *Probe
	for _, p := range m.Probes {
		if p.Kind == "hop" && p.TTL == 2 {
			h2 = p
		}
	}
	fill(h2, t0.Unix()-100, t0.Unix(), true)
	m.updateHops(t0, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "203.0.113.5"}, {TTL: 3, IP: "203.0.113.9"}})
	if _, n := h2.tally(t0.Unix()-100, t0.Unix()); n != 100 || h2.IP.String() != "203.0.113.5" || h2.Key != "h2:203.0.113.5" {
		t.Errorf("after the change: %d samples, ip %s, key %s", n, h2.IP, h2.Key)
	}
}

func TestDropoutNeedsAllTargets(t *testing.T) {
	round := func(m *Monitor, at time.Time, r []PingResult) {
		m.Mu.Lock()
		defer m.Mu.Unlock()
		m.ProcessRound(at, r)
	}
	m, _, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Notify = &analyser.Notifier{}
	m.Pinger = nil
	now := time.Unix(1_800_000_000, 0)
	// One target failing for 10 seconds: no dropout, but that target goes down.
	for i := 0; i < 10; i++ {
		round(m, now.Add(time.Duration(i)*time.Second), []PingResult{{P: tgts[0], OK: false, RTT: 0}, {P: tgts[1], OK: true, RTT: 5}})
	}
	if m.Inet.Down() || m.DropoutsTotal != 0 {
		t.Fatal("a dropout was declared while one target still answered")
	}
	if !tgts[0].st.Down() {
		t.Error("the failing target should be marked down")
	}
	// Both failing: a dropout after DROP_AFTER seconds.
	for i := 10; i < 13; i++ {
		round(m, now.Add(time.Duration(i)*time.Second), []PingResult{{P: tgts[0], OK: false, RTT: 0}, {P: tgts[1], OK: false, RTT: 0}})
	}
	if !m.Inet.Down() {
		t.Fatal("no dropout after every target failed")
	}
	time.Sleep(50 * time.Millisecond) // let the (stubbed) dropout traceroute finish
	round(m, now.Add(13*time.Second), []PingResult{{P: tgts[0], OK: true, RTT: 5}, {P: tgts[1], OK: true, RTT: 5}})
	if m.Inet.Down() || m.DropoutsTotal != 1 {
		t.Fatal("the dropout didn't end")
	}
	m.Store.Close()
	mins, evs := m.Store.ReadRecs(now.Add(-time.Hour), now.Add(time.Hour), false)
	_ = mins
	found := false
	for _, e := range evs {
		if e.Type == "dropout" && e.Dur == 3 {
			found = true
		}
	}
	if !found {
		t.Errorf("dropout event not stored correctly: %+v", evs)
	}
}

func TestCleanupKeepsToday(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for d := 0; d < 5; d++ {
		day := now.AddDate(0, 0, -d).Format(human.DayFormat)
		os.WriteFile(filepath.Join(dir, logstore.FilePrefix+day+".log"), bytes.Repeat([]byte("x"), 1000), 0o644)
		os.WriteFile(filepath.Join(dir, logstore.FilePrefix+day+".jsonl"), bytes.Repeat([]byte("y"), 1000), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("keep me"), 0o644)
	store, _ := logstore.NewStore(dir)
	cfg := &config.Config{LogDir: dir, KeepDays: 2, MaxLogSize: 2500}
	r := RunCleanupPass(cfg, store, now)
	left := store.Days()
	if len(left) != 1 || left[0].Day != now.Format(human.DayFormat) {
		t.Errorf("expected only today left, got %+v (log: %v)", left, r.Log)
	}
	if _, err := os.Stat(filepath.Join(dir, "unrelated.txt")); err != nil {
		t.Error("cleanup deleted a file that isn't a log")
	}
	// Disk threshold impossible to meet: deletes nothing more and warns.
	cfg = &config.Config{LogDir: dir, DiskMinFree: config.SizeOrPct{Pct: 99.99}}
	r = RunCleanupPass(cfg, store, now)
	if len(store.Days()) != 1 || r.Warn == "" {
		t.Errorf("today must survive and a warning be given: %+v", r)
	}
}
