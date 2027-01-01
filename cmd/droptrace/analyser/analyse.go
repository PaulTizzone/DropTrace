// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/trigger"
)

// The Analyser works out what was measured from the raw log alone
// (docs/log-format.md): dropouts and their verdicts, targets and the router
// going down, IPv6 dropouts, degraded minutes, DNS and TCP outages, public IP
// and route changes, CGNAT, adapters and Wi-Fi, the per-minute figures, and
// the rules' events and incidents. It takes the log's entries in the order
// they were written, so it gives the same results live (following the log as
// the engine writes it) and from the files later.
//
// Dropouts come from the shared trigger (package trigger) run over the PING
// lines: the same code the engine runs to decide when to measure more, so
// they're the dropouts its trigger lines record.

const histLen = 7200 // seconds of replies kept per probe, for verdicts

// Out is where the analyser's results go. Any of them can be nil.
type Out struct {
	Line func(t time.Time, text string) // a line for the events log
	Rec  func(r logstore.Rec)           // a minute ("m") or an event ("e"), for the dashboard and reports
	Note func(n Note)                   // an event the rules show: alerts, and the desktop apps' notifications
}

// Analyser follows one profile's raw log. It isn't safe for use by more than
// one goroutine at a time.
type Analyser struct {
	conf config.Config  // the analysis settings, with the measuring ones from the SETTINGS lines
	cfg  *config.Config // &conf: the rules engine shares it
	out  Out
	Eng  *RulesEngine
	Base *Baseline // the measured normal, for "auto" limits, with those it replaced

	refused *Unread   // entries are being skipped: they're in another log format
	skipped []Unread  // the stretches skipped since resetSkipped
	skipOn  bool      // the last entry was skipped: the next one skipped carries on its stretch
	active  bool      // entries since the last STOP: a START now means the monitor stopped without one
	last    time.Time // the latest entry's time
	Started time.Time // the last START

	pause       trigger.Pause
	resumed     time.Time // when monitoring last carried on after a pause
	gapFrom     time.Time // the last round before the last gap in the pings
	inet, inet6 dgroup
	probes      map[string]*probe // by slot: "t:IP", "t6:IP", "router", "hop2"
	order       []*probe          // the probes in the last PING line: router, hops, targets
	gwIP        net.IP
	gone        map[string]*probe // probes no longer pinged (or from the last run), kept for their reply history (#71)
	labels      map[string]string // target IP: its label (SETTINGS)
	hopsWatched int
	ids         map[string]int // event IDs given out this run, to keep them unique

	minute            int64 // the minute being added up (its start, Unix)
	inetAcc, inet6Acc acc
	held              []*heldMinute      // finished minutes waiting for a streak of misses to settle (#127)
	accs              map[string]*keyAcc // each probe key's pings this minute
	dnsAcc, tcpAcc    logstore.CheckStat
	dnsMs, tcpMs      float64
	wifi              wifiState

	Degraded           bool
	degStart           time.Time
	degWhy, degID      string
	dnsOut, dnsSysOut  outage
	tcpOut, tlsOut     outage
	tcpHist            []tcpSample
	links              []*linkSpan   // recent adapter and Wi-Fi outages, for verdicts
	traffic            []trafficAt   // the last TRAFFIC lines (#102)
	adapterNotes       []adapterNote // recent adapter errors, speed and address changes (#103, #104)
	linkDown           map[string]*linkSpan
	pending            []*pendingDrop // dropouts waiting for their traceroute or the public IP check after them
	ipAfterDrop        bool           // this run checks the public IP when a dropout ends (#92)
	PublicIP           string
	PublicIPAt         time.Time
	routeSig           []string
	CGNAT, CGNATDetail string           // "yes" or "no", "" when not known; what the check found
	clock              int              // 1 synchronised, 0 not, -1 not known
	clockWhy           string           // why not, when it isn't
	dnsNow, tcpNow     []logstore.Check // the latest checks (TCP_EVERY's, not a dropout's)
	tlsNow             []logstore.TLSCheck
	mtuNow             *MTULive       // the latest path MTU test
	mtuLast            int            // the largest size the last test that worked got through
	lastTrace          *logstore.Rec  // the latest traceroute, but the CGNAT check's
	hopTrace           []netprobe.Hop // the traceroute the watched hops came from

	DropoutsTotal    int     // internet dropouts ended since the monitor started
	DropoutSecsTotal float64 // and how long they lasted
	noteSeq          int64
}

// New makes an analyser with these analysis settings (the rules, the
// limits). The measuring settings come from the log's SETTINGS lines; until
// one is read, cfg's own are used.
func New(cfg *config.Config, base *Baseline, out Out) *Analyser {
	a := &Analyser{conf: *cfg, out: out, Base: base}
	a.cfg = &a.conf
	a.labels = map[string]string{}
	for _, t := range append(append(append([]config.Target(nil), cfg.Targets...), cfg.Targets6...), cfg.LanAddrs...) {
		a.labels[t.IP.String()] = t.Label
	}
	a.resetRun(time.Time{})
	return a
}

// resetRun starts afresh for a monitor that's starting: everything but the
// public IP, the route and the probes' reply history, which carry on from one
// run to the next. A restart (after every settings change and update) doesn't
// change the network, and a verdict soon after it needs the 10 minutes of
// replies before the dropout (#71); the history is timestamped, so only
// replies that really were in those 10 minutes count.
func (a *Analyser) resetRun(t time.Time) {
	a.Started = t
	a.pause = trigger.Pause{Every: a.cfg.PingEvery}
	a.resumed, a.gapFrom = time.Time{}, time.Time{}
	a.inet = dgroup{evType: "dropout"}
	a.inet6 = dgroup{evType: "ipv6"}
	if a.gone == nil {
		a.gone = map[string]*probe{}
	}
	for slot, p := range a.probes {
		p.st.Clear()
		p.now = recent{}
		a.gone[slot] = p
	}
	a.probes, a.order, a.gwIP, a.hopsWatched = map[string]*probe{}, nil, nil, 0
	a.ids = map[string]int{}
	a.minute = 0
	if !t.IsZero() {
		a.minute = t.Unix() / 60 * 60
	}
	a.inetAcc, a.inet6Acc, a.held = acc{}, acc{}, nil
	a.accs = map[string]*keyAcc{}
	a.dnsAcc, a.tcpAcc, a.dnsMs, a.tcpMs = logstore.CheckStat{}, logstore.CheckStat{}, 0, 0
	a.wifi = wifiState{}
	a.Degraded, a.degWhy, a.degID = false, "", ""
	a.dnsOut, a.dnsSysOut, a.tcpOut, a.tlsOut = outage{}, outage{}, outage{}, outage{}
	a.tcpHist, a.links, a.linkDown, a.pending = nil, nil, map[string]*linkSpan{}, nil
	a.CGNAT, a.CGNATDetail, a.clock, a.clockWhy = "", "", -1, ""
	a.dnsNow, a.tcpNow, a.tlsNow, a.lastTrace, a.hopTrace = nil, nil, nil, nil, nil
	a.DropoutsTotal, a.DropoutSecsTotal = 0, 0
	a.Eng = NewRulesEngine(a.cfg, RulesOut{
		Line:  a.line,
		Shown: a.shown,
		Incident: func(t time.Time, r logstore.Rec) {
			r.K, r.U = "e", t.Unix()
			a.rec(r)
		},
	})
	a.Eng.Base = a.Base.At(t.Unix())
}

