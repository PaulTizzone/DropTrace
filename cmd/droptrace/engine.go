package main

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

// The rules engine turns pings and check results into events, following the
// rules in events.conf, and groups events into incidents.
//
// Every event is written to the verbose log and the day's events log, whatever
// its severity. Cooldowns only decide whether a repeat is shown again (on the
// dashboard, in an incident's steps, and later as an alert): a repeat inside a
// rule's cooldown is counted on the step it repeats instead.
//
// An incident is one thing going wrong, from its first event to a quiet minute
// after its last one ended: packet lost -> consecutive loss -> dropout ->
// extended outage is ONE incident, at the highest severity it reached, with
// each step listed. DNS, TCP, public IP, route and adapter events join an open
// connection incident (they're usually side effects), or else start their own.
// System events (clock, disk, monitor) never make incidents.
//
// EVENT_DROPOUT is the one rule the engine doesn't evaluate itself: the
// monitor's dropout logic is the definition (it decides uptime and verdicts),
// and tells the engine when a dropout starts and ends.

const (
	defaultCooldown = 5 * time.Minute
	incidentQuiet   = 60 * time.Second // an incident closes this long after its last event ended
	maxSteps        = 50               // steps kept per incident; later ones are counted
)

// sample is one round of pings for something a rule can watch.
type sample struct {
	ok   bool
	rtt  float64 // ms, when ok
	sent int     // pings behind it (the internet: one per target)
	lost int
	jit  float64 // change in latency since the last reply (ms), or -1
}

// subject is something a rule watches: a probe, or the internet as a whole.
type subject struct {
	key  string // t:8.8.8.8, gw:..., hop:2, internet, ipv6
	name string // 8.8.8.8 (Google), router 192.168.1.1, hop 2 10.0.0.1, internet
	kind string // target, target6, gateway, hop, internet, ipv6
	ip   net.IP
	ttl  int
}

// IncStep is one event in an incident.
type IncStep struct {
	T       int64  `json:"t"`
	End     bool   `json:"end,omitempty"`
	Sev     string `json:"sev"`
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	Repeats int    `json:"repeats,omitempty"` // repeats inside the rule's cooldown
}

type incident struct {
	id     string
	scope  string
	start  time.Time
	last   time.Time
	sev    Severity
	title  string
	steps  []IncStep
	more   int
	active map[string]bool // rule states still going
}

func (in *incident) rec(end time.Time, open bool) Rec {
	r := Rec{Type: "incident", ID: in.id, Start: in.start.Unix(), Title: in.title, Sev: in.sev.String(), Steps: in.steps, Scope: in.scope}
	if !open {
		r.End = end.Unix()
		r.Dur = round1(end.Sub(in.start).Seconds())
	}
	if in.more > 0 {
		r.Detail = fmt.Sprintf("and %d more events", in.more)
	}
	return r
}

type ruleState struct {
	active  bool
	start   time.Time
	streak  int
	since   time.Time   // first loss of the current streak
	hits    []time.Time // the last N matching pings ("within")
	win     *window
	shownAt time.Time
	shown   bool // this state's start was shown (not inside a cooldown)
	rule    Rule
	subj    subject
}

// EngineOut is where the engine's results go.
type EngineOut struct {
	Line     func(t time.Time, line string)                                 // verbose log and events log
	Shown    func(t time.Time, r Rule, s subject, key string, step IncStep) // shown (not in a cooldown), and the end of one that was
	Incident func(t time.Time, r Rec)
}

type engine struct {
	cfg      *Config
	base     *Baseline // the measured normal, for "auto" latency limits
	out      EngineOut
	rules    []Rule
	st       map[string]*ruleState
	inc      map[string]*incident
	held     map[string][]IncStep // recent low and info steps per scope, waiting to see if an incident follows
	seq      int
	prevRTT  map[string]float64
	dropouts map[string][]time.Time // internet, ipv6: when each dropout started
	quality  map[string]bool        // quality rules (loss, latency, jitter) on the internet active this minute
	seen     map[string]time.Time   // when each subject (probe key) last had a ping
	pruned   time.Time
}

