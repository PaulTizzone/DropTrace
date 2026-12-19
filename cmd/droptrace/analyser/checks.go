// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/trigger"
)

// ---- DNS and TCP ----

// inetUp is the internet answering: no dropout, and no round missed in a row.
func (a *Analyser) inetUp() bool { return !a.inet.Down() && a.inet.Missed() == 0 }

func failedText(cs []logstore.Check) []string {
	var failed []string
	for _, c := range cs {
		if !c.OK {
			failed = append(failed, c.Label+" ("+c.Err+")")
		}
	}
	return failed
}

func (a *Analyser) dns(t time.Time, cs []logstore.Check) {
	a.dnsNow = lastChecks(cs)
	allFail, sysAll, otherOK, hasSys := true, true, false, false
	for _, c := range cs {
		a.dnsAcc.N++
		if c.OK {
			a.dnsAcc.OK++
			a.dnsMs += c.Ms
			allFail = false
		}
		server := ""
		if i := strings.LastIndex(c.Label, " via "); i >= 0 {
			server = c.Label[i+len(" via "):]
		}
		if server == "system" {
			hasSys = true
			if c.OK {
				sysAll = false
			}
		} else if c.OK {
			otherOK = true
		}
	}
	failed := failedText(cs)
	anyText := "DNS lookups working again"
	if len(failed) > 0 {
		anyText = fmt.Sprintf("%d of %d lookups failed: %s", len(failed), len(cs), strings.Join(failed, ", "))
	}
	a.Eng.Signal(t, config.WatchDNS, config.CondFails, len(failed) > 0, false, anyText)
	a.Eng.Signal(t, config.WatchDNS, config.CondAnyFails, len(failed) > 0, false, anyText)
	inetUp := a.inetUp()
	a.trackOutage(t, &a.dnsOut, allFail, inetUp, "dns", "DNS OUTAGE", "DNS outage",
		"every DNS lookup failed on every server",
		"Pings kept working, but every DNS lookup failed on every DNS server asked.")
	a.trackOutage(t, &a.dnsSysOut, hasSys && sysAll && otherOK, inetUp, "dns_system", "SYSTEM DNS FAILING", "Your usual DNS server failing",
		"lookups through this machine's normal DNS server failed, but public DNS servers answered",
		"Lookups through this machine's own DNS server failed, while the public DNS servers asked at the same time answered.")
}

// tcp is a set of TCP checks. Those during a dropout (every 2 seconds) only
// feed its verdict; the usual ones, every TCP_EVERY, are counted, watched by
// the rules and tracked as outages too. A set's line has the time its checks
// started, so a failure counts from then, but working again counts from when
// the connections opened (#98): a check that starts just before the connection
// comes back can take seconds to open.
func (a *Analyser) tcp(t time.Time, cs []logstore.Check, duringDropout bool) {
	allFail := true
	for _, c := range cs {
		allFail = allFail && !c.OK
	}
	firstOpen, allOpen := tcpOpened(t, cs)
	a.tcpHist = append(a.tcpHist, tcpSample{t: t.Unix(), ok: !allFail})
	if duringDropout {
		// The checks every 2 s during a dropout end a TCP outage at the first
		// that works, rather than at the next usual check (#74), and the
		// "any check fails" rule's event once every connection works.
		if !allFail && a.tcpOut.down && firstOpen.After(a.tcpOut.start) {
			a.trackTCP(firstOpen, false)
		}
		if len(failedText(cs)) == 0 {
			a.Eng.Signal(allOpen, config.WatchTCP, config.CondAnyFails, false, false, "TCP connections working again")
		}
		return
	}
	a.tcpNow = lastChecks(cs)
	for _, c := range cs {
		a.tcpAcc.N++
		if c.OK {
			a.tcpAcc.OK++
			a.tcpMs += c.Ms
		}
	}
	failed := failedText(cs)
	if len(failed) > 0 {
		a.Eng.Signal(t, config.WatchTCP, config.CondAnyFails, true, false,
			fmt.Sprintf("%d of %d connections failed: %s", len(failed), len(cs), strings.Join(failed, ", ")))
	} else {
		a.Eng.Signal(allOpen, config.WatchTCP, config.CondAnyFails, false, false, "TCP connections working again")
	}
	if allFail {
		a.trackTCP(t, true)
	} else {
		a.trackTCP(firstOpen, false)
	}
}

// tcpOpened is when the first of a set's connections opened, and when the last
// did: the set's start time plus each one's time, to the second, as the log's
// times are. With none open, both are t.
func tcpOpened(t time.Time, cs []logstore.Check) (first, last time.Time) {
	lo, hi := -1.0, 0.0
	for _, c := range cs {
		if !c.OK {
			continue
		}
		if lo < 0 || c.Ms < lo {
			lo = c.Ms
		}
		hi = max(hi, c.Ms)
	}
	if lo < 0 {
		return t, t
	}
	ms := func(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }
	return t.Add(ms(lo)).Truncate(time.Second), t.Add(ms(hi)).Truncate(time.Second)
}