// SetBaseline changes the baseline, with its history, that the rules' "auto"
// limits come from. Each entry is judged by the one in force at its time.
func (a *Analyser) SetBaseline(b *Baseline) { a.Base = b }

// Skipped is what was left out since resetSkipped: the stretches of the log
// in a format this version doesn't read, oldest first.
func (a *Analyser) Skipped() []Unread { return append([]Unread(nil), a.skipped...) }

func (a *Analyser) resetSkipped() { a.skipped = nil }

// skip notes an entry left out, when it is.
func (a *Analyser) skip(t time.Time) bool {
	if a.refused == nil {
		a.skipOn = false
		return false
	}
	u := t.Unix()
	if n := len(a.skipped); a.skipOn && n > 0 && a.skipped[n-1].Format == a.refused.Format && a.skipped[n-1].By == a.refused.By {
		a.skipped[n-1].To = max(a.skipped[n-1].To, u)
	} else {
		s := *a.refused
		s.From, s.To = u, u
		a.skipped = append(a.skipped, s)
	}
	a.skipOn = true
	return true
}

// Last is the time of the latest entry read.
func (a *Analyser) Last() time.Time { return a.last }

// ---- output ----

func (a *Analyser) line(t time.Time, text string) {
	if a.out.Line != nil {
		a.out.Line(t, text)
	}
}

func (a *Analyser) linef(t time.Time, format string, args ...any) {
	a.line(t, fmt.Sprintf(format, args...))
}

func (a *Analyser) rec(r logstore.Rec) {
	if a.out.Rec != nil {
		a.out.Rec(r)
	}
}

// event gives out an event record, dated t.
func (a *Analyser) event(t time.Time, r logstore.Rec) {
	r.K, r.U = "e", t.Unix()
	a.rec(r)
}

// newID makes an event's ID from its kind and when it started: the same
// whenever the log is read, live or later.
func (a *Analyser) newID(prefix string, t time.Time) string {
	id := prefix + "-" + strconv.FormatInt(t.Unix(), 10)
	n := a.ids[id]
	a.ids[id] = n + 1
	if n > 0 {
		id += "-" + strconv.Itoa(n+1)
	}
	return id
}

// shown turns an event the rules show into an alert note. DNS, TCP and public
// IP problems during a dropout are side effects of it, so they never alert.
func (a *Analyser) shown(t time.Time, r config.Rule, s Subject, key string, step logstore.IncStep) {
	side := a.inet.Down() && (r.Watch.Kind == config.WatchDNS || r.Watch.Kind == config.WatchTCP || r.Watch.Kind == config.WatchTLS || r.Watch.Kind == config.WatchPublicIP)
	a.noteSeq = max(a.noteSeq+1, t.UnixMilli()) // a restart can't reuse numbers the desktop app has seen
	if a.out.Note != nil {
		a.out.Note(Note{Seq: a.noteSeq, T: step.T, Key: key, Rule: r.Key, Sev: step.Sev, Title: step.Title, Detail: step.Detail, End: step.End, Alert: r.Alert, Side: side})
	}
}

// ---- reading the log ----

// Feed takes the log's next entry.
func (a *Analyser) Feed(e logstore.RawEntry) {
	switch e.Kind {
	case "DROPTRACE":
		h, err := logstore.ParseHeader(e.Text)
		if err == nil {
			a.checkFormat(h.Format, h.Version, h.Edition)
		}
		a.skip(e.T)
		return
	case "START":
		ver, ed, f, err := logstore.ParseStart(e.Text)
		if err != nil {
			return
		}
		if a.checkFormat(f, ver, ed); a.skip(e.T) {
			return
		}
		a.start(e.T, ver) // before seen: a run killed before it ends at the last entry
		a.seen(e.T)
		return
	case "":
		// The first line of log format 2 (the withdrawn test releases and the scripts), whose
		// other lines can look like this format's.
		if m := monitorStartedRe.FindStringSubmatch(e.Text); m != nil {
			f, _ := strconv.Atoi(m[3])
			a.checkFormat(f, m[1], m[2])
		}
	}
	if a.skip(e.T) {
		return
	}
	a.seen(e.T)
	if a.active && a.pause.Gap(e.T) > 0 && !a.pause.Last().Equal(a.gapFrom) {
		// No pings ran for long enough to be a pause. This can be any entry:
		// a check can be written before the first round after it.
		a.gapFrom = a.pause.Last()
		a.paused(e.T)
	}
	switch e.Kind {
	case "SETTINGS":
		a.settings(logstore.ParseSettings(e.Text))
	case "STOP":
		ran, _ := logstore.ParseStop(e.Text)
		a.stop(e.T, ran)
	case "PING":
		if rs, err := logstore.ParsePing(e.Text); err == nil {
			a.ping(e.T, rs)
		}
	case "DROPOUT DETECTED":
		// The dropout started on the PING line just before this one. Its
		// verdict waits for the traceroute the engine says it started.
		if pd := a.inet.pend; pd != nil && !pd.ended && logstore.DropoutStarted(e.Text) {
			pd.traceDone = false
		}
	case "TRACEROUTE":
		if tr, err := logstore.ParseTrace(e); err == nil {
			a.trace(e.T, tr)
		}
	case "DNS":
		if cs, err := logstore.ParseChecks(e.Text); err == nil && !a.overPause(e.T) {
			a.dns(e.T, cs)
		}
	case "TCP":
		text, dropout := logstore.CutDropout(e.Text)
		if cs, err := logstore.ParseChecks(text); err == nil && !a.overPause(e.T) {
			a.tcp(e.T, cs, dropout)
		}
	case "TLS":
		if cs, err := logstore.ParseTLS(e.Text); err == nil && !a.overPause(e.T) {
			a.tls(e.T, cs)
		}
	case "MTU":
		if r, err := logstore.ParseMTU(e.Text); err == nil {
			a.mtu(e.T, r)
		}
	case "PUBLIC IP":
		if ip, why, err := logstore.ParsePublicIP(e.Text); err == nil && (why == "" || !a.overPause(e.T)) {
			a.publicIP(e.T, ip, why)
		}
	case "ROUTER":
		if ip, _, err := logstore.ParseRouter(e.Text); err == nil {
			a.gwIP = net.ParseIP(ip)
		}
	case "CLOCK":
		if ok, why, err := logstore.ParseClock(e.Text); err == nil {
			a.clockLine(e.T, ok, why)
		}
	case "SLEEP":
		a.sleep(e.T)
	case "RESUME":
		a.resume(e.T)
	case "ADAPTER":
		if h, err := logstore.ParseAdapterHealth(e.Text); err == nil {
			a.adapterHealth(e.T, h)
		} else if name, up, detail, err := logstore.ParseAdapter(e.Text); err == nil {
			a.link(e.T, "adapter", name, up, detail)
		}
	case "WIFI":
		if name, conn, q, err := logstore.ParseWifi(e.Text); err == nil {
			if q > 0 {
				a.wifi.name, a.wifi.quality, a.wifi.connected = name, q, true
			} else {
				a.link(e.T, "wifi", name, conn, "")
			}
		}
	case "TRAFFIC":
		if tr, err := logstore.ParseTraffic(e.Text); err == nil {
			a.trafficLine(e.T, tr)
		}
	case "ADDRESS":
		if ad, err := logstore.ParseAddress(e.Text); err == nil {
			a.address(e.T, ad)
		}
	case "SPEEDTEST":
		if r, err := logstore.ParseSpeedTest(e.Text); err == nil {
			r.At = e.T.Unix()
			a.event(e.T, logstore.Rec{ID: fmt.Sprintf("speed-%d", r.At), Type: "speedtest", Title: "Speed test", Detail: r.Summary(), Speed: r})
		} else if m, err := logstore.ParseSpeedMissed(e.Text); err == nil {
			m.At = e.T.Unix()
			title := "Scheduled speed test not run"
			if m.Started {
				title = "Scheduled speed test not finished"
			}
			a.event(e.T, logstore.Rec{ID: fmt.Sprintf("speed-missed-%d", m.At), Type: "speedtest", Title: title, Detail: m.Text(), Missed: &m})
		}
	}
}

