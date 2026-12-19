// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// verdict is where a dropout's pings stopped.
type verdict struct {
	Layer    string // lan, line, isp, beyond, icmp, unknown (LayerNames)
	Text     string
	Evidence string // the numbers behind it: replies per probe, TCP checks
}

// verdict places a dropout by where the pings stopped: which probes kept
// answering during it. Its text states what was measured (replies per probe),
// not guesses at causes, and it carries the numbers it's based on.
func (a *Analyser) verdict(evType string, start, end time.Time) verdict {
	from, to := start.Unix(), end.Unix()
	if to <= from {
		to = from + 1
	}
	base := from - 600
	reliable := func(p *probe) bool {
		r, n := p.rate(base, from)
		return n >= 30 && r >= 0.8
	}
	// few is a probe pinged too few times before the dropout to judge (the
	// monitor had only just started for the first time, or had been off):
	// that isn't the same as not answering (#71).
	before := func(p *probe) int {
		_, n := p.rate(base, from)
		return n
	}
	few := func(p *probe) bool { return before(p) < 30 }
	answered := func(p *probe) bool {
		r, n := p.rate(from, to)
		return n > 0 && r >= 0.5
	}

	// The evidence: replies from the router and each hop during the dropout,
	// and the TCP checks that ran in it.
	var ev []string
	var gp *probe
	for _, p := range a.order {
		if p.kind == "gateway" {
			gp = p
		}
	}
	tallyOf := func(name string, p *probe) {
		ok, n := p.tally(from, to)
		s := fmt.Sprintf("%s %d/%d", name, ok, n)
		switch {
		case few(p):
			s += fmt.Sprintf(" (pinged %d times in the 10 minutes before: too few to judge)", before(p))
		case !reliable(p):
			s += " (not answering reliably before)"
		}
		ev = append(ev, s)
	}
	if gp != nil {
		tallyOf(fmt.Sprintf("router %s", gp.ip), gp)
	}
	isRouter := func(p *probe) bool { return a.gwIP != nil && p.ip.Equal(a.gwIP) }
	// LAN_ADDRESSES: devices on your side a traceroute never shows (a bridged
	// modem, say). Where they sit isn't known, so they come after
	// the router and before the private hops (#91).
	var lan []*probe
	for _, p := range a.order {
		if p.kind != "lan" || isRouter(p) {
			continue
		}
		tallyOf("LAN "+p.ip.String(), p)
		if reliable(p) {
			lan = append(lan, p)
		}
	}
	// Private hops count as your side only before the first public or CGNAT
	// hop: many ISPs number routers inside their own network privately too.
	ispFrom := 0
	for _, p := range a.order {
		if p.kind == "hop" && !isRouter(p) && !netprobe.HomeAddr(p.ip) && (ispFrom == 0 || p.ttl < ispFrom) {
			ispFrom = p.ttl
		}
	}
	var home, isp []*probe
	ispPinged, ispFew := 0, 0 // ISP hops pinged at all, and those too new to judge
	for _, p := range a.order {
		if p.kind != "hop" || isRouter(p) {
			continue
		}
		tallyOf(fmt.Sprintf("hop %d %s", p.ttl, p.ip), p)
		homeHop := netprobe.HomeAddr(p.ip) && (ispFrom == 0 || p.ttl < ispFrom)
		if !homeHop {
			ispPinged++
			if few(p) {
				ispFew++
			}
		}
		if !reliable(p) {
			continue
		}
		if homeHop {
			home = append(home, p)
		} else {
			isp = append(isp, p)
		}
	}
	tcpOK, tcpN := 0, 0
	for _, s := range a.tcpHist {
		if s.t >= from && s.t < to {
			tcpN++
			if s.ok {
				tcpOK++
			}
		}
	}
	tk := "target"
	if evType == "ipv6" {
		tk = "target6"
	}
	tOK, tN := 0, 0
	for _, p := range a.order {
		if p.kind == tk {
			ok, n := p.tally(from, to)
			tOK, tN = tOK+ok, tN+n
		}
	}
	if tN > 0 {
		ev = append(ev, fmt.Sprintf("internet targets %d/%d", tOK, tN))
	}
	if tcpN > 0 {
		ev = append(ev, fmt.Sprintf("TCP %d/%d worked", tcpOK, tcpN))
	}
	ev = append(ev, fmt.Sprintf("replies counted over %ds", to-from))
	ev = append(ev, a.adapterEvidence(start, end)...)
	v := func(layer, text string) verdict {
		return verdict{layer, text, strings.Join(ev, ", ")}
	}
	got := func(p *probe) string {
		ok, n := p.tally(from, to)
		return fmt.Sprintf("%d of %d", ok, n)
	}
	// stopped is a verdict placed at probe p, which answered under half its
	// pings. Each probe gets its own packets, so random loss can make one look
	// down while traffic still passed it: the text says so when p answered
	// some pings, or when a probe further along kept answering. The evidence
	// stays numbers only (it's what "What was measured" shows).
	stopped := func(layer, text, name string, p *probe, further []*probe) verdict {
		if ok, _ := p.tally(from, to); ok > 0 {
			text += " " + human.CapFirst(name) + " answered some of its pings, so this could be packet loss rather than an outage there."
		}
		for _, f := range further {
			if f.ttl > p.ttl && reliable(f) && answered(f) {
				text += fmt.Sprintf(" Hop %d, further along, kept answering, so this could be packet loss or %s limiting pings rather than an outage.", f.ttl, name)
				break
			}
		}
		return v(layer, text)
	}

	if lk := a.linkDuring(start, end); lk != nil {
		what := "network adapter " + lk.name + " went down"
		switch lk.kind {
		case "wifi":
			what = "Wi-Fi (" + lk.name + ") disconnected"
		case "drop":
			what = "network adapter " + lk.name + "'s " + lk.detail
		}
		ev = append([]string{what}, ev...)
		return v("lan", fmt.Sprintf("This computer's %s during the dropout.", what))
	}
	// Most of the TCP checks during the dropout (the engine runs them every 2 s
	// while it lasts) working means real traffic flowed and only pings were lost.
	if evType == "dropout" && tcpN >= 2 && tcpOK*2 > tcpN {
		return v("icmp", fmt.Sprintf("Pings to every target failed, but %d of the %d TCP connection checks during this time worked: TCP connections got through while pings didn't.", tcpOK, tcpN))
	}
	if gp != nil && reliable(gp) && !answered(gp) {
		return stopped("lan", fmt.Sprintf("Your router (%s) answered %s pings during the dropout, after answering reliably for the 10 minutes before. The pings appear to have stopped at or before your router.", gp.ip, got(gp)), "your router", gp, append(append([]*probe{}, home...), isp...))
	}
	gwOK := gp != nil && reliable(gp) && answered(gp)
	// Hops with private addresses past your router, before the first ISP
	// address, are still on your side of the line: usually the ISP's modem, or
	// a second router (double NAT).
	side := ""
	if gwOK {
		side = fmt.Sprintf("your router (%s)", gp.ip)
	}
	for _, l := range lan {
		name := "LAN address " + l.ip.String()
		if l.label != "" {
			name += " (" + l.label + ")"
		}
		if !answered(l) {
			text := fmt.Sprintf("%s answered %s pings, after answering reliably for the 10 minutes before.", name, got(l))
			if gwOK {
				text = fmt.Sprintf("Your router kept answering, but %s answered %s pings.", name, got(l))
			}
			// A private hop may sit before or after it, so only the ISP's
			// hops count as further along.
			return stopped("lan", text+" The pings appear to have stopped at that device on your side of the line (one you listed in LAN_ADDRESSES) or the cable to it.", name, l, isp)
		}
		if l.label != "" {
			side = fmt.Sprintf("LAN address %s (%s, on your side)", l.ip, l.label)
		} else {
			side = fmt.Sprintf("LAN address %s (on your side)", l.ip)
		}
	}
	for _, h := range home {
		if !answered(h) {
			return stopped("lan", fmt.Sprintf("Your router kept answering, but hop %d (%s), a private address before the ISP's first public address, answered %s pings. The pings appear to have stopped at that device on your side of the line (for example a modem or second router) or the cable to it.", h.ttl, h.ip, got(h)), fmt.Sprintf("hop %d", h.ttl), h, append(append([]*probe{}, home...), isp...))
		}
		side = fmt.Sprintf("hop %d (%s, the last device on your side)", h.ttl, h.ip)
	}
	if len(isp) == 0 {
		if side != "" {
			why := "No ISP hop had answered pings reliably beforehand"
			switch {
			case a.cfg.HopCount == 0:
				why = "Hop monitoring is off (HOP_COUNT=0)"
			case ispPinged == 0:
				why = "No ISP hop was being pinged at the time"
			case ispFew == ispPinged:
				why = "The ISP's hops had been pinged too few times beforehand to judge"
			}
			return v("beyond", fmt.Sprintf("%s kept answering, but none of the internet targets did, so the pings appear to have stopped past your network. %s, so it can't be placed more precisely (between your premises and the ISP, or inside the ISP).", human.CapFirst(side), why))
		}
		if gp == nil {
			return v("unknown", "Router monitoring is off, so there's no reading to place the dropout.")
		}
		if few(gp) {
			return v("unknown", fmt.Sprintf("Your router had been pinged only %d times in the 10 minutes before the dropout, too few to judge whether it was answering reliably, so there's no reading to place it.", before(gp)))
		}
		return v("unknown", "Your router wasn't answering pings reliably before the dropout, so there's no reading to place it.")
	}
	if side == "" {
		side = "your router"
	}
	var lastOK *probe
	for _, h := range isp {
		if answered(h) {
			lastOK = h
			continue
		}
		if lastOK == nil {
			return stopped("line", fmt.Sprintf("%s kept answering, but the ISP's first hop (hop %d, %s) answered %s pings. The pings appear to have stopped between your premises and that hop.", human.CapFirst(side), h.ttl, h.ip, got(h)), fmt.Sprintf("hop %d", h.ttl), h, isp)
		}
		return stopped("isp", fmt.Sprintf("ISP hops answered up to hop %d (%s), but hop %d (%s) answered %s pings. The pings appear to have stopped inside the ISP's network, after hop %d.", lastOK.ttl, lastOK.ip, h.ttl, h.ip, got(h), lastOK.ttl), fmt.Sprintf("hop %d", h.ttl), h, isp)
	}
	return v("isp", fmt.Sprintf("Your router and the ISP's hops up to hop %d (%s) kept answering, but none of the internet targets did. The pings appear to have stopped after hop %d. (A hop answering pings shows it's up, not that traffic was passing through it.)", lastOK.ttl, lastOK.ip, lastOK.ttl))
}

// linkDuring finds an adapter or Wi-Fi outage that overlapped a dropout
// (a few seconds' slack either side, since the two are noticed separately).
func (a *Analyser) linkDuring(start, end time.Time) *linkSpan {
	for i := len(a.links) - 1; i >= 0; i-- {
		l := a.links[i]
		e := l.end
		if e.IsZero() {
			e = end
		}
		if l.start.Before(end.Add(5*time.Second)) && e.After(start.Add(-5*time.Second)) {
			return l
		}
	}
	return nil
}

// targetRate is the share of seconds in [from, to) when at least one internet
// target answered.
func (a *Analyser) targetRate(from, to int64) (float64, int) {
	if to <= from {
		to = from + 1
	}
	n, up := 0, 0
	for t := from; t < to && t-from < histLen; t++ {
		seen, ok := false, false
		for _, p := range a.order {
			if p.kind != "target" {
				continue
			}
			i := t % histLen
			if p.histT[i] == t {
				seen = true
				if p.hist[i] == 1 {
					ok = true
				}
			}
		}
		if seen {
			n++
			if ok {
				up++
			}
		}
	}
	if n == 0 {
		return 1, 0
	}
	return float64(up) / float64(n), n
}
