// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"reflect"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// The status's picture of the connection comes from the raw log: the probes
// with their latest pings, silent hops, the latest checks and traceroute,
// the clock and a dropout going on. The Viewer gets the same picture as at
// the end of its logs.
func TestNowFromTheLog(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	lg.start()
	lg.store.Raw(lg.now, logstore.RouterLine("192.168.1.1", ""))
	lg.store.Raw(lg.now, logstore.ClockLine(false, "no time server"))
	trace, _ := logstore.TraceLine("startup", "8.8.8.8", 20, []netprobe.Hop{
		{TTL: 1, IP: "192.168.1.1", RTTms: 0.5}, {TTL: 2}, {TTL: 3, IP: "100.64.1.1", RTTms: 8},
		{TTL: 4, IP: "203.0.113.1", RTTms: 9}, {TTL: 5, IP: "8.8.8.8", RTTms: 12, Reached: true}})
	lg.store.Raw(lg.now, trace)
	round := func(targetsOK bool, rtt float64) {
		lg.now = lg.now.Add(lg.cfg.PingEvery)
		var rs []logstore.Reply
		for _, tg := range lg.cfg.Targets {
			r := logstore.Reply{IP: tg.IP.String(), RTT: rtt}
			if !targetsOK {
				r = logstore.Reply{IP: tg.IP.String(), Fail: logstore.NoReply}
			}
			rs = append(rs, r)
		}
		rs = append(rs, logstore.Reply{Probe: "router", IP: "192.168.1.1", RTT: 0.5},
			logstore.Reply{Probe: "hop3", IP: "100.64.1.1", RTT: 8}, logstore.Reply{Probe: "hop4", IP: "203.0.113.1", RTT: 9})
		lg.store.Raw(lg.now, logstore.PingLine(rs))
	}
	for i := range 200 {
		round(true, float64(10+i%2))
	}
	ok := []logstore.Check{{Label: "1.1.1.1:443", OK: true, Ms: 11}}
	lg.store.Raw(lg.now, logstore.ChecksLine("DNS", []logstore.Check{{Label: "google.com via system", Err: "timed out"}}))
	lg.store.Raw(lg.now, logstore.ChecksLine("TCP", ok))
	for range 3 {
		round(false, 0)
	}
	lg.store.Raw(lg.now, logstore.ChecksLine("TCP "+logstore.DuringDropout, []logstore.Check{{Label: "1.1.1.1:443", Err: "timed out"}}))

	l := lg.live()
	s := l.State(lg.now)
	var names []string
	for _, p := range s.Probes {
		names = append(names, p.Name+" "+p.IP)
	}
	want := []string{"Your router 192.168.1.1", "Hop 2 ", "Hop 3 100.64.1.1", "Hop 4 203.0.113.1", "Google 8.8.8.8", "Cloudflare 1.1.1.1", "Quad9 9.9.9.9"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("probes %q, want %q", names, want)
	}
	g, rt := s.Probes[4], s.Probes[0]
	if g.OK || len(g.Spark) != sparkLen || g.Spark[sparkLen-1] != -1 || g.Spark[sparkLen-4] != 11 || g.Sent != 203 || g.Lost != 3 {
		t.Errorf("Google: ok %v, sent %d, lost %d, spark ends %v", g.OK, g.Sent, g.Lost, g.Spark[sparkLen-5:])
	}
	if g.Loss60 != 5 || g.Avg60 != 10.5 {
		t.Errorf("Google's last minute: %v%% lost, %v ms", g.Loss60, g.Avg60)
	}
	if !rt.OK || rt.RTT != 0.5 || rt.Down || s.Probes[1].Spark == nil {
		t.Errorf("router %+v, silent hop %+v", rt, s.Probes[1])
	}
	if !s.Internet.Down || s.Internet.Since != lg.now.Add(-2*lg.cfg.PingEvery).Unix() {
		t.Errorf("internet %+v: down since the first missed round", s.Internet)
	}
	if len(s.DNS) != 1 || s.DNS[0].Err != "timed out" || !reflect.DeepEqual(s.TCP, ok) {
		t.Errorf("checks: DNS %+v, TCP %+v (a dropout's TCP checks aren't the latest)", s.DNS, s.TCP)
	}
	if s.LastTrace == nil || s.LastTrace.Reason != "startup" || len(s.LastTrace.Hops) != 5 {
		t.Errorf("last trace %+v", s.LastTrace)
	}
	if s.Clock != 0 || s.ClockWhy != "no time server" {
		t.Errorf("clock %d (%s)", s.Clock, s.ClockWhy)
	}

	// The Viewer's picture, as at the end of the logs.
	v := StateAt(lg.cfg, lg.now)
	if !reflect.DeepEqual(v.Probes, s.Probes) || !reflect.DeepEqual(v.Internet, s.Internet) || !reflect.DeepEqual(v.TCP, s.TCP) ||
		!reflect.DeepEqual(v.LastTrace, s.LastTrace) || v.Clock != s.Clock {
		t.Errorf("the Viewer's picture differs from the live one:\n%+v\n%+v", v, s)
	}
}

// A router at a new address starts a new sparkline.
func TestNowNewRouterStartsAfresh(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	lg.start()
	for i := range 5 {
		ip := "192.168.1.1"
		if i >= 3 {
			ip = "192.168.0.1"
		}
		lg.now = lg.now.Add(lg.cfg.PingEvery)
		lg.store.Raw(lg.now, logstore.PingLine([]logstore.Reply{{IP: "8.8.8.8", RTT: 10}, {Probe: "router", IP: ip, RTT: 1}}))
	}
	s := lg.live().State(lg.now)
	if r := s.Probes[0]; r.IP != "192.168.0.1" || len(r.Spark) != 2 || r.Sent != 2 {
		t.Errorf("router %+v", r)
	}
}