func (a *Analyser) seen(t time.Time) {
	a.Eng.Base = a.Base.At(t.Unix())
	if t.After(a.last) {
		a.last = t
	}
}

// checkFormat skips what follows when it's from another log format.
func (a *Analyser) checkFormat(format int, version, edition string) {
	a.refused = nil
	if format != config.LogFormat {
		by := "DropTrace " + version
		if edition != "" {
			by += ", " + edition
		}
		a.refused = &Unread{Format: format, By: by}
	}
}

func (a *Analyser) settings(s logstore.RawSettings) {
	c := a.cfg
	if len(s.Targets) > 0 {
		c.Targets = nil
		for _, t := range s.Targets {
			if tg, ok := parseTarget(t); ok {
				c.Targets = append(c.Targets, tg)
				a.labels[tg.IP.String()] = tg.Label
			}
		}
	}
	c.Targets6 = nil
	for _, t := range s.Targets6 {
		if tg, ok := parseTarget(t); ok {
			c.Targets6 = append(c.Targets6, tg)
			a.labels[tg.IP.String()] = tg.Label
		}
	}
	c.LanAddrs = nil
	for _, t := range s.Lan {
		if tg, ok := parseTarget(t); ok {
			c.LanAddrs = append(c.LanAddrs, tg)
			a.labels[tg.IP.String()] = tg.Label
		}
	}
	if s.PingEvery > 0 {
		c.PingEvery = time.Duration(s.PingEvery * float64(time.Second))
		a.pause.Every = c.PingEvery
	}
	if s.PingTimeout > 0 {
		c.PingTimeout = time.Duration(s.PingTimeout * float64(time.Second))
	}
	if s.DropAfter > 0 {
		c.DropAfter = s.DropAfter
	}
	if s.TraceMaxHops > 0 {
		c.TraceMaxHops = s.TraceMaxHops
	}
	// A run whose SETTINGS line says the public IP is checked has a check
	// after each dropout (#92).
	a.ipAfterDrop = s.PublicIP != "" && s.PublicIP != "off"
	switch s.Hops {
	case "":
	case "off":
		c.HopCount = 0
	case "auto":
		c.HopAuto = true
		if c.HopCount == 0 {
			c.HopCount = 1
		}
	default:
		if n, err := strconv.Atoi(s.Hops); err == nil {
			c.HopAuto, c.HopCount = false, n
		}
	}
}

// parseTarget reads "8.8.8.8 (Google)".
func parseTarget(s string) (config.Target, bool) {
	ip, label, _ := strings.Cut(s, " ")
	t := config.Target{IP: net.ParseIP(ip), Label: strings.TrimSuffix(strings.TrimPrefix(label, "("), ")")}
	return t, t.IP != nil
}

// ---- the monitor starting and stopping ----

func (a *Analyser) start(t time.Time, version string) {
	if a.active {
		// No STOP after the last entries: the monitor was killed, or the
		// computer lost power. What was going on ends where the log does.
		a.linef(a.last, "LOG ENDS at %s with no STOP line: the monitor stopped without saying so (it was killed, or the computer lost power)", a.last.Format("15:04:05"))
		a.closeRun(a.last, "")
	}
	a.resetRun(t)
	a.active = true
	a.event(t, logstore.Rec{Type: "monitor", Title: "Monitor started", Detail: "version " + version})
	a.Eng.Signal(t, config.WatchSystem, config.CondMonitorStart, false, true, "monitor started (version "+version+")")
}

func (a *Analyser) stop(t time.Time, ran string) {
	a.closeRun(t, ran)
	a.active = false
}

// closeRun ends whatever is still going: at a STOP line (ran is how long the
// monitor ran), or where the log ends without one (ran is "").
func (a *Analyser) closeRun(t time.Time, ran string) {
	killed := ran == ""
	note, ended := " (the monitor stopped while it was down)", "Ended because the monitor stopped."
	if killed {
		note, ended = " (the log ends while it was down: the monitor stopped without a STOP line)", "Ended where the log ends: the monitor stopped without a STOP line."
	}
	for _, g := range []*dgroup{&a.inet, &a.inet6} {
		if g.Down() {
			a.endDropout(t, g, note, nil)
		}
	}
	for _, pd := range append([]*pendingDrop(nil), a.pending...) {
		pd.traceDone, pd.ipWait = true, false
		a.writeDropout(t, pd)
	}
	a.endRest(t, "", ended)
	a.Eng.Tick(t, true)
	a.shortMisses()
	a.flushMinute(t)
	a.releaseMinutes()
	detail := "the log ends at " + t.Format("15:04:05") + " with no STOP line"
	if !killed {
		detail = "ran for " + ran
		a.Eng.Signal(t, config.WatchSystem, config.CondMonitorStart, false, true, "monitor stopped ("+detail+")")
	}
	a.event(t, logstore.Rec{Type: "monitor", Title: "Monitor stopped", Detail: detail})
}

// endRest ends whatever is still going besides dropouts, when the monitor
// stops or pauses: ended is what the outages' records say, note goes on the
// lines for the router and targets.
func (a *Analyser) endRest(t time.Time, note, ended string) {
	a.trackOutage(later(t, a.dnsOut.start), &a.dnsOut, false, true, "dns", "DNS OUTAGE", "DNS outage", "every DNS lookup failed on every server", ended)
	a.trackOutage(later(t, a.dnsSysOut.start), &a.dnsSysOut, false, true, "dns_system", "SYSTEM DNS FAILING", "Your usual DNS server failing", "lookups through this machine's normal DNS server failed", ended)
	a.trackOutage(later(t, a.tcpOut.start), &a.tcpOut, false, true, "tcp", "TCP FAILING", "TCP connections failing", "every TCP connection check failed", ended)
	a.trackOutage(later(t, a.tlsOut.start), &a.tlsOut, false, true, "tls", "TLS FAILING", "TLS handshakes failing", "connections opened, but no TLS handshake completed", ended)
	if a.Degraded {
		a.Degraded = false
		a.event(t, logstore.Rec{Type: "degraded", ID: a.degID, Start: a.degStart.Unix(), End: t.Unix(), Dur: t.Sub(a.degStart).Seconds(), Title: "Degraded connection", Detail: a.degWhy})
	}
	for _, p := range a.order {
		if p.st.Down() {
			since := p.st.Since()
			p.st.Clear()
			a.singleEnded(t, p, since, note)
		}
	}
}

