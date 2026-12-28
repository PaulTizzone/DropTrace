// SPDX-License-Identifier: GPL-3.0-or-later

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

// After waking from sleep, misses aren't counted until the network is back:
// no dropout is triggered.
func TestSleepIsNotADropout(t *testing.T) {
	m, _, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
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
	m.Store.Close()
	if b, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-" + now.Format(human.DayFormat) + ".log"); m.Inet.Down() || strings.Contains(string(b), "DROPOUT DETECTED") {
		t.Fatal("waking up triggered a dropout")
	}
	// And a frozen process (no sleep notice) gets the same grace.
	m2, _, _, t2 := FakeMonitor(t)
	m2.Store, _ = logstore.NewStore(m2.Cfg.LogDir)
	defer m2.Store.Close()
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

// A pause ends the trigger's dropout: no more TCP checks every 2 s for it, and
// still down a minute later it's a new one, with its own line (#125).
func TestPauseEndsDropout(t *testing.T) {
	for _, notice := range []bool{true, false} {
		m, _, _, tgts := FakeMonitor(t)
		m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
		now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local)
		round := func(s int, ok bool) {
			m.Mu.Lock()
			m.ProcessRound(now.Add(time.Duration(s)*time.Second), []PingResult{{P: tgts[0], OK: ok, RTT: 5}, {P: tgts[1], OK: ok, RTT: 5}})
			m.Mu.Unlock()
		}
		round(0, true)
		for s := 1; s < 10; s++ {
			round(s, false)
		}
		burst := m.dropN
		if !m.Inet.Down() {
			t.Fatal("not down before the pause")
		}
		if notice {
			m.Suspend(now.Add(10 * time.Second))
			if m.Inet.Down() || m.dropN == burst {
				t.Error("still down, or still checking TCP, while asleep")
			}
			m.Resume(now.Add(1000 * time.Second))
		}
		round(1000, false)
		if m.Inet.Down() || m.dropN == burst {
			t.Error("the dropout before the pause carried on after it")
		}
		for s := 1001; s < 1100; s++ {
			round(s, false)
		}
		m.Store.Close()
		b, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.log")
		if n := strings.Count(string(b), "DROPOUT DETECTED"); !m.Inet.Down() || n != 2 || strings.Contains(string(b), "CONNECTION RESTORED") {
			t.Errorf("notice %v: %d DROPOUT DETECTED lines, want 2 and no CONNECTION RESTORED", notice, n)
		}
	}
}

func TestStatusFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := StatusSnapshot{Version: "test", Now: time.Now().Unix(), Internet: analyser.GroupLive{Down: true, Since: time.Now().Unix() - 30},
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

// A hop whose address changes (load-balanced routers) is pinged at its new
// address.
func TestHopFollowsANewAddress(t *testing.T) {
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
	m.updateHops(t0, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "203.0.113.5"}, {TTL: 3, IP: "203.0.113.9"}})
	if len(m.Probes) != 3 || h2.IP.String() != "203.0.113.5" || h2.Key != "h2:203.0.113.5" {
		t.Errorf("after the change: %d probes, ip %s, key %s", len(m.Probes), h2.IP, h2.Key)
	}
}