func (a *Analyser) trackTCP(t time.Time, failing bool) {
	a.trackOutage(t, &a.tcpOut, failing, a.inetUp(), "tcp", "TCP FAILING", "TCP connections failing",
		"every TCP connection check failed",
		"Pings kept working, but every TCP connection check failed to open a connection.")
}

// trackOutage turns a condition that's on or off at each check into start and
// end events, noting when it happened during an internet dropout.
func (a *Analyser) trackOutage(t time.Time, o *outage, failing, inetUp bool, typ, logName, title, startDetail, verdictText string) {
	if failing && !o.down {
		o.down, o.start = true, t
		o.id = a.newID(typ, t)
		reason, suffix := "", ""
		if !inetUp {
			reason, suffix = "during-dropout", " (during an internet dropout)"
		}
		a.linef(t, "*** %s *** %s%s", logName, startDetail, suffix)
		if w, c := outageRule(typ); w != "" {
			a.Eng.Signal(t, w, c, true, false, startDetail+suffix)
		}
		a.event(t, logstore.Rec{Type: typ + "_start", ID: o.id, Start: t.Unix(), Title: title, Detail: startDetail, Reason: reason})
		return
	}
	if !failing && o.down {
		o.down = false
		d := t.Sub(o.start)
		v, layer, reason := verdictText, "", ""
		if r, _ := a.targetRate(o.start.Unix(), t.Unix()); r < 0.5 {
			v = "This happened during an internet dropout (most pings to the targets failed at the same time), so it isn't counted as a separate outage."
			reason = "during-dropout"
		} else {
			layer = typ
		}
		a.linef(t, "%s ENDED (lasted %s)", logName, human.Dur(d))
		if w, c := outageRule(typ); w != "" {
			a.Eng.Signal(t, w, c, false, false, human.LowerFirst(title)+" ended")
		}
		a.event(t, logstore.Rec{Type: typ, ID: o.id, Start: o.start.Unix(), End: t.Unix(), Dur: human.Round1(d.Seconds()), Title: title, Detail: startDetail, Verdict: v, Layer: layer, Reason: reason})
	}
}

// outageRule is the watch and condition an outage's rules use.
func outageRule(typ string) (string, string) {
	switch typ {
	case "dns":
		return config.WatchDNS, config.CondAllLookups
	case "dns_system":
		return config.WatchDNS, config.CondSystemFails
	case "tcp":
		return config.WatchTCP, config.CondFails
	case "tls":
		return config.WatchTLS, config.CondFails
	}
	return "", ""
}

// ---- public IP ----

func (a *Analyser) publicIP(t time.Time, ip, why string) {
	a.publicIPAfter(t, ip, why)
	text := "the public IP check works again"
	if why != "" {
		text = "the public IP check failed (" + why + ")"
	}
	a.Eng.Signal(t, config.WatchPublicIP, config.CondFails, why != "" && !a.inet.Down(), false, text)
	if why != "" {
		return
	}
	if a.PublicIP != "" && ip != a.PublicIP {
		d := fmt.Sprintf("from %s to %s", a.PublicIP, ip)
		a.linef(t, "PUBLIC IP CHANGED %s", d)
		a.Eng.Signal(t, config.WatchPublicIP, config.CondChanges, false, true, d)
		a.event(t, logstore.Rec{Type: "public_ip", Title: "Public IP changed", Detail: d,
			Verdict: "The public IP the checks saw changed. That happens when the connection to the ISP is set up again, and also when the ISP reassigns the address, or a VPN or a backup connection starts or stops."})
	}
	a.PublicIP, a.PublicIPAt = ip, t
}

// ---- traceroutes ----

func (a *Analyser) trace(t time.Time, tr logstore.RawTrace) {
	if tr.Reason == "public IP" {
		a.cgnat(t, tr)
		return
	}
	r := logstore.Rec{K: "e", U: t.Unix(), Type: "trace", ID: a.newID("trace", t), Reason: tr.Reason, Target: tr.Dst, Hops: tr.Hops, Title: "Traceroute (" + tr.Reason + ")", Detail: tr.Summary}
	a.lastTrace = &r
	a.event(t, r)
	switch tr.Reason {
	case "dropout":
		// The oldest internet dropout still waiting for its traceroute.
		for _, pd := range a.pending {
			if pd.evType == "dropout" && !pd.traceDone {
				pd.hops, pd.traceDone = tr.Hops, true
				if pd.ended {
					a.writeDropout(a.last, pd)
				}
				break
			}
		}
	case "scheduled", "startup":
		if a.inet.Down() {
			return
		}
		a.watchHops(tr.Hops)
		a.watching(tr.Hops)
		if len(tr.Hops) > 0 && tr.Hops[len(tr.Hops)-1].Reached {
			a.checkRoute(t, tr.Hops)
		}
	case "restored":
		// The engine watches its hops when none were (a startup traceroute
		// during a dropout found none).
		if !a.inet.Down() && trigger.WatchesHops(tr.Reason, a.hopsWatched) {
			a.watchHops(tr.Hops)
			a.watching(tr.Hops)
		}
	}
}