// subjectIdle is how long a subject can go without a ping before its rule
// states and last reply time are forgotten. Hop keys carry the hop's IP, so
// a load-balanced route would otherwise add keys for as long as it runs.
const subjectIdle = 24 * time.Hour

func newEngine(cfg *Config, out EngineOut) *engine {
	e := &engine{cfg: cfg, out: out, st: map[string]*ruleState{}, inc: map[string]*incident{}, held: map[string][]IncStep{},
		prevRTT: map[string]float64{}, dropouts: map[string][]time.Time{}, quality: map[string]bool{}, seen: map[string]time.Time{}}
	for _, r := range cfg.Rules {
		if !r.Off() {
			e.rules = append(e.rules, r)
		}
	}
	return e
}

func (e *engine) state(r Rule, s subject) *ruleState {
	k := r.Key + "|" + s.key
	st := e.st[k]
	if st == nil {
		st = &ruleState{rule: r, subj: s}
		e.st[k] = st
	}
	return st
}

// ---- which rules watch what ----

func watches(r Rule, s subject) bool {
	switch r.Watch.Kind {
	case watchAnyTarget:
		return s.kind == "target"
	case watchTarget:
		return s.ip != nil && s.ip.Equal(r.Watch.IP) && s.kind != "internet" && s.kind != "ipv6"
	case watchAllTargets, watchInternet:
		return s.kind == "internet"
	case watchRouter:
		return s.kind == "gateway"
	case watchHop:
		return s.kind == "hop" && s.ttl == r.Watch.Hop
	case watchAnyHop:
		return s.kind == "hop"
	case watchIPv6:
		return s.kind == "ipv6"
	}
	return false
}

func scopeOf(w string) string {
	switch w {
	case watchIPv6, watchDNS, watchTCP, watchAdapter:
		return w
	case watchPublicIP, watchRoute:
		return "network"
	case watchSystem:
		return ""
	}
	return "connection"
}

// limit is the latency or jitter limit a condition uses for a subject, in ms: a
// number set in the config, or else (for "auto") the subject's own from the
// baseline, or else the fallback.
func (e *engine) limit(c Condition, s subject) float64 {
	switch c.Limit {
	case limitHigh:
		if e.cfg.LatencyHigh > 0 {
			return e.cfg.LatencyHigh
		}
		if v := e.base.limit(s.key, false); v > 0 {
			return v
		}
		return fallbackLatencyHigh
	case limitSevere:
		if e.cfg.LatencySevere > 0 {
			return e.cfg.LatencySevere
		}
		if v := e.base.limit(s.key, true); v > 0 {
			return v
		}
		return fallbackLatencySevere
	case limitJitter:
		if e.cfg.JitterHigh > 0 {
			return e.cfg.JitterHigh
		}
		if v := e.base.jitterLimit(s.key); v > 0 {
			return v
		}
		return fallbackJitterHigh
	}
	return c.Value
}

// ---- pings ----

// probeSample makes a probe's sample for this round, with its jitter.
func (e *engine) probeSample(key string, ok bool, rtt float64) sample {
	s := sample{ok: ok, rtt: rtt, sent: 1, jit: -1}
	if !ok {
		s.lost = 1
		return s
	}
	if e == nil {
		return s
	}
	if prev, had := e.prevRTT[key]; had {
		s.jit = abs(rtt - prev)
	}
	e.prevRTT[key] = rtt
	return s
}

// groupSample combines a set of probes' samples: lost only when all are, the
// average latency and jitter of those that replied.
func groupSample(ss []sample) sample {
	g := sample{jit: -1}
	var rtt, jit float64
	var nr, nj int
	for _, s := range ss {
		g.sent += s.sent
		g.lost += s.lost
		if s.ok {
			g.ok = true
			rtt += s.rtt
			nr++
		}
		if s.jit >= 0 {
			jit += s.jit
			nj++
		}
	}
	if nr > 0 {
		g.rtt = rtt / float64(nr)
	}
	if nj > 0 {
		g.jit = jit / float64(nj)
	}
	return g
}