// The engine's trigger: every target missing DROP_AFTER rounds in a row
// writes DROPOUT DETECTED (and starts its traceroute and TCP checks); one
// answering again writes CONNECTION RESTORED.
func TestDropoutTriggerNeedsAllTargets(t *testing.T) {
	round := func(m *Monitor, at time.Time, r []PingResult) {
		m.Mu.Lock()
		defer m.Mu.Unlock()
		m.ProcessRound(at, r)
	}
	m, _, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Pinger = nil
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 10; i++ {
		round(m, now.Add(time.Duration(i)*time.Second), []PingResult{{P: tgts[0], OK: false, RTT: 0}, {P: tgts[1], OK: true, RTT: 5}})
	}
	if m.Inet.Down() {
		t.Fatal("a dropout was triggered while one target still answered")
	}
	for i := 10; i < 13; i++ {
		round(m, now.Add(time.Duration(i)*time.Second), []PingResult{{P: tgts[0], OK: false, RTT: 0}, {P: tgts[1], OK: false, RTT: 0}})
	}
	if !m.Inet.Down() {
		t.Fatal("no dropout after every target failed")
	}
	round(m, now.Add(13*time.Second), []PingResult{{P: tgts[0], OK: true, RTT: 5}, {P: tgts[1], OK: true, RTT: 5}})
	if m.Inet.Down() {
		t.Fatal("the dropout didn't end")
	}
	m.Store.Close()
	b, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-" + now.Format(human.DayFormat) + ".log")
	if strings.Count(string(b), "DROPOUT DETECTED") != 1 || strings.Count(string(b), "CONNECTION RESTORED") != 1 {
		t.Errorf("want one dropout triggered and ended:\n%s", b)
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

// A startup traceroute during a dropout finds no hops; the one when the
// dropout ends then sets them, rather than waiting for the next scheduled
// one (#76). Once hops are watched, it doesn't change them.
func TestRestoredTraceWatchesHopsWhenNone(t *testing.T) {
	m, _, _, _ := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Probes = nil
	m.Cfg.HopAuto, m.Cfg.HopCount = true, -1
	t0 := time.Unix(1_800_000_000, 0)
	route := []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "100.64.0.1"}, {TTL: 3, IP: "203.0.113.1"}}
	m.hopsWatched = 0
	if m.hopsText() != "auto (none found yet)" {
		t.Errorf("before any hops: %q", m.hopsText())
	}
	m.traceDone("restored", net.ParseIP("8.8.8.8"), t0, t0, route)
	if m.hopsWatched != 3 || m.hopsText() != "auto (3)" {
		t.Errorf("after the restored traceroute: %d watched, %q", m.hopsWatched, m.hopsText())
	}
	m.traceDone("restored", net.ParseIP("8.8.8.8"), t0, t0, route[:1])
	if m.hopsWatched != 3 {
		t.Errorf("a later restored traceroute changed the hops: %d watched", m.hopsWatched)
	}
}

// LAN_ADDRESSES (#91) go in the PING line after the router and before the
// hops, and one that's already pinged as the router or a hop isn't pinged
// twice.
func TestLanAddressProbes(t *testing.T) {
	m, gw, hops, tgts := FakeMonitor(t)
	modem := &Probe{Key: "l:192.168.1.2", Kind: "lan", IP: net.ParseIP("192.168.1.2"), Label: "modem"}
	same := &Probe{Key: "l:192.168.1.1", Kind: "lan", IP: gw.IP}
	m.Probes = append(m.Probes, modem, same)
	m.sortProbes()
	if m.Probes[0] != gw || m.Probes[1] != modem || m.Probes[3] != hops[0] {
		t.Errorf("probe order: %v", m.Probes)
	}
	if m.pingedAsRoute(modem) || !m.pingedAsRoute(same) || m.pingedAsRoute(gw) {
		t.Error("only a LAN address that's the router or a hop is left out")
	}
	line := pingLine([]PingResult{{P: hops[0], OK: true, RTT: 8}, {P: modem, OK: true, RTT: 0.9}, {P: gw, OK: true, RTT: 0.4}, {P: tgts[0], Fail: logstore.NoReply}})
	if want := "PING 8.8.8.8 * | router 192.168.1.1 0.4 | lan 192.168.1.2 0.9 | hop2 100.64.1.1 8.0"; line != want {
		t.Errorf("got  %s\nwant %s", line, want)
	}
	if modem.name() != "LAN 192.168.1.2 (modem)" {
		t.Errorf("name %q", modem.name())
	}
}

// A round that waited through a sleep has the time it was sent, not the one it
// was planned for before the sleep (#126).
func TestRoundTime(t *testing.T) {
	next := time.Date(2026, 12, 29, 0, 5, 14, 0, time.UTC)
	for _, c := range []struct {
		name  string
		late  time.Duration
		every time.Duration
		want  time.Duration
	}{
		{"on time", 2 * time.Millisecond, time.Second, 0},
		{"a little late", 900 * time.Millisecond, time.Second, 0},
		{"woken early", -3 * time.Millisecond, time.Second, 0},
		{"slept 2 minutes", 2*time.Minute + 300*time.Millisecond, time.Second, 2 * time.Minute},
		{"slept, a round every 2 s", 2*time.Minute + 1300*time.Millisecond, 2 * time.Second, 2 * time.Minute},
	} {
		if got := roundTime(next, next.Add(c.late), c.every); !got.Equal(next.Add(c.want)) {
			t.Errorf("%s: got %s, want %s", c.name, got.Format("15:04:05.000"), next.Add(c.want).Format("15:04:05.000"))
		}
	}
}
