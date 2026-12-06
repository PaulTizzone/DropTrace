package main

import (
	"net"
	"strings"
	"testing"
	"time"
)

// A private hop after the ISP's first public or CGNAT-range hop is one of the
// ISP's own routers: it going quiet is inside the ISP, not your network.
func TestVerdictPrivateHopInsideISP(t *testing.T) {
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	m, gw, _, tgts := fakeMonitor(t)
	isp := &probe{key: "h2:100.64.1.1", kind: "hop", ttl: 2, ip: net.ParseIP("100.64.1.1")}
	core := &probe{key: "h3:10.20.0.1", kind: "hop", ttl: 3, ip: net.ParseIP("10.20.0.1")}
	m.probes = []*probe{gw, isp, core, tgts[0], tgts[1]}
	for _, p := range m.probes {
		fill(p, base, start, true)
	}
	fill(gw, start, end, true)
	fill(isp, start, end, true)
	fill(core, start, end, false)
	for _, p := range tgts {
		fill(p, start, end, false)
	}
	v := m.verdict(&m.inet, time.Unix(start, 0), time.Unix(end, 0))
	if v.Layer != "isp" || !strings.Contains(v.Text, "10.20.0.1") {
		t.Errorf("private hop past the ISP's first hop: got %s (%s)", v.Layer, v.Text)
	}
	for _, w := range []string{"most likely", "usually", "probably"} {
		if strings.Contains(v.Text, w) {
			t.Errorf("verdict text guesses (%q): %s", w, v.Text)
		}
	}
}

func TestClassifyCGNAT(t *testing.T) {
	pub, gw := net.ParseIP("203.0.113.7"), net.ParseIP("192.168.1.1")
	cases := []struct {
		name string
		hops []Hop
		want string
	}{
		{"router holds the public IP", []Hop{{TTL: 1, IP: "203.0.113.7", Reached: true}}, "no"},
		{"modem holds it, behind a second router", []Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "203.0.113.7", Reached: true}}, "no"},
		{"route goes into the ISP", []Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "100.64.3.1"}, {TTL: 3, IP: "203.0.113.7", Reached: true}}, "yes"},
		{"route goes into the ISP and stops", []Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "100.64.3.1"}, {TTL: 3}}, "yes"},
		{"router won't answer for its WAN address", []Hop{{TTL: 1}, {TTL: 2}}, ""},
		{"only the LAN answered", []Hop{{TTL: 1, IP: "192.168.1.1"}}, ""},
	}
	for _, c := range cases {
		if got, _ := classifyCGNAT(pub, gw, c.hops); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// With no ISP hop answering beforehand, a dropout with your side still up
// can't be split between the line and the ISP: Past your network.
func TestVerdictPastYourNetwork(t *testing.T) {
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	m, gw, _, tgts := fakeMonitor(t)
	m.probes = []*probe{gw, tgts[0], tgts[1]}
	fill(gw, base, end, true)
	for _, p := range tgts {
		fill(p, base, start, true)
		fill(p, start, end, false)
	}
	if v := m.verdict(&m.inet, time.Unix(start, 0), time.Unix(end, 0)); v.Layer != "beyond" || layerNames[v.Layer] != "Past your network" {
		t.Errorf("no ISP hops watched: got %s (%s)", v.Layer, v.Text)
	}
}