// watchHops follows the engine pointing hop monitoring at a traceroute's
// first hops: how many it watches decides how much of the route is compared.
func (a *Analyser) watchHops(hops []netprobe.Hop) {
	if a.cfg.HopCount == 0 {
		return
	}
	for _, h := range hops {
		if h.IP != "" {
			a.hopsWatched = trigger.HopLimit(a.cfg.HopAuto, a.cfg.HopCount, a.cfg.TraceMaxHops, a.gwIP, hops)
			return
		}
	}
}

func (a *Analyser) checkRoute(t time.Time, hops []netprobe.Hop) {
	n := max(a.hopsWatched, 3) + 3
	sig := make([]string, 0, n)
	for i := 0; i < n && i < len(hops); i++ {
		sig = append(sig, hops[i].IP)
	}
	if a.routeSig != nil {
		var changes []string
		for i := 0; i < len(sig) && i < len(a.routeSig); i++ {
			if sig[i] != "" && a.routeSig[i] != "" && sig[i] != a.routeSig[i] {
				changes = append(changes, fmt.Sprintf("hop %d %s → %s", i+1, a.routeSig[i], sig[i]))
			}
		}
		if len(changes) > 0 {
			d := strings.Join(changes, ", ")
			a.linef(t, "ROUTE CHANGED: %s", d)
			a.event(t, logstore.Rec{Type: "route", Title: "Route changed", Detail: d, Hops: hops})
			a.Eng.Signal(t, config.WatchRoute, config.CondChanges, false, true, d)
		}
	}
	// Keep known addresses for hops that were silent this time.
	for i := range sig {
		if sig[i] == "" && i < len(a.routeSig) {
			sig[i] = a.routeSig[i]
		}
	}
	a.routeSig = sig
}

// cgnat reads the traceroute to this connection's own public IP.
func (a *Analyser) cgnat(t time.Time, tr logstore.RawTrace) {
	pub := net.ParseIP(tr.Dst)
	if pub == nil {
		return
	}
	state, detail := trigger.ClassifyCGNAT(pub, a.gwIP, tr.Hops)
	if state == a.CGNAT && detail == a.CGNATDetail {
		return
	}
	was := a.CGNAT
	a.CGNAT, a.CGNATDetail = state, detail
	switch state {
	case "yes":
		a.linef(t, "CGNAT: %s", detail)
		a.event(t, logstore.Rec{Type: "cgnat", Title: "Public IP past your equipment (looks like CGNAT)", Detail: detail})
	case "no":
		a.linef(t, "NO CGNAT: %s", detail)
	default:
		if was != "" {
			a.linef(t, "CGNAT check: the trace to the public IP %s got no answer, so it can't tell", tr.Dst)
		}
	}
}

// ---- adapters, Wi-Fi and the clock ----

// link is an adapter (kind "adapter") or its Wi-Fi ("wifi") going down or
// coming back.
func (a *Analyser) link(t time.Time, kind, name string, up bool, detail string) {
	key := kind + ":" + name
	ls := a.linkDown[key]
	title := "Network adapter down: " + name
	if kind == "wifi" {
		title = "Wi-Fi disconnected: " + name
		a.wifi.name, a.wifi.connected = name, up
	}
	if !up {
		if ls != nil {
			return
		}
		ls = &linkSpan{name: name, kind: kind, start: t, detail: detail, id: a.newID(kind, t)}
		a.linkDown[key] = ls
		a.links = append(a.links, ls)
		if len(a.links) > 200 {
			a.links = a.links[len(a.links)-200:]
		}
		if kind == "wifi" {
			a.wifi.lastOff = t
		}
		a.event(t, logstore.Rec{Type: kind + "_start", ID: ls.id, Start: t.Unix(), Title: title, Target: name, Detail: detail})
		a.Eng.Signal(t, config.WatchAdapter, config.CondGoesDown, true, false, strings.TrimSpace(name+" "+paren(detail)))
		return
	}
	if ls == nil {
		return
	}
	ls.end = t
	delete(a.linkDown, key)
	d := t.Sub(ls.start)
	if kind == "wifi" && !a.wifi.lastOff.IsZero() {
		a.wifi.offSecs += int(t.Sub(a.wifi.lastOff).Seconds())
		a.wifi.lastOff = time.Time{}
	}
	a.event(t, logstore.Rec{Type: kind, ID: ls.id, Start: ls.start.Unix(), End: t.Unix(), Dur: human.Round1(d.Seconds()), Title: title, Target: name, Detail: ls.detail})
	if len(a.linkDown) == 0 {
		a.Eng.Signal(t, config.WatchAdapter, config.CondGoesDown, false, false, name+" connected again")
	}
}

func paren(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

// clockLine is the system clock's state: written at the start and when it
// changes.
func (a *Analyser) clockLine(t time.Time, synced bool, why string) {
	ok := 0
	if synced {
		ok = 1
	}
	if ok == 0 && a.clock != 0 {
		a.Eng.Signal(t, config.WatchSystem, config.CondClock, false, true, "the system clock isn't synchronised ("+why+")")
		a.event(t, logstore.Rec{Type: "clock", Title: "Clock not synchronised", Detail: platform.ClockAdvice(why)})
	}
	a.clock, a.clockWhy = ok, why
}