// ---- pings ----

// ping is a round: each probe's reply, in the PING line's order.
func (a *Analyser) ping(t time.Time, rs []logstore.Reply) {
	a.active = true
	a.publicIPGaveUp(t)
	minute := t.Unix() / 60 * 60
	if minute != a.minute {
		a.flushMinute(time.Unix(minute, 0))
		a.minute = minute
	}
	ps := a.probesFor(rs)
	a.wifi.sample()
	for i, r := range rs {
		ps[i].now.add(r.Fail == "", r.RTT)
	}

	anyOK := false
	for i, r := range rs {
		if r.Fail == "" && (ps[i].kind == "target" || ps[i].kind == "target6") {
			anyOK = true
		}
	}
	o := a.pause.Round(t, anyOK) // Feed has seen to a gap before it
	if o.Back {
		a.line(t, "Network back after waking up")
	}
	if !o.Counts {
		return // asleep, or still reconnecting after waking up: these misses don't count
	}
	sec := t.Unix()
	for i, r := range rs {
		ok := r.Fail == ""
		ps[i].record(sec, ok)
		a.accFor(ps[i]).Add(ok, r.RTT)
	}
	a.group(t, &a.inet, "target", ps, rs, &a.inetAcc)
	a.group(t, &a.inet6, "target6", ps, rs, &a.inet6Acc)
	if len(a.inet.short) == 0 && len(a.inet6.short) == 0 {
		a.releaseMinutes()
	}
	for i, p := range ps {
		if p.kind == "gateway" {
			a.single(t, p, rs[i].Fail == "")
		}
	}
	a.feedRules(t, ps, rs)
}

// probesFor finds each reply's probe, following the router and the hops to
// new addresses, and forgets probes no longer pinged.
func (a *Analyser) probesFor(rs []logstore.Reply) []*probe {
	ps := make([]*probe, len(rs))
	in := map[string]bool{}
	for i, r := range rs {
		ip := net.ParseIP(r.IP)
		slot, kind, ttl := "t:"+ip.String(), "target", 0
		switch {
		case r.Probe == "router":
			slot, kind = "router", "gateway"
		case r.Probe == "lan":
			slot, kind = "l:"+ip.String(), "lan"
		case strings.HasPrefix(r.Probe, "hop"):
			ttl, _ = strconv.Atoi(r.Probe[3:])
			slot, kind = r.Probe, "hop"
		case ip.To4() == nil:
			slot, kind = "t6:"+ip.String(), "target6"
		}
		p := a.probes[slot]
		if p == nil {
			if p = a.gone[slot]; p != nil {
				// Back again (after a restart, or a hop found again): its
				// history still counts for verdicts.
				delete(a.gone, slot)
				if p.kind == "gateway" && p.ip.Equal(ip) {
					a.gwIP = ip
				}
			} else {
				p = &probe{kind: kind, ttl: ttl}
			}
			a.probes[slot] = p
		}
		if !p.ip.Equal(ip) {
			a.readdress(p, ip)
		}
		ps[i], in[slot] = p, true
	}
	for slot, p := range a.probes {
		if !in[slot] {
			delete(a.probes, slot)
			p.st.Clear()
			p.now = recent{}
			a.gone[slot] = p
		}
	}
	a.order = append(a.order[:0], ps...)
	order := map[string]int{"gateway": 0, "lan": 1, "hop": 2, "target": 3, "target6": 4}
	sort.SliceStable(a.order, func(i, j int) bool {
		pi, pj := a.order[i], a.order[j]
		if order[pi.kind] != order[pj.kind] {
			return order[pi.kind] < order[pj.kind]
		}
		return pi.ttl < pj.ttl
	})
	return ps
}

// readdress points a probe at a new address. A new router starts with no
// history. A new address at the same hop (load-balanced ISP routers often
// take turns) keeps the hop's reply history, so it stays usable for
// verdicts; per-minute figures and baseline limits follow the address (the
// key).
func (a *Analyser) readdress(p *probe, ip net.IP) {
	had := p.ip != nil
	p.ip = ip
	if had {
		p.now = recent{} // a new address starts a new sparkline
	}
	switch p.kind {
	case "gateway":
		if had {
			p.hist, p.histT = [histLen]int8{}, [histLen]int64{}
			p.st.Clear()
		}
		p.key, p.label = "g:"+ip.String(), "your router"
		a.gwIP = ip
	case "hop":
		p.st.Forget()
		p.key = fmt.Sprintf("h%d:%s", p.ttl, ip)
		switch {
		case a.gwIP != nil && ip.Equal(a.gwIP):
			p.label = "your router"
		case netprobe.IsCGNAT(ip.String()):
			p.label = "shared range"
		case ip.IsPrivate():
			p.label = "private"
		default:
			p.label = ""
		}
	case "lan":
		p.key, p.label = "l:"+ip.String(), a.labels[ip.String()]
	case "target6":
		p.key, p.label = "t6:"+ip.String(), a.labels[ip.String()]
	default:
		p.key, p.label = "t:"+ip.String(), a.labels[ip.String()]
	}
}

func (a *Analyser) accFor(p *probe) *acc {
	k := a.accs[p.key]
	if k == nil {
		k = &keyAcc{kind: p.kind}
		a.accs[p.key] = k
	}
	k.label = p.label
	if p.kind == "hop" {
		k.label = fmt.Sprintf("hop %d", p.ttl)
		if p.label != "" {
			k.label += " · " + p.label
		}
	}
	return &k.acc
}

// paused is a pause in the pings: the computer going to sleep at now, or the
// first entry (at now) after no pings ran for a while. Nothing was measured
// in it, so whatever was going on ends at the last ping before it (#125), and
// misses too few to be a dropout are packet loss (#127). After it a.pause waits up to a minute for
// the network; anything still down then is new.
func (a *Analyser) paused(now time.Time) {
	t := a.pause.Last()
	if t.IsZero() {
		t = now // no pings yet
	}
	const note = " (monitoring paused while it was down)"
	for _, g := range []*dgroup{&a.inet, &a.inet6} {
		if g.Down() {
			if g.pend != nil {
				g.pend.paused = true
			}
			a.endDropout(t, g, note, nil)
		}
	}
	for _, pd := range append([]*pendingDrop(nil), a.pending...) {
		// A public IP check now isn't the one after the dropout. Its
		// traceroute can still come: the computer may have slept during it.
		if pd.ipWait = false; pd.traceDone {
			a.writeDropout(t, pd)
		} else {
			a.dropoutEnded(t, pd)
		}
	}
	a.shortMisses()
	if now.Unix()/60*60 != a.minute || a.pause.Asleep() {
		a.flushMinute(t)
		a.minute = 0
	}
	a.releaseMinutes()
	a.endRest(t, note, "Ended because monitoring paused (the last ping was at "+t.Format("15:04:05")+").")
	a.Eng.Pause(t)
	a.resumed = now
	a.inet.Forget()
	a.inet6.Forget()
	for _, p := range a.probes {
		p.st.Forget()
	}
}