// ping feeds one subject's sample for a round. inetDown is the internet in a
// dropout; allFail is every internet target missing this round. Targets'
// losses during a dropout are part of the dropout, not events of their own,
// and quality (loss, latency, jitter) is only judged while the connection is
// up: dropouts are counted as downtime instead.
func (e *engine) ping(t time.Time, s subject, x sample, inetDown, allFail bool) {
	if e == nil {
		return
	}
	e.seen[s.key] = t
	for _, r := range e.rules {
		if r.Key == "EVENT_DROPOUT" || !watches(r, s) {
			continue
		}
		st := e.state(r, s)
		c := r.Cond
		target := s.kind == "target" || s.kind == "target6"
		skipQuality := allFail && (target || s.kind == "internet")
		switch c.Kind {
		case condLost, condSlow:
			if inetDown && target {
				continue
			}
			hit := !x.ok
			what := "lost"
			if c.Kind == condSlow {
				lim := e.limit(c, s)
				hit = x.ok && x.rtt > lim
				what = fmt.Sprintf("over %sms", fmtNum(lim))
			}
			e.counted(t, r, s, st, hit, x, what)
		case condDown:
			if x.ok {
				if st.active {
					e.end(t, r, s, st, fmt.Sprintf("%s, answering again (down for %s)", s.name, fmtDur(t.Sub(st.since))))
				}
				st.since = time.Time{}
				continue
			}
			if st.since.IsZero() {
				st.since = t
			}
			if !st.active && t.Sub(st.since) >= c.For {
				e.fire(t, r, s, st, false, fmt.Sprintf("%s, down for %s", s.name, fmtDur(t.Sub(st.since))))
			}
		case condLoss, condLatency, condJitter:
			if skipQuality {
				continue
			}
			if st.win == nil {
				st.win = newWindow(t, c.For)
			}
			st.win.add(t, x)
			v, full := st.win.value(t, c.Kind)
			lim := e.limit(c, s)
			over := full && v > lim
			switch {
			case over && !st.active:
				e.fire(t, r, s, st, false, fmt.Sprintf("%s, %s over %s", s.name, qualityText(c.Kind, v), fmtRuleDur(c.For)))
			case !over && st.active && full:
				e.end(t, r, s, st, fmt.Sprintf("%s, %s over the last %s", s.name, qualityText(c.Kind, v), fmtRuleDur(c.For)))
			}
			if st.active && s.kind == "internet" {
				e.quality[r.Title] = true
			}
		}
	}
}

func qualityText(kind string, v float64) string {
	switch kind {
	case condLoss:
		return fmt.Sprintf("loss %.1f%%", v)
	case condLatency:
		return "average latency " + fmtMs(v) + "ms"
	}
	return "jitter " + fmtMs(v) + "ms"
}

// counted handles "N lost" and "N replies over X": one at a time, in a row,
// or within a time.
func (e *engine) counted(t time.Time, r Rule, s subject, st *ruleState, hit bool, x sample, what string) {
	c := r.Cond
	noun := "lost"
	if c.Kind == condSlow {
		noun = "replies " + what
		if c.Count == 1 {
			noun = "reply " + what
		}
	}
	switch {
	case c.InARow:
		if !hit {
			if st.active {
				e.end(t, r, s, st, fmt.Sprintf("%s, back to normal after %d %s (%s)", s.name, st.streak, noun, fmtDur(t.Sub(st.since))))
			}
			st.streak = 0
			return
		}
		if st.streak == 0 {
			st.since = t
		}
		st.streak++
		if !st.active && st.streak >= c.Count {
			e.fire(t, r, s, st, false, fmt.Sprintf("%s, %d %s in a row (%s)", s.name, st.streak, noun, fmtDur(t.Sub(st.since)+e.cfg.PingEvery)))
		}
	case c.Window > 0:
		if hit {
			st.hits = append(st.hits, t)
			if len(st.hits) > c.Count {
				st.hits = st.hits[len(st.hits)-c.Count:]
			}
		}
		met := len(st.hits) == c.Count && t.Sub(st.hits[0]) <= c.Window
		if met && !st.active {
			st.active = true // re-armed once it's no longer met
			e.fire(t, r, s, st, true, fmt.Sprintf("%s, %d %s within %s", s.name, c.Count, noun, fmtRuleDur(c.Window)))
		} else if !met {
			st.active = false
		}
	case hit:
		d := s.name + ", 1 ping lost"
		if c.Kind == condSlow {
			d = fmt.Sprintf("%s, reply of %sms (%s)", s.name, fmtMs(x.rtt), what)
		}
		e.fire(t, r, s, st, true, d)
	}
}

