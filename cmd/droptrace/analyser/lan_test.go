// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// LAN_ADDRESSES (#91) from the raw log: the label comes from the SETTINGS
// line, the address sits after the router in the status, EVENT_LAN_UNREACHABLE
// fires when it stops answering, and a dropout it answered through is placed
// past it.
func TestLanAddressFromTheLog(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	l := lg.live()
	lg.cfg.LanAddrs = []config.Target{{IP: net.ParseIP("192.168.1.2"), Label: "modem"}}
	lg.start()
	lg.cfg.LanAddrs = nil // what the analyser knows comes from the SETTINGS line
	lg.store.Raw(lg.now, logstore.RouterLine("192.168.1.1", ""))
	trace, _ := logstore.TraceLine("startup", "8.8.8.8", 20, []netprobe.Hop{
		{TTL: 1, IP: "192.168.1.1", RTTms: 0.5}, {TTL: 2}, {TTL: 3, IP: "203.0.113.1", RTTms: 9}, {TTL: 4, IP: "8.8.8.8", RTTms: 12, Reached: true}})
	lg.store.Raw(lg.now, trace)
	round := func(targets, lan, hop bool) {
		lg.now = lg.now.Add(lg.cfg.PingEvery)
		reply := func(probe, ip string, ok bool, rtt float64) logstore.Reply {
			if !ok {
				return logstore.Reply{Probe: probe, IP: ip, Fail: logstore.NoReply}
			}
			return logstore.Reply{Probe: probe, IP: ip, RTT: rtt}
		}
		var rs []logstore.Reply
		for _, tg := range lg.cfg.Targets {
			rs = append(rs, reply("", tg.IP.String(), targets, 12))
		}
		rs = append(rs, reply("router", "192.168.1.1", true, 0.5), reply("lan", "192.168.1.2", lan, 0.9), reply("hop3", "203.0.113.1", hop, 9))
		lg.store.Raw(lg.now, logstore.PingLine(rs))
	}
	for range 120 {
		round(true, true, true)
	}
	for range 4 {
		round(true, false, true)
	}
	for range 60 {
		round(true, true, true)
	}
	// The modem answers, the ISP's first hop doesn't.
	for range 20 {
		round(false, true, false)
	}
	for range 5 {
		round(true, true, true)
	}

	l.poll()
	l.poll()
	s := l.State(lg.now)
	var names []string
	for _, p := range s.Probes {
		names = append(names, p.Kind+" "+p.Name+" "+p.IP)
	}
	want := []string{"gateway Your router 192.168.1.1", "lan modem 192.168.1.2", "hop Hop 2 ", "hop Hop 3 203.0.113.1", "target Google 8.8.8.8", "target Cloudflare 1.1.1.1", "target Quad9 9.9.9.9"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("probes %q, want %q", names, want)
	}
	all := strings.Join(lg.events, "\n")
	if !strings.Contains(all, "LAN unreachable: LAN 192.168.1.2 (modem)") {
		t.Errorf("no LAN unreachable event:\n%s", all)
	}
	if !strings.Contains(all, "LAN address 192.168.1.2 (modem, on your side) kept answering, but the ISP's first hop (hop 3, 203.0.113.1)") ||
		!strings.Contains(all, "LAN 192.168.1.2 ") {
		t.Errorf("the dropout isn't placed past the modem:\n%s", all)
	}
}