// overPause says whether a check that started at t ran into a pause: its
// result says nothing about the connection, and would date a failure from
// before the pause.
func (a *Analyser) overPause(t time.Time) bool { return a.pause.Asleep() || t.Before(a.resumed) }

// feedRules gives the rules this round's pings: each probe, and the
// internet and IPv6 as a whole.
func (a *Analyser) feedRules(t time.Time, ps []*probe, rs []logstore.Reply) {
	var v4, v6 []Sample
	allFail := true
	type fed struct {
		s Subject
		x Sample
	}
	var each []fed
	for i, r := range rs {
		p, ok := ps[i], r.Fail == ""
		x := a.Eng.ProbeSample(p.key, ok, r.RTT)
		each = append(each, fed{Subject{Key: p.key, Name: p.name(), Kind: p.kind, IP: p.ip, TTL: p.ttl}, x})
		switch p.kind {
		case "target":
			v4 = append(v4, x)
			allFail = allFail && !ok
		case "target6":
			v6 = append(v6, x)
		}
	}
	allFail = allFail && len(v4) > 0
	down := a.inet.Down()
	if len(v4) > 0 {
		a.Eng.Ping(t, Subject{Key: "internet", Name: "internet", Kind: "internet"}, GroupSample(v4), down, allFail)
	}
	if len(v6) > 0 {
		a.Eng.Ping(t, Subject{Key: "ipv6", Name: "IPv6", Kind: "ipv6"}, GroupSample(v6), down, false)
	}
	for _, f := range each {
		a.Eng.Ping(t, f.s, f.x, down, allFail)
	}
	a.Eng.Tick(t, false)
}

// group works out dropouts for a set of targets: a dropout is only declared
// when every target in the set misses DropAfter rounds in a row. Fewer than
// that are packet loss, once an answer (or the end of the pings) settles it
// (#127): only a dropout is time down.
func (a *Analyser) group(t time.Time, g *dgroup, kind string, ps []*probe, rs []logstore.Reply, ga *acc) {
	var members []int
	allFail := true
	for i, p := range ps {
		if p.kind == kind {
			members = append(members, i)
			allFail = allFail && rs[i].Fail != ""
		}
	}
	if len(members) == 0 {
		return
	}
	g.After = a.cfg.DropAfter
	started, ended := g.Round(t, !allFail)
	if allFail {
		switch {
		case started:
			g.short = nil
			a.startDropout(t, g)
		case !g.Down():
			g.short = append(g.short, shortMiss{t.Unix(), len(members)})
		}
		return
	}
	// At least one target answered: the connection is up.
	a.lose(g, ga)
	var back []string
	for _, i := range members {
		ga.Add(rs[i].Fail == "", rs[i].RTT)
		if rs[i].Fail == "" {
			back = append(back, ps[i].ip.String())
		}
	}
	if ended {
		a.endDropout(t, g, "", back)
	}
	for _, i := range members {
		a.single(t, ps[i], rs[i].Fail == "")
	}
}

// single follows one target (or the router) going down and up while the
// rest of the connection works.
func (a *Analyser) single(t time.Time, p *probe, ok bool) {
	p.st.After = a.cfg.DropAfter
	since := p.st.Since()
	started, ended := p.st.Round(t, ok)
	switch {
	case ended:
		a.singleEnded(t, p, since, "")
	case started:
		since = p.st.Since()
		id := p.key + "-" + strconv.FormatInt(since.Unix(), 10)
		if p.kind == "gateway" {
			a.linef(t, "*** GATEWAY DOWN *** %s stopped answering (%d missed in a row)", p.name(), p.st.Missed())
			a.event(t, logstore.Rec{Type: "gateway_start", ID: id, Start: since.Unix(), Title: "Router stopped answering", Target: p.name()})
		} else {
			a.linef(t, "TARGET DOWN %s (%d missed in a row; other targets still answering)", p.name(), p.st.Missed())
			a.event(t, logstore.Rec{Type: "target_start", ID: id, Start: since.Unix(), Title: "Target unreachable: " + p.name(), Target: p.name()})
		}
	}
}

// singleEnded gives out the end of a target or the router being down since
// then. note says when it wasn't an answer that ended it.
func (a *Analyser) singleEnded(t time.Time, p *probe, since time.Time, note string) {
	what, typ, title := "TARGET UP", "target", "Target unreachable: "+p.name()
	if p.kind == "gateway" {
		what, typ, title = "GATEWAY UP", "gateway", "Router stopped answering"
	}
	if note != "" {
		what = strings.Replace(what, " UP", " DOWN ENDED", 1) // it didn't answer
	}
	d := t.Sub(since)
	a.linef(t, "%s %s (down for %s)%s", what, p.name(), human.Dur(d), note)
	a.event(t, logstore.Rec{Type: typ, ID: p.key + "-" + strconv.FormatInt(since.Unix(), 10), Start: since.Unix(), End: t.Unix(), Dur: d.Seconds(), Title: title, Target: p.name()})
}

// ---- dropouts ----

func (a *Analyser) startDropout(t time.Time, g *dgroup) {
	g.spans = append(g.spans, downSpan{from: g.Since().Unix()})
	g.id = a.newID(g.evType, g.Since())
	title, group := "Internet dropout", "internet"
	pd := &pendingDrop{id: g.id, start: g.Since(), evType: g.evType, traceDone: true}
	if g.evType == "dropout" {
		pd.ipBefore, pd.ipBeforeAt = a.PublicIP, a.PublicIPAt
	}
	if g.evType == "ipv6" {
		title, group = "IPv6 dropout", "ipv6"
		a.linef(t, "*** IPV6 DROPOUT DETECTED *** (first missed ping at %s; none of the IPv6 targets answered)", g.Since().Format("15:04:05"))
	}
	a.event(t, logstore.Rec{Type: g.evType + "_start", ID: g.id, Start: g.Since().Unix(), Title: title})
	g.pend = pd
	a.pending = append(a.pending, pd)
	a.Eng.Dropout(t, group, g.Since())
	// Targets down on their own are in the dropout now.
	kind := map[string]string{"dropout": "target", "ipv6": "target6"}[g.evType]
	for _, p := range a.order {
		if p.kind == kind {
			p.st.Clear()
		}
	}
}