// ---- dropouts and checks ----

// dropout records the internet (or IPv6) going down, for EVENT_DROPOUT and
// "N dropouts within" rules. start is when it began (its first lost ping).
func (e *engine) dropout(t time.Time, group string, start time.Time) {
	if e == nil {
		return
	}
	e.dropouts[group] = append(e.dropouts[group], start)
	s := subject{key: group, name: group, kind: group}
	if group == "ipv6" {
		s.name = "IPv6"
	}
	for _, r := range e.rules {
		switch {
		case r.Key == "EVENT_DROPOUT" && group == "internet":
			st := e.state(r, s)
			st.since = start
			e.fire(t, r, s, st, false, fmt.Sprintf("none of the internet targets answered (%s)", r.Cond.String()))
		case r.Cond.Kind == condDropouts && watches(r, s):
			st := e.state(r, s)
			var n int
			keep := e.dropouts[group][:0]
			for _, d := range e.dropouts[group] {
				if t.Sub(d) <= 7*24*time.Hour {
					keep = append(keep, d)
				}
				if t.Sub(d) <= r.Cond.Window {
					n++
				}
			}
			e.dropouts[group] = keep
			if n >= r.Cond.Count {
				e.fire(t, r, s, st, true, fmt.Sprintf("%d dropouts within %s", n, fmtRuleDur(r.Cond.Window)))
			}
		}
	}
}

// dropoutEnd ends EVENT_DROPOUT, once the dropout has its verdict.
func (e *engine) dropoutEnd(t time.Time, d time.Duration, verdict string) {
	if e == nil {
		return
	}
	s := subject{key: "internet", name: "internet", kind: "internet"}
	for _, r := range e.rules {
		if r.Key == "EVENT_DROPOUT" {
			if st := e.state(r, s); st.active {
				detail := "down for " + fmtDur(d)
				if verdict != "" {
					detail += ", verdict: " + verdict
				}
				e.end(t, r, s, st, detail)
			}
		}
	}
}

// signal is a check's condition starting (on) or ending, or a one-off
// (once): watch and cond name the rules it matches.
func (e *engine) signal(t time.Time, watch, cond string, on, once bool, detail string) {
	if e == nil {
		return
	}
	s := subject{key: watch, name: watch, kind: watch}
	for _, r := range e.rules {
		if r.Watch.Kind != watch || r.Cond.Kind != cond {
			continue
		}
		st := e.state(r, s)
		switch {
		case once:
			e.fire(t, r, s, st, true, detail)
		case on && !st.active:
			st.since = t
			e.fire(t, r, s, st, false, detail)
		case !on && st.active:
			e.end(t, r, s, st, detail+" (lasted "+fmtDur(t.Sub(st.since))+")")
		}
	}
}

// ---- events and incidents ----

func (e *engine) fire(t time.Time, r Rule, s subject, st *ruleState, point bool, detail string) {
	e.out.Line(t, fmt.Sprintf("EVENT %s %s: %s", r.Severity, r.Title, detail))
	if !point {
		st.active, st.start = true, t
	}
	cd := r.Cooldown
	if cd == 0 {
		cd = defaultCooldown
	}
	quiet := st.shown && t.Sub(st.shownAt) < cd
	st.shown = !quiet || st.shown
	if !quiet {
		st.shownAt = t
	}
	step := IncStep{T: t.Unix(), Sev: r.Severity.String(), Title: r.Title, Detail: detail}
	in := e.incidentFor(t, r)
	if in == nil && r.Severity < sevMedium {
		if !quiet {
			e.hold(t, scopeOf(r.Watch.Kind), step)
		} else if h := e.held[scopeOf(r.Watch.Kind)]; len(h) > 0 {
			for i := len(h) - 1; i >= 0; i-- {
				if h[i].Title == r.Title {
					h[i].Repeats++
					break
				}
			}
		}
	}
	if in != nil {
		if !point {
			in.active[r.Key+"|"+s.key] = true
		}
		in.last = t
		if quiet {
			for i := len(in.steps) - 1; i >= 0; i-- {
				if in.steps[i].Title == r.Title && !in.steps[i].End {
					in.steps[i].Repeats++
					break
				}
			}
		} else {
			in.add(step)
			if r.Severity > in.sev || in.title == "" {
				in.sev, in.title = r.Severity, r.Title
			}
		}
	}
	if !quiet && e.out.Shown != nil {
		e.out.Shown(t, r, s, stateKey(r, s, st, point, t), step)
	}
}

