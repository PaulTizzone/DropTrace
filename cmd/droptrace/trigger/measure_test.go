// SPDX-License-Identifier: GPL-3.0-or-later

package trigger

import (
	"net"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

func TestClassifyCGNAT(t *testing.T) {
	pub, gw := net.ParseIP("203.0.113.7"), net.ParseIP("192.168.1.1")
	cases := []struct {
		name string
		hops []netprobe.Hop
		want string
	}{
		{"router holds the public IP", []netprobe.Hop{{TTL: 1, IP: "203.0.113.7", Reached: true}}, "no"},
		{"modem holds it, behind a second router", []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "203.0.113.7", Reached: true}}, "no"},
		{"route goes into the ISP", []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "100.64.3.1"}, {TTL: 3, IP: "203.0.113.7", Reached: true}}, "yes"},
		{"route goes into the ISP and stops", []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "100.64.3.1"}, {TTL: 3}}, "yes"},
		{"router won't answer for its WAN address", []netprobe.Hop{{TTL: 1}, {TTL: 2}}, ""},
		{"only the LAN answered", []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}}, ""},
	}
	for _, c := range cases {
		if got, _ := ClassifyCGNAT(pub, gw, c.hops); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