// endDropout ends a dropout: back are the targets that answered again; note
// says when it ended because the monitor stopped or paused.
func (a *Analyser) endDropout(t time.Time, g *dgroup, note string, back []string) {
	pd := g.pend
	start := g.Since()
	g.Clear()
	if n := len(g.spans); n > 0 {
		g.spans[n-1].to = t.Unix()
	}
	d := t.Sub(start)
	if pd == nil {
		return
	}
	g.pend = nil
	pd.end, pd.ended = t, true
	until := t
	if pd.paused {
		until = t.Add(time.Second) // the last round was missed too
	}
	pd.verdict = a.verdict(g.evType, start, until)
	if g.evType == "dropout" {
		a.DropoutsTotal++
		a.DropoutSecsTotal += d.Seconds()
	} else {
		what := "IPV6 RESTORED"
		if pd.paused {
			what = "IPV6 DROPOUT ENDED" // no target answered
		}
		a.linef(t, "*** %s *** (down for %s)%s", what, human.Dur(d), note)
	}
	a.linef(t, "VERDICT %s dropout from %s, down for %s%s: %s (evidence: %s)", map[string]string{"dropout": "internet", "ipv6": "IPv6"}[g.evType],
		start.Format("15:04:05"), human.Dur(d), note, pd.verdict.Text, pd.verdict.Evidence)
	// The engine checks the public IP as soon as the connection is back
	// (#92): the dropout waits for that check, as for its traceroute.
	pd.ipWait = g.evType == "dropout" && note == "" && a.ipAfterDrop
	if pd.traceDone {
		a.writeDropout(t, pd)
	}
}

// publicIPWait is how long an ended dropout waits for the public IP check
// after it: a check under way when the connection came back finishes first,
// and each address the check asks can take 10 s.
const publicIPWait = 90 * time.Second

// publicIPAfter gives the first public IP check after a dropout ended to the
// dropouts waiting for it. A check that started during the dropout doesn't
// count.
func (a *Analyser) publicIPAfter(t time.Time, ip, why string) {
	for _, pd := range append([]*pendingDrop(nil), a.pending...) {
		if !pd.ipWait || !pd.ended || t.Before(pd.end) {
			continue
		}
		pd.ipWait, pd.ipGot, pd.ipAfter, pd.ipAfterAt, pd.ipWhy = false, true, ip, t, why
		if pd.traceDone {
			a.writeDropout(t, pd)
		}
	}
}

// publicIPGaveUp stops waiting for a public IP check that didn't come (an
// older version's log, or the check stuck).
func (a *Analyser) publicIPGaveUp(t time.Time) {
	for _, pd := range append([]*pendingDrop(nil), a.pending...) {
		if pd.ipWait && pd.ended && t.Sub(pd.end) > publicIPWait {
			pd.ipWait = false
			if pd.traceDone {
				a.writeDropout(t, pd)
			}
		}
	}
}

// publicIPText says what the public IP checks either side of a dropout
// found, or "" when there was no check after it.
func (pd *pendingDrop) publicIPText() string {
	if !pd.ipGot {
		return ""
	}
	before := ""
	if pd.ipBefore != "" {
		before = fmt.Sprintf("%s before (checked %s)", pd.ipBefore, pd.ipBeforeAt.Format("15:04:05"))
	}
	switch {
	case pd.ipWhy != "" && before != "":
		return "public IP " + before + "; the check after it failed (" + pd.ipWhy + ")"
	case pd.ipWhy != "":
		return "the public IP check after it failed (" + pd.ipWhy + ")"
	case before == "":
		return fmt.Sprintf("public IP %s after (checked %s)", pd.ipAfter, pd.ipAfterAt.Format("15:04:05"))
	case pd.ipAfter == pd.ipBefore:
		return fmt.Sprintf("public IP %s, unchanged after (checked %s)", before, pd.ipAfterAt.Format("15:04:05"))
	}
	return fmt.Sprintf("public IP %s, %s after (checked %s)", before, pd.ipAfter, pd.ipAfterAt.Format("15:04:05"))
}

// writeDropout tells the rules engine a dropout has ended once its
// traceroute is in, and gives out its record once the public IP check after
// it is in too (#92), or wasn't run.
func (a *Analyser) writeDropout(t time.Time, pd *pendingDrop) {
	if pd.ipWait && pd.ended {
		a.dropoutEnded(t, pd)
		return
	}
	for i, p := range a.pending {
		if p == pd {
			a.pending = append(a.pending[:i], a.pending[i+1:]...)
			break
		}
	}
	v := pd.verdict
	if ip := pd.publicIPText(); ip != "" {
		if v.Evidence != "" {
			v.Evidence += "; "
		}
		v.Evidence += ip
	}
	if len(pd.hops) > 0 && v.Layer != "lan" {
		last := -1
		for i, h := range pd.hops {
			if h.IP != "" {
				last = i
			}
		}
		if last >= 0 {
			v.Text += fmt.Sprintf(" The traceroute taken during the dropout got as far as hop %d (%s).", pd.hops[last].TTL, pd.hops[last].IP)
		} else {
			v.Text += " The traceroute taken during the dropout got no answer from any hop."
		}
	}
	if pd.paused {
		v.Text += " Monitoring paused while it was still down (the last ping was at " + pd.end.Format("15:04:05") + "), so it's counted up to then."
	}
	title := "Internet dropout"
	if pd.evType == "ipv6" {
		title = "IPv6 dropout"
	}
	end := pd.end
	if !pd.ended {
		end = t
		if a.inet.pend == pd {
			a.inet.pend = nil
		}
		if a.inet6.pend == pd {
			a.inet6.pend = nil
		}
	}
	a.event(t, logstore.Rec{Type: pd.evType, ID: pd.id, Start: pd.start.Unix(), End: end.Unix(), Dur: human.Round1(end.Sub(pd.start).Seconds()),
		Title: title, Layer: v.Layer, Verdict: v.Text, Evidence: v.Evidence, Hops: pd.hops})
	if !pd.engDone {
		pd.end = end
		a.dropoutEnded(t, pd)
	}
}

// dropoutEnded tells the rules engine an internet dropout ended, once.
func (a *Analyser) dropoutEnded(t time.Time, pd *pendingDrop) {
	if pd.engDone || pd.evType != "dropout" {
		return
	}
	pd.engDone = true
	a.Eng.DropoutEnd(t, pd.end.Sub(pd.start), human.LowerFirst(LayerNames[pd.verdict.Layer]), pd.paused)
}

// ---- every minute ----