func (e *engine) end(t time.Time, r Rule, s subject, st *ruleState, detail string) {
	st.active = false
	e.out.Line(t, fmt.Sprintf("EVENT END %s %s: %s", r.Severity, r.Title, detail))
	if st.shownAt.Equal(st.start) && e.out.Shown != nil {
		e.out.Shown(t, r, s, stateKey(r, s, st, false, t), IncStep{T: t.Unix(), End: true, Sev: r.Severity.String(), Title: r.Title, Detail: detail})
	}
	for _, in := range e.inc {
		k := r.Key + "|" + s.key
		if in.active[k] {
			delete(in.active, k)
			in.last = t
			if st.shownAt.Equal(st.start) {
				in.add(IncStep{T: t.Unix(), End: true, Sev: r.Severity.String(), Title: r.Title, Detail: detail})
			}
		}
	}
}

// stateKey pairs an event with its end: the rule, what it watched, and when
// it started.
func stateKey(r Rule, s subject, st *ruleState, point bool, t time.Time) string {
	if !point {
		t = st.start
	}
	return fmt.Sprintf("%s|%s|%d", r.Key, s.key, t.Unix())
}

func (in *incident) add(s IncStep) {
	if len(in.steps) >= maxSteps {
		in.more++
		return
	}
	in.steps = append(in.steps, s)
}

// incidentFor finds (or opens) the incident an event of this rule belongs to.
// Low and info events join an open incident but don't open one: a lone lost
// ping isn't an incident. They're held for a couple of minutes, and become
// the opening steps if something medium or worse follows.
func (e *engine) incidentFor(t time.Time, r Rule) *incident {
	scope := scopeOf(r.Watch.Kind)
	if scope == "" {
		return nil
	}
	if in := e.inc["connection"]; in != nil && scope != "ipv6" {
		return in
	}
	if in := e.inc[scope]; in != nil {
		return in
	}
	if r.Severity < sevMedium {
		return nil
	}
	e.seq++
	in := &incident{id: fmt.Sprintf("inc-%d-%d", t.Unix(), e.seq), scope: scope, start: t, last: t, sev: r.Severity, active: map[string]bool{}}
	for _, h := range e.held[scope] {
		if t.Unix()-h.T <= int64(heldFor/time.Second) {
			in.add(h)
			if h.T < in.start.Unix() {
				in.start = time.Unix(h.T, 0)
			}
		}
	}
	delete(e.held, scope)
	e.inc[scope] = in
	return in
}

// heldFor is how long low and info events wait for an incident to join.
const heldFor = 2 * time.Minute

// hold keeps a low or info step that opened no incident, for heldFor.
func (e *engine) hold(t time.Time, scope string, step IncStep) {
	if scope == "" {
		return
	}
	h := e.held[scope]
	i := 0
	for i < len(h) && t.Unix()-h[i].T > int64(heldFor/time.Second) {
		i++
	}
	h = append(h[i:], step)
	if len(h) > 20 {
		h = h[len(h)-20:]
	}
	e.held[scope] = h
}

