// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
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

// Sample is one round of pings for something a rule can watch.
type Sample struct {
	ok   bool
	rtt  float64 // ms, when ok
	sent int     // pings behind it (the internet: one per target)
	lost int
	jit  float64 // change in latency since the last reply (ms), or -1
}

// Subject is something a rule watches: a probe, or the internet as a whole.
type Subject struct {
	Key  string `json:"-"` // t:8.8.8.8, gw:..., hop:2, internet, ipv6
	Name string `json:"-"` // 8.8.8.8 (Google), router 192.168.1.1, hop 2 10.0.0.1, internet
	Kind string `json:"-"` // target, target6, gateway, lan, hop, internet, ipv6
	IP   net.IP `json:"-"`
	TTL  int    `json:"-"`
}

type incident struct {
	id     string
	scope  string
	start  time.Time
	last   time.Time
	sev    config.Severity
	title  string
	steps  []logstore.IncStep
	more   int
	active map[string]bool // rule states still going
}

func (in *incident) rec(end time.Time, open bool) logstore.Rec {
	r := logstore.Rec{Type: "incident", ID: in.id, Start: in.start.Unix(), Title: in.title, Sev: in.sev.String(), Steps: in.steps, Scope: in.scope}
	if !open {
		r.End = end.Unix()
		r.Dur = human.Round1(end.Sub(in.start).Seconds())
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
	short   []shortSample // rounds every target missed, waiting to see if they're a dropout (#127)
	shownAt time.Time
	shown   bool // this state's start was shown (not inside a cooldown)
	rule    config.Rule
	subj    Subject
}

// shortSample is one of a rule's samples, with its time.
type shortSample struct {
	t time.Time
	x Sample
}

// EngineOut is where the engine's results go.
type RulesOut struct {
	Line     func(t time.Time, line string)                                                 // verbose log and events log
	Shown    func(t time.Time, r config.Rule, s Subject, key string, step logstore.IncStep) // shown (not in a cooldown), and the end of one that was
	Incident func(t time.Time, r logstore.Rec)
}

type RulesEngine struct {
	cfg      *config.Config
	Base     *Baseline `json:"-"` // the measured normal, for "auto" latency limits
	out      RulesOut
	rules    []config.Rule
	st       map[string]*ruleState
	inc      map[string]*incident
	held     map[string][]logstore.IncStep // recent low and info steps per scope, waiting to see if an incident follows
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

func NewRulesEngine(cfg *config.Config, out RulesOut) *RulesEngine {
	e := &RulesEngine{cfg: cfg, out: out, st: map[string]*ruleState{}, inc: map[string]*incident{}, held: map[string][]logstore.IncStep{},
		prevRTT: map[string]float64{}, dropouts: map[string][]time.Time{}, quality: map[string]bool{}, seen: map[string]time.Time{}}
	for _, r := range cfg.Rules {
		if !r.Off() {
			e.rules = append(e.rules, r)
		}
	}
	return e
}

func (e *RulesEngine) state(r config.Rule, s Subject) *ruleState {
	k := r.Key + "|" + s.Key
	st := e.st[k]
	if st == nil {
		st = &ruleState{rule: r, subj: s}
		e.st[k] = st
	}
	return st
}

// ---- which rules watch what ----

func watches(r config.Rule, s Subject) bool {
	switch r.Watch.Kind {
	case config.WatchAnyTarget:
		return s.Kind == "target"
	case config.WatchTarget:
		return s.IP != nil && s.IP.Equal(r.Watch.IP) && s.Kind != "internet" && s.Kind != "ipv6"
	case config.WatchAllTargets, config.WatchInternet:
		return s.Kind == "internet"
	case config.WatchRouter:
		return s.Kind == "gateway"
	case config.WatchLan:
		return s.Kind == "lan" && s.IP != nil && s.IP.Equal(r.Watch.IP)
	case config.WatchAnyLan:
		return s.Kind == "lan"
	case config.WatchHop:
		return s.Kind == "hop" && s.TTL == r.Watch.Hop
	case config.WatchAnyHop:
		return s.Kind == "hop"
	case config.WatchIPv6:
		return s.Kind == "ipv6"
	}
	return false
}

func scopeOf(w string) string {
	switch w {
	case config.WatchIPv6, config.WatchDNS, config.WatchTCP, config.WatchTLS, config.WatchAdapter:
		return w
	case config.WatchPublicIP, config.WatchRoute, config.WatchMTU:
		return "network"
	case config.WatchSystem:
		return ""
	}
	return "connection"
}

// Limit is the latency or jitter limit a condition uses for a subject, in ms: a
// number set in the config, or else (for "auto") the subject's own from the
// baseline, or else the fallback.
func (e *RulesEngine) Limit(c config.Condition, s Subject) float64 {
	switch c.Limit {
	case config.LimitHigh:
		if e.cfg.LatencyHigh > 0 {
			return e.cfg.LatencyHigh
		}
		if v := e.Base.limit(s.Key, false); v > 0 {
			return v
		}
		return config.FallbackLatencyHigh
	case config.LimitSevere:
		if e.cfg.LatencySevere > 0 {
			return e.cfg.LatencySevere
		}
		if v := e.Base.limit(s.Key, true); v > 0 {
			return v
		}
		return config.FallbackLatencySevere
	case config.LimitJitter:
		if e.cfg.JitterHigh > 0 {
			return e.cfg.JitterHigh
		}
		if v := e.Base.jitterLimit(s.Key); v > 0 {
			return v
		}
		return config.FallbackJitterHigh
	}
	return c.Value
}

// ---- pings ----

// ProbeSample makes a probe's sample for this round, with its jitter.
func (e *RulesEngine) ProbeSample(key string, ok bool, rtt float64) Sample {
	s := Sample{ok: ok, rtt: rtt, sent: 1, jit: -1}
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

// GroupSample combines a set of probes' samples: lost only when all are, the
// average latency and jitter of those that replied.
func GroupSample(ss []Sample) Sample {
	g := Sample{jit: -1}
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

// Ping feeds one subject's sample for a round. inetDown is the internet in a
// dropout; allFail is every internet target missing this round. Targets'
// losses during a dropout are part of the dropout, not events of their own,
// and quality (loss, latency, jitter) is only judged outside dropouts, which
// are counted as downtime instead. Rounds every target missed count towards
// it once a reply shows they were too few to be a dropout (#127).
func (e *RulesEngine) Ping(t time.Time, s Subject, x Sample, inetDown, allFail bool) {
	if e == nil {
		return
	}
	e.seen[s.Key] = t
	for _, r := range e.rules {
		if r.Key == "EVENT_DROPOUT" || !watches(r, s) {
			continue
		}
		st := e.state(r, s)
		c := r.Cond
		target := s.Kind == "target" || s.Kind == "target6"
		skipQuality := allFail && (target || s.Kind == "internet")
		switch c.Kind {
		case config.CondLost, config.CondSlow:
			if inetDown && target {
				continue
			}
			hit := !x.ok
			what := "lost"
			if c.Kind == config.CondSlow {
				lim := e.Limit(c, s)
				hit = x.ok && x.rtt > lim
				what = fmt.Sprintf("over %sms", human.Num(lim))
			}
			e.counted(t, r, s, st, hit, x, what)
		case config.CondDown:
			if x.ok {
				if st.active {
					e.end(t, r, s, st, fmt.Sprintf("%s, answering again (down for %s)", s.Name, human.Dur(t.Sub(st.since))))
				}
				st.since = time.Time{}
				continue
			}
			if st.since.IsZero() {
				st.since = t
			}
			if !st.active && t.Sub(st.since) >= c.For {
				e.fire(t, r, s, st, false, fmt.Sprintf("%s, down for %s", s.Name, human.Dur(t.Sub(st.since))))
			}
		case config.CondLoss, config.CondLatency, config.CondJitter:
			if skipQuality {
				if st.short = append(st.short, shortSample{t, x}); inetDown {
					st.short = nil
				}
				continue
			}
			for _, s := range append(st.short, shortSample{t, x}) {
				if st.win == nil {
					st.win = newWindow(s.t, c.For)
				}
				st.win.add(s.t, s.x)
			}
			st.short = nil
			v, full := st.win.value(t, c.Kind)
			lim := e.Limit(c, s)
			over := full && v > lim
			switch {
			case over && !st.active:
				e.fire(t, r, s, st, false, fmt.Sprintf("%s, %s over %s", s.Name, qualityText(c.Kind, v), config.FmtRuleDur(c.For)))
			case !over && st.active && full:
				e.end(t, r, s, st, fmt.Sprintf("%s, %s over the last %s", s.Name, qualityText(c.Kind, v), config.FmtRuleDur(c.For)))
			}
			if st.active && s.Kind == "internet" {
				e.quality[r.Title] = true
			}
		}
	}
}

func qualityText(kind string, v float64) string {
	switch kind {
	case config.CondLoss:
		return fmt.Sprintf("loss %.1f%%", v)
	case config.CondLatency:
		return "average latency " + human.Ms(v) + "ms"
	}
	return "jitter " + human.Ms(v) + "ms"
}

// counted handles "N lost" and "N replies over X": one at a time, in a row,
// or within a time.
func (e *RulesEngine) counted(t time.Time, r config.Rule, s Subject, st *ruleState, hit bool, x Sample, what string) {
	c := r.Cond
	noun := "lost"
	if c.Kind == config.CondSlow {
		noun = "replies " + what
		if c.Count == 1 {
			noun = "reply " + what
		}
	}
	switch {
	case c.InARow:
		if !hit {
			if st.active {
				e.end(t, r, s, st, fmt.Sprintf("%s, back to normal after %d %s (%s)", s.Name, st.streak, noun, human.Dur(t.Sub(st.since))))
			}
			st.streak = 0
			return
		}
		if st.streak == 0 {
			st.since = t
		}
		st.streak++
		if !st.active && st.streak >= c.Count {
			e.fire(t, r, s, st, false, fmt.Sprintf("%s, %d %s in a row (%s)", s.Name, st.streak, noun, human.Dur(t.Sub(st.since)+e.cfg.PingEvery)))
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
			e.fire(t, r, s, st, true, fmt.Sprintf("%s, %d %s within %s", s.Name, c.Count, noun, config.FmtRuleDur(c.Window)))
		} else if !met {
			st.active = false
		}
	case hit:
		d := s.Name + ", 1 ping lost"
		if c.Kind == config.CondSlow {
			d = fmt.Sprintf("%s, reply of %sms (%s)", s.Name, human.Ms(x.rtt), what)
		}
		e.fire(t, r, s, st, true, d)
	}
}

// ---- dropouts and checks ----

// Dropout records the internet (or IPv6) going down, for EVENT_DROPOUT and
// "N dropouts within" rules. start is when it began (its first lost ping).
func (e *RulesEngine) Dropout(t time.Time, group string, start time.Time) {
	if e == nil {
		return
	}
	e.dropouts[group] = append(e.dropouts[group], start)
	s := Subject{Key: group, Name: group, Kind: group}
	if group == "ipv6" {
		s.Name = "IPv6"
	}
	for _, r := range e.rules {
		switch {
		case r.Key == "EVENT_DROPOUT" && group == "internet":
			st := e.state(r, s)
			st.since = start
			e.fire(t, r, s, st, false, fmt.Sprintf("none of the internet targets answered (%s)", r.Cond.String()))
		case r.Cond.Kind == config.CondDropouts && watches(r, s):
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
				e.fire(t, r, s, st, true, fmt.Sprintf("%d dropouts within %s", n, config.FmtRuleDur(r.Cond.Window)))
			}
		}
	}
}

// DropoutEnd ends EVENT_DROPOUT, once the dropout has its verdict. paused is
// when it was still down as monitoring paused.
func (e *RulesEngine) DropoutEnd(t time.Time, d time.Duration, verdict string, paused bool) {
	if e == nil {
		return
	}
	s := Subject{Key: "internet", Name: "internet", Kind: "internet"}
	for _, r := range e.rules {
		if r.Key == "EVENT_DROPOUT" {
			if st := e.state(r, s); st.active {
				detail := "down for " + human.Dur(d)
				if paused {
					detail += " when monitoring paused"
				}
				if verdict != "" {
					detail += ", pings stopped: " + verdict
				}
				e.end(t, r, s, st, detail)
			}
		}
	}
}

// Signal is a check's condition starting (on) or ending, or a one-off
// (once): watch and cond name the rules it matches.
func (e *RulesEngine) Signal(t time.Time, watch, cond string, on, once bool, detail string) {
	if e == nil {
		return
	}
	s := Subject{Key: watch, Name: watch, Kind: watch}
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
			e.end(t, r, s, st, detail+" (lasted "+human.Dur(t.Sub(st.since))+")")
		}
	}
}

// ---- events and incidents ----

func (e *RulesEngine) fire(t time.Time, r config.Rule, s Subject, st *ruleState, point bool, detail string) {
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
	step := logstore.IncStep{T: t.Unix(), Sev: r.Severity.String(), Title: r.Title, Detail: detail}
	in := e.incidentFor(t, r)
	if in == nil && r.Severity < config.SevMedium {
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
			in.active[r.Key+"|"+s.Key] = true
		}
		in.last = t
		// A quiet event counts as a repeat of its step, unless the incident
		// has no title yet (one it opened, #72): then it's the opening step.
		if quiet && in.title != "" {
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

func (e *RulesEngine) end(t time.Time, r config.Rule, s Subject, st *ruleState, detail string) {
	st.active = false
	e.out.Line(t, fmt.Sprintf("EVENT END %s %s: %s", r.Severity, r.Title, detail))
	if st.shownAt.Equal(st.start) && e.out.Shown != nil {
		e.out.Shown(t, r, s, stateKey(r, s, st, false, t), logstore.IncStep{T: t.Unix(), End: true, Sev: r.Severity.String(), Title: r.Title, Detail: detail})
	}
	for _, in := range e.inc {
		k := r.Key + "|" + s.Key
		if in.active[k] {
			delete(in.active, k)
			in.last = t
			if st.shownAt.Equal(st.start) {
				in.add(logstore.IncStep{T: t.Unix(), End: true, Sev: r.Severity.String(), Title: r.Title, Detail: detail})
			}
		}
	}
}

// stateKey pairs an event with its end: the rule, what it watched, and when
// it started.
func stateKey(r config.Rule, s Subject, st *ruleState, point bool, t time.Time) string {
	if !point {
		t = st.start
	}
	return fmt.Sprintf("%s|%s|%d", r.Key, s.Key, t.Unix())
}

func (in *incident) add(s logstore.IncStep) {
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
func (e *RulesEngine) incidentFor(t time.Time, r config.Rule) *incident {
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
	if r.Severity < config.SevMedium {
		return nil
	}
	// The ID comes from what's in the log alone (one incident per scope can
	// open each second), so the analyser gives the same one live and later.
	in := &incident{id: fmt.Sprintf("inc-%d-%s", t.Unix(), scope), scope: scope, start: t, last: t, sev: r.Severity, active: map[string]bool{}}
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
func (e *RulesEngine) hold(t time.Time, scope string, step logstore.IncStep) {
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

// Tick closes incidents that have been quiet long enough. stopping closes
// them all (the monitor is stopping).
func (e *RulesEngine) Tick(t time.Time, stopping bool) {
	if e == nil {
		return
	}
	if stopping { // end whatever is still going
		for _, k := range human.SortedKeys(e.st) {
			if st := e.st[k]; st.active && !st.start.IsZero() && st.hits == nil {
				e.end(t, st.rule, st.subj, st, st.subj.Name+", the monitor stopped")
			}
		}
	}
	if !stopping && t.Sub(e.pruned) >= time.Hour {
		e.prune(t)
	}
	for _, scope := range human.SortedKeys(e.inc) {
		in := e.inc[scope]
		if !stopping && (len(in.active) > 0 || t.Sub(in.last) < incidentQuiet) {
			continue
		}
		end := in.last
		if stopping {
			end = t
		}
		e.close(t, scope, end)
	}
}

// close gives out a scope's incident, which ended at end.
func (e *RulesEngine) close(t time.Time, scope string, end time.Time) {
	in := e.inc[scope]
	delete(e.inc, scope)
	r := in.rec(end, false)
	e.out.Line(t, fmt.Sprintf("INCIDENT %s %s: %d events from %s to %s (%s)", in.sev, in.title, len(in.steps)+in.more,
		in.start.Format("15:04:05"), end.Format("15:04:05"), human.Dur(end.Sub(in.start))))
	if e.out.Incident != nil {
		e.out.Incident(t, r)
	}
}

// Pause ends what's still going at t, the last ping before a pause (the
// computer slept, or no pings ran), and closes the incidents there: nothing
// was measured in the pause, so it isn't part of them (#125). Streaks and
// windows start afresh after it. An adapter that's down stays down: the log
// says when it comes back.
func (e *RulesEngine) Pause(t time.Time) {
	if e == nil {
		return
	}
	for _, k := range human.SortedKeys(e.st) {
		if st := e.st[k]; st.active && !st.start.IsZero() && st.hits == nil && st.rule.Watch.Kind != config.WatchAdapter {
			e.end(later(t, st.start), st.rule, st.subj, st, st.subj.Name+", monitoring paused")
		}
	}
	for _, scope := range human.SortedKeys(e.inc) {
		e.close(t, scope, e.inc[scope].last)
	}
	e.Reset()
}

// later is the later of two times.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// prune forgets subjects with no ping for subjectIdle (hops whose address
// changed): their rule states, unless one is still going, and their last RTT.
func (e *RulesEngine) prune(t time.Time) {
	e.pruned = t
	for key, at := range e.seen {
		if t.Sub(at) < subjectIdle {
			continue
		}
		busy := false
		for k, st := range e.st {
			if st.subj.Key != key {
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

// Open lists the incidents still going, oldest first.
func (e *RulesEngine) Open() []logstore.Rec {
	if e == nil {
		return nil
	}
	var out []logstore.Rec
	for _, in := range e.inc {
		out = append(out, in.rec(time.Time{}, true))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Start < out[b].Start })
	return out
}

// Reset forgets streaks and windows, at a pause: the gap would otherwise look
// like loss, or stretch a window.
func (e *RulesEngine) Reset() {
	if e == nil {
		return
	}
	for _, st := range e.st {
		st.streak, st.since, st.hits, st.win, st.short = 0, time.Time{}, nil, nil, nil
	}
	e.prevRTT = map[string]float64{}
}

// QualityTitles gives the internet quality rules that were active this
// minute (the minute counts as degraded), and starts a new minute.
func (e *RulesEngine) QualityTitles() string {
	if e == nil {
		return ""
	}
	t := human.SortedKeys(e.quality)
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

func (w *window) add(t time.Time, x Sample) {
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
	case config.CondLoss:
		return human.Pct(lost, sent), full && sent > 0
	case config.CondLatency:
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