// flushMinute finishes the minute being added up, and starts the next. The
// minute is given out by releaseMinutes.
func (a *Analyser) flushMinute(next time.Time) {
	if a.minute == 0 {
		return
	}
	mt := time.Unix(a.minute, 0)
	rec := logstore.Rec{K: "m", U: a.minute, P: map[string]logstore.Stat{}}
	jitOf := func(kind string) float64 {
		var jits []float64
		for _, k := range human.SortedKeys(a.accs) {
			if x := a.accs[k]; x.kind == kind && x.jn > 0 {
				jits = append(jits, x.jsum/float64(x.jn))
			}
		}
		return human.Round1(human.Mean(jits))
	}
	for k, x := range a.accs {
		if x.sent > 0 {
			rec.P[k] = x.Stat(x.label)
		}
	}
	if a.dnsAcc.N > 0 {
		d := a.dnsAcc
		if d.OK > 0 {
			d.Ms = human.Round1(a.dnsMs / float64(d.OK))
		}
		rec.DNS = &d
	}
	if a.tcpAcc.N > 0 {
		c := a.tcpAcc
		if c.OK > 0 {
			c.Ms = human.Round1(a.tcpMs / float64(c.OK))
		}
		rec.TCP = &c
	}
	// Degraded: an internet quality rule (loss, latency or jitter) was active.
	why := a.Eng.QualityTitles()
	rec.Deg = why
	rec.Wifi = a.wifi.minute(mt)
	a.held = append(a.held, &heldMinute{rec: rec, inet: a.inetAcc, inet6: a.inet6Acc, jit: jitOf("target"), jit6: jitOf("target6")})
	switch {
	case why != "" && !a.Degraded:
		a.Degraded, a.degStart, a.degWhy = true, mt, why
		a.degID = a.newID("degraded", mt)
		a.linef(next, "*** DEGRADED *** %s (%s)", mt.Format("15:04"), why)
		a.event(next, logstore.Rec{Type: "degraded_start", ID: a.degID, Start: mt.Unix(), Title: "Degraded connection", Detail: why})
	case why != "":
		a.degWhy = why
	case a.Degraded:
		a.Degraded = false
		d := mt.Sub(a.degStart)
		a.linef(next, "DEGRADED END (lasted %s)", human.Dur(d))
		a.event(next, logstore.Rec{Type: "degraded", ID: a.degID, Start: a.degStart.Unix(), End: mt.Unix(), Dur: d.Seconds(), Title: "Degraded connection", Detail: a.degWhy})
	}
	a.inetAcc, a.inet6Acc = acc{}, acc{}
	a.accs = map[string]*keyAcc{}
	a.dnsAcc, a.tcpAcc = logstore.CheckStat{}, logstore.CheckStat{}
	a.dnsMs, a.tcpMs = 0, 0
	// TCP results older than the reply history aren't needed for verdicts.
	cut := next.Unix() - histLen
	i := 0
	for i < len(a.tcpHist) && a.tcpHist[i].t < cut {
		i++
	}
	a.tcpHist = a.tcpHist[i:]
}

// heldMinute is a finished minute whose time down and loss can still change:
// a streak of misses going on at its end may turn out to be a dropout.
type heldMinute struct {
	rec         logstore.Rec
	inet, inet6 acc
	jit, jit6   float64
}

// shortMiss is a round every target of a group missed, not (yet) part of a
// dropout: when, and how many targets.
type shortMiss struct {
	at int64
	n  int
}

// downSpan is one dropout's time (Unix); to is 0 while it's going on.
type downSpan struct{ from, to int64 }

// downIn is how many seconds of a group's dropouts are in the minute from m.
func (g *dgroup) downIn(m int64) int {
	var n int64
	for _, s := range g.spans {
		to := s.to
		if to == 0 {
			to = m + 60
		}
		n += max(0, min(to, m+60)-max(s.from, m))
	}
	return int(min(60, n))
}

// lose counts a group's settled misses as packet loss, each in its own
// minute: they were too few to be a dropout.
func (a *Analyser) lose(g *dgroup, now *acc) {
	for _, s := range g.short {
		to := now
		for _, h := range a.held {
			if h.rec.U != s.at/60*60 {
				continue
			}
			if to = &h.inet; g == &a.inet6 {
				to = &h.inet6
			}
		}
		for range s.n {
			to.Add(false, 0)
		}
	}
	g.short = nil
}

// shortMisses settles the misses still in a streak when the pings stop or
// pause: no dropout was logged for them, so they're packet loss.
func (a *Analyser) shortMisses() {
	a.lose(&a.inet, &a.inetAcc)
	a.lose(&a.inet6, &a.inet6Acc)
}

// releaseMinutes gives out the finished minutes, once no streak of misses is
// undecided. Time down is the dropouts' own time, so the minutes add up to
// them. The loss, latency and jitter are all the group's targets together,
// leaving out rounds inside a dropout.
func (a *Analyser) releaseMinutes() {
	for _, h := range a.held {
		h.rec.Down, h.rec.Down6 = a.inet.downIn(h.rec.U), a.inet6.downIn(h.rec.U)
		if h.inet.sent > 0 || h.rec.Down > 0 {
			s := h.inet.Stat("")
			s.Jit = h.jit
			h.rec.I = &s
		}
		if h.inet6.sent > 0 || h.rec.Down6 > 0 {
			s := h.inet6.Stat("")
			s.Jit = h.jit6
			h.rec.I6 = &s
		}
		a.rec(h.rec)
		for _, g := range []*dgroup{&a.inet, &a.inet6} {
			for len(g.spans) > 0 && g.spans[0].to != 0 && g.spans[0].to <= h.rec.U+60 {
				g.spans = g.spans[1:]
			}
		}
	}
	a.held = nil
}

// ---- sleep ----

func (a *Analyser) sleep(t time.Time) {
	if a.pause.Sleep(t) {
		a.paused(t)
	}
}

func (a *Analyser) resume(t time.Time) {
	d, ok := a.pause.Resume(t)
	if !ok {
		return
	}
	from := t.Add(-d)
	a.event(t, logstore.Rec{Type: "sleep", ID: a.newID("sleep", from), Start: from.Unix(), End: t.Unix(), Dur: human.Round1(d.Seconds()),
		Title: "Computer asleep", Detail: "Nothing was monitored while the computer slept, so this time isn't counted as up or down."})
	a.minute = t.Unix() / 60 * 60
	a.resumed = t
}

// ---- what's still going on ----

// Open lists the events that have started but not ended, as at now.
func (a *Analyser) Open(now time.Time) []logstore.Rec {
	var out []logstore.Rec
	for _, g := range []*dgroup{&a.inet, &a.inet6} {
		if g.Down() {
			title := "Internet dropout"
			if g.evType == "ipv6" {
				title = "IPv6 dropout"
			}
			out = append(out, logstore.Rec{K: "e", Type: g.evType, ID: g.id, Start: g.Since().Unix(), Title: title, Dur: human.Round1(now.Sub(g.Since()).Seconds()), Detail: "still going"})
		}
	}
	if a.Degraded {
		out = append(out, logstore.Rec{K: "e", Type: "degraded", ID: a.degID, Start: a.degStart.Unix(), Title: "Degraded connection", Detail: a.degWhy, Dur: human.Round1(now.Sub(a.degStart).Seconds())})
	}
	for _, o := range []struct {
		o     *outage
		typ   string
		title string
	}{{&a.dnsOut, "dns", "DNS outage"}, {&a.dnsSysOut, "dns_system", "Your usual DNS server failing"}, {&a.tcpOut, "tcp", "TCP connections failing"}, {&a.tlsOut, "tls", "TLS handshakes failing"}} {
		if o.o.down {
			out = append(out, logstore.Rec{K: "e", Type: o.typ, ID: o.o.id, Start: o.o.start.Unix(), Title: o.title, Dur: human.Round1(now.Sub(o.o.start).Seconds()), Detail: "still going"})
		}
	}
	for _, k := range human.SortedKeys(a.linkDown) {
		l := a.linkDown[k]
		title := "Network adapter down: " + l.name
		if l.kind == "wifi" {
			title = "Wi-Fi disconnected: " + l.name
		}
		out = append(out, logstore.Rec{K: "e", Type: l.kind, ID: l.id, Start: l.start.Unix(), Title: title, Target: l.name, Dur: human.Round1(now.Sub(l.start).Seconds()), Detail: "still going"})
	}
	for _, p := range a.order {
		if p.st.Down() {
			typ, title := "target", "Target unreachable: "+p.name()
			if p.kind == "gateway" {
				typ, title = "gateway", "Router stopped answering"
			}
			out = append(out, logstore.Rec{K: "e", Type: typ, ID: p.key + "-" + strconv.FormatInt(p.st.Since().Unix(), 10), Start: p.st.Since().Unix(), Title: title, Target: p.name(), Dur: human.Round1(now.Sub(p.st.Since()).Seconds()), Detail: "still going"})
		}
	}
	return out
}