// tick closes incidents that have been quiet long enough. stopping closes
// them all (the monitor is stopping).
func (e *engine) tick(t time.Time, stopping bool) {
	if e == nil {
		return
	}
	if stopping { // end whatever is still going
		for _, k := range sortedKeys(e.st) {
			if st := e.st[k]; st.active && !st.start.IsZero() && st.hits == nil {
				e.end(t, st.rule, st.subj, st, st.subj.name+", the monitor stopped")
			}
		}
	}
	if !stopping && t.Sub(e.pruned) >= time.Hour {
		e.prune(t)
	}
	for _, scope := range sortedKeys(e.inc) {
		in := e.inc[scope]
		if !stopping && (len(in.active) > 0 || t.Sub(in.last) < incidentQuiet) {
			continue
		}
		end := in.last
		if stopping {
			end = t
		}
		delete(e.inc, scope)
		r := in.rec(end, false)
		e.out.Line(t, fmt.Sprintf("INCIDENT %s %s: %d events from %s to %s (%s)", in.sev, in.title, len(in.steps)+in.more,
			in.start.Format("15:04:05"), end.Format("15:04:05"), fmtDur(end.Sub(in.start))))
		if e.out.Incident != nil {
			e.out.Incident(t, r)
		}
	}
}

// prune forgets subjects with no ping for subjectIdle (hops whose address
// changed): their rule states, unless one is still going, and their last RTT.
func (e *engine) prune(t time.Time) {
	e.pruned = t
	for key, at := range e.seen {
		if t.Sub(at) < subjectIdle {
			continue
		}
		busy := false
		for k, st := range e.st {
			if st.subj.key != key {
				continue
			}
			if st.active {
				busy = true
				continue
			}
			delete(e.st, k)
		}
		if !busy {
			delete(e.seen, key)
			delete(e.prevRTT, key)
		}
	}
}

// open lists the incidents still going, oldest first.
func (e *engine) open() []Rec {
	if e == nil {
		return nil
	}
	var out []Rec
	for _, in := range e.inc {
		out = append(out, in.rec(time.Time{}, true))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Start < out[b].Start })
	return out
}

// reset forgets streaks and windows, after the computer slept: the gap would
// otherwise look like loss, or stretch a window.
func (e *engine) reset() {
	if e == nil {
		return
	}
	for _, st := range e.st {
		st.streak, st.since, st.hits, st.win = 0, time.Time{}, nil, nil
	}
	e.prevRTT = map[string]float64{}
}

// qualityTitles gives the internet quality rules that were active this
// minute (the minute counts as degraded), and starts a new minute.
func (e *engine) qualityTitles() string {
	if e == nil {
		return ""
	}
	t := sortedKeys(e.quality)
	e.quality = map[string]bool{}
	return strings.Join(t, ", ")
}

// ---- windows ----

// window keeps a condition's last T of samples, in up to 60 buckets, so long
// windows stay small.
type window struct {
	span, size time.Duration
	from       time.Time
	b          []winBucket
}

type winBucket struct {
	t          time.Time
	sent, lost int
	rttSum     float64
	rttN       int
	jitSum     float64
	jitN       int
}

func newWindow(t time.Time, span time.Duration) *window {
	return &window{span: span, size: max(time.Second, span/60), from: t}
}

func (w *window) add(t time.Time, x sample) {
	if n := len(w.b); n == 0 || t.Sub(w.b[n-1].t) >= w.size {
		w.b = append(w.b, winBucket{t: t})
	}
	b := &w.b[len(w.b)-1]
	b.sent += x.sent
	b.lost += x.lost
	if x.ok {
		b.rttSum += x.rtt
		b.rttN++
	}
	if x.jit >= 0 {
		b.jitSum += x.jit
		b.jitN++
	}
	cut := t.Add(-w.span)
	i := 0
	for i < len(w.b) && !w.b[i].t.After(cut) {
		i++
	}
	w.b = w.b[i:]
}

// value gives the window's loss (%), average latency or jitter (ms), and
// whether the window has been filling for its whole span.
func (w *window) value(t time.Time, kind string) (float64, bool) {
	var sent, lost, rn, jn int
	var rs, js float64
	for _, b := range w.b {
		sent += b.sent
		lost += b.lost
		rs += b.rttSum
		rn += b.rttN
		js += b.jitSum
		jn += b.jitN
	}
	full := t.Sub(w.from) >= w.span
	switch kind {
	case condLoss:
		return pct(lost, sent), full && sent > 0
	case condLatency:
		if rn == 0 {
			return 0, false
		}
		return rs / float64(rn), full
	}
	if jn == 0 {
		return 0, false
	}
	return js / float64(jn), full
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
