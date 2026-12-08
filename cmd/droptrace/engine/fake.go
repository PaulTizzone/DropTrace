package engine

import (
	"net"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/trigger"
)

// TB is the part of a test (testing.TB) that FakeMonitor uses.
type TB interface {
	Helper()
	TempDir() string
	Setenv(key, value string)
	Fatal(args ...any)
}

// FakeMonitor builds a monitor that isn't running, with a gateway, two ISP
// hops and two targets, for tests here and in other packages: they write the
// ping history themselves. Its logs go in a temporary folder.
func FakeMonitor(t TB) (*Monitor, *Probe, []*Probe, []*Probe) {
	t.Helper()
	t.Setenv("DT_LOG_DIR", t.TempDir())
	cfg, _, err := config.LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	m := &Monitor{Cfg: cfg, ClockOK: -1, linkDown: map[string]*linkSpan{}}
	m.Inet = group{Streak: trigger.Streak{After: cfg.DropAfter}, name: "internet", evType: "dropout"}
	m.Inet6 = group{Streak: trigger.Streak{After: cfg.DropAfter}, name: "IPv6", evType: "ipv6"}
	m.pause.Every = cfg.PingEvery
	gw := &Probe{Key: "g:192.168.1.1", Kind: "gateway", IP: net.ParseIP("192.168.1.1")}
	h2 := &Probe{Key: "h2:100.64.1.1", Kind: "hop", TTL: 2, IP: net.ParseIP("100.64.1.1")}
	h3 := &Probe{Key: "h3:203.0.113.1", Kind: "hop", TTL: 3, IP: net.ParseIP("203.0.113.1")}
	t1 := &Probe{Key: "t:8.8.8.8", Kind: "target", IP: net.ParseIP("8.8.8.8")}
	t2 := &Probe{Key: "t:1.1.1.1", Kind: "target", IP: net.ParseIP("1.1.1.1")}
	m.Probes = []*Probe{gw, h2, h3, t1, t2}
	m.GwIP = gw.IP
	return m, gw, []*Probe{h2, h3}, []*Probe{t1, t2}
}