// ---- bookkeeping ----

// probe is something pinged each round: a target, the router, one of
// LAN_ADDRESSES or a hop.
type probe struct {
	key   string // t:8.8.8.8, t6:..., g:192.168.1.1, l:192.168.1.2, h2:100.66.12.1
	kind  string // target, target6, gateway, lan, hop
	ip    net.IP
	label string
	ttl   int // hops only
	st    trigger.Streak
	now   recent // the latest pings, for the status

	hist  [histLen]int8 // 1 replied, 0 missed
	histT [histLen]int64
}

func (p *probe) name() string {
	switch p.kind {
	case "hop":
		return fmt.Sprintf("hop %d %s", p.ttl, p.ip)
	case "gateway":
		return "gateway " + p.ip.String()
	case "lan":
		if p.label != "" {
			return "LAN " + p.ip.String() + " (" + p.label + ")"
		}
		return "LAN " + p.ip.String()
	}
	if p.label != "" {
		return p.ip.String() + " (" + p.label + ")"
	}
	return p.ip.String()
}

// record adds one ping. The history is kept per second; when PING_EVERY is
// under a second, a second only counts as answered if every ping in it was.
func (p *probe) record(t int64, ok bool) {
	i := t % histLen
	switch {
	case p.histT[i] != t:
		p.histT[i] = t
		p.hist[i] = 0
		if ok {
			p.hist[i] = 1
		}
	case !ok:
		p.hist[i] = 0
	}
}

// rate is the share of answered pings in [from, to), and how many were sent.
func (p *probe) rate(from, to int64) (float64, int) {
	ok, n := p.tally(from, to)
	if n == 0 {
		return 0, 0
	}
	return float64(ok) / float64(n), n
}

// tally counts the answered and sent pings in [from, to).
func (p *probe) tally(from, to int64) (ok, n int) {
	if to-from > histLen {
		from = to - histLen
	}
	for t := from; t < to; t++ {
		i := t % histLen
		if p.histT[i] != t {
			continue
		}
		n++
		if p.hist[i] == 1 {
			ok++
		}
	}
	return ok, n
}

// acc adds up a minute's pings.
type acc struct {
	sent, recv int
	min, max   float64
	sum        float64
	jsum       float64
	jn         int
	last       float64
	hasLast    bool
}

func (a *acc) Add(ok bool, rtt float64) {
	a.sent++
	if !ok {
		a.hasLast = false
		return
	}
	a.recv++
	if a.recv == 1 || rtt < a.min {
		a.min = rtt
	}
	if rtt > a.max {
		a.max = rtt
	}
	a.sum += rtt
	if a.hasLast {
		a.jsum += math.Abs(rtt - a.last)
		a.jn++
	}
	a.last, a.hasLast = rtt, true
}

func (a *acc) Stat(name string) logstore.Stat {
	s := logstore.Stat{Name: name, Sent: a.sent, Recv: a.recv}
	if a.recv > 0 {
		s.Min, s.Max, s.Avg = human.Round1(a.min), human.Round1(a.max), human.Round1(a.sum/float64(a.recv))
	}
	if a.jn > 0 {
		s.Jit = human.Round1(a.jsum / float64(a.jn))
	}
	return s
}

// keyAcc is one probe key's minute.
type keyAcc struct {
	acc
	kind, label string
}

// dgroup is a set of targets that make dropouts together: the internet (all
// IPv4 targets) or IPv6.
type dgroup struct {
	trigger.Streak
	evType string // "dropout" or "ipv6"
	id     string
	pend   *pendingDrop // the dropout going on
	short  []shortMiss  // misses in a row that aren't a dropout yet
	spans  []downSpan   // the dropouts in the minutes not given out yet
}

// pendingDrop is a dropout whose record waits for it to end and for its
// traceroute.
type pendingDrop struct {
	id        string
	evType    string
	start     time.Time
	end       time.Time
	ended     bool
	paused    bool // it was still down when monitoring paused
	traceDone bool
	hops      []netprobe.Hop
	verdict   verdict

	// The public IP checks either side of an internet dropout (#92).
	ipBefore   string
	ipBeforeAt time.Time
	ipWait     bool // ended, waiting for the check after it
	engDone    bool // the rules engine has been told it ended
	ipGot      bool
	ipAfter    string
	ipAfterAt  time.Time
	ipWhy      string // the check after it failed
}

type outage struct {
	down  bool
	start time.Time
	id    string
}

type tcpSample struct {
	t  int64
	ok bool
}

// linkSpan is a time an adapter (or its Wi-Fi) was disconnected.
type linkSpan struct {
	name, kind, id string
	start, end     time.Time // end is zero while still down
	detail         string
}

// wifiState is the Wi-Fi as the WIFI lines tell it, and this minute's signal.
type wifiState struct {
	name      string
	connected bool
	quality   int // the latest signal quality, a percentage
	sum, n    int // this minute's samples (one a round)
	low       int
	offSecs   int
	lastOff   time.Time
}

// sample adds the current signal to this minute, once a round.
func (w *wifiState) sample() {
	if !w.connected || w.quality <= 0 {
		return
	}
	w.sum += w.quality
	w.n++
	if w.low == 0 || w.quality < w.low {
		w.low = w.quality
	}
}

// minute gives the minute starting at mt's Wi-Fi figures, and starts the
// next. A disconnection still going counts up to the end of the minute.
func (w *wifiState) minute(mt time.Time) *logstore.WifiStat {
	carry := time.Time{}
	if off := w.lastOff; !off.IsZero() {
		end := mt.Add(time.Minute)
		if off.Before(end) {
			w.offSecs += int(end.Sub(off).Seconds())
		}
		carry = end
		if off.After(end) {
			carry = off
		}
	}
	var ws *logstore.WifiStat
	if w.n > 0 || w.offSecs > 0 {
		ws = &logstore.WifiStat{Name: w.name, Min: w.low, Off: min(60, w.offSecs)}
		if w.n > 0 {
			ws.Q = w.sum / w.n
		}
	}
	w.sum, w.n, w.low, w.offSecs, w.lastOff = 0, 0, 0, 0, carry
	return ws
}
