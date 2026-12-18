// SPDX-License-Identifier: GPL-3.0-or-later

package trigger

import (
	"fmt"
	"net"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// The engine's other choices about what to measure, which the analyser
// follows from the log.

// HopLimit is how many hops of a traceroute to watch: HOP_COUNT, or with
// "auto" up to the first ISP hop (public or CGNAT) and one more, so a break on
// the line can be told from one inside the ISP. gw is the router.
// WatchesHops says whether a traceroute for this reason points hop
// monitoring at its hops: a scheduled or startup one, or the one when a
// dropout ends while none are watched yet (watched is how many are). The
// engine and the analyser both follow it.
func WatchesHops(reason string, watched int) bool {
	return reason == "scheduled" || reason == "startup" || (reason == "restored" && watched == 0)
}

func HopLimit(auto bool, count, traceMax int, gw net.IP, hops []netprobe.Hop) int {
	if !auto {
		return count
	}
	n := min(config.MaxAutoHops, traceMax)
	for _, h := range hops {
		ip := net.ParseIP(h.IP)
		if ip == nil || netprobe.HomeAddr(ip) || (gw != nil && ip.Equal(gw)) {
			continue
		}
		return min(n, h.TTL+1)
	}
	return n
}

// ClassifyCGNAT reads a traceroute to this connection's own public IP: "no"
// when the public IP answered before any ISP (public or CGNAT) address, so
// it's on your own equipment; "yes" when an ISP address answered before it (or
// it never answered), which is what carrier-grade NAT looks like; "" when
// nothing past your own network answered, so it can't tell (the engine tries
// again hourly). An ISP router numbered in 100.64.0.0/10 alone proves
// neither: ISPs use that range inside their networks for customers with
// public IPs too.
func ClassifyCGNAT(pub, gw net.IP, hops []netprobe.Hop) (string, string) {
	var isp *netprobe.Hop
	for i := range hops {
		h := &hops[i]
		ip := net.ParseIP(h.IP)
		if ip == nil {
			continue
		}
		if h.Reached || ip.Equal(pub) {
			if isp == nil {
				return "no", fmt.Sprintf("your public IP (%s) answered at hop %d, before any ISP address, so it's on your own equipment: no carrier-grade NAT", pub, h.TTL)
			}
			break
		}
		if isp == nil && !netprobe.HomeAddr(ip) && !(gw != nil && ip.Equal(gw)) {
			isp = h
		}
	}
	if isp != nil {
		return "yes", fmt.Sprintf("the route to your public IP (%s) went through hop %d (%s), an ISP address, so the public IP appears not to be on your own equipment. Carrier-grade NAT looks like this; so does a VPN on this computer, or a proxy in front of the public IP check", pub, isp.TTL, isp.IP)
	}
	return "", ""
}
