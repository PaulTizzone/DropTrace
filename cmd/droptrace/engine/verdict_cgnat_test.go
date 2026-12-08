package engine

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
)

// A private hop after the ISP's first public or CGNAT-range hop is one of the
// ISP's own routers: it going quiet is inside the ISP, not your network.
func TestVerdictPrivateHopInsideISP(t *testing.T) {
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	m, gw, _, tgts := FakeMonitor(t)
	isp := &Probe{Key: "h2:100.64.1.1", Kind: "hop", TTL: 2, IP: net.ParseIP("100.64.1.1")}
	core := &Probe{Key: "h3:10.20.0.1", Kind: "hop", TTL: 3, IP: net.ParseIP("10.20.0.1")}
	m.Probes = []*Probe{gw, isp, core, tgts[0], tgts[1]}
	for _, p := range m.Probes {
		fill(p, base, start, true)
	}
	fill(gw, start, end, true)
	fill(isp, start, end, true)
	fill(core, start, end, false)
	for _, p := range tgts {
		fill(p, start, end, false)
	}
	v := m.verdict(&m.Inet, time.Unix(start, 0), time.Unix(end, 0))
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
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	m, gw, _, tgts := FakeMonitor(t)
	m.Probes = []*Probe{gw, tgts[0], tgts[1]}
	fill(gw, base, end, true)
	for _, p := range tgts {
		fill(p, base, start, true)
		fill(p, start, end, false)
	}
	if v := m.verdict(&m.Inet, time.Unix(start, 0), time.Unix(end, 0)); v.Layer != "beyond" || analyser.LayerNames[v.Layer] != "Past your network" {
		t.Errorf("no ISP hops watched: got %s (%s)", v.Layer, v.Text)
	}
}
