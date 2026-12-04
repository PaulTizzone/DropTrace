package main

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Event rules live in events.conf, one per line:
//
//	EVENT_<NAME>="severity | watch | condition [| options]"
//
// The name becomes the title (CONSECUTIVE_LOSS -> "Consecutive loss"), so
// people can add their own rules with any name. This file only parses and
// checks them; the monitor decides when they fire.

// Severity orders events. sevOff disables a rule (or an alert channel).
type Severity int

const (
	sevOff Severity = iota - 1
	sevInfo
	sevLow
	sevMedium
	sevHigh
	sevCritical
)

var severityNames = []string{"info", "low", "medium", "high", "critical"}

func (s Severity) String() string {
	if s < sevInfo || int(s) >= len(severityNames) {
		return "off"
	}
	return severityNames[s]
}

func parseSeverity(s string) (Severity, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "off" {
		return sevOff, nil
	}
	for i, n := range severityNames {
		if n == s {
			return Severity(i), nil
		}
	}
	return sevOff, fmt.Errorf("%q isn't a severity (info, low, medium, high, critical or off)", s)
}

// What a rule watches.
const (
	watchAnyTarget  = "any target"
	watchAllTargets = "all targets"
	watchTarget     = "target"
	watchRouter     = "router"
	watchHop        = "hop"
	watchAnyHop     = "any hop"
	watchInternet   = "internet"
	watchIPv6       = "ipv6"
	watchDNS        = "dns"
	watchTCP        = "tcp"
	watchPublicIP   = "public ip"
	watchRoute      = "route"
	watchAdapter    = "adapter"
	watchSystem     = "system"
)

// The watch list, in the order the rule builder offers them.
var watchKinds = []string{watchAnyTarget, watchAllTargets, watchTarget, watchRouter, watchHop, watchAnyHop,
	watchInternet, watchIPv6, watchDNS, watchTCP, watchPublicIP, watchRoute, watchAdapter, watchSystem}

// pingWatches are the watches made of pings, which counted, timed and
// quality conditions apply to.
var pingWatches = []string{watchAnyTarget, watchAllTargets, watchTarget, watchRouter, watchHop, watchAnyHop, watchInternet, watchIPv6}

type Watch struct {
	Kind string
	IP   net.IP // watchTarget
	Hop  int    // watchHop
}

func (w Watch) String() string {
	switch w.Kind {
	case watchTarget:
		return "target " + w.IP.String()
	case watchHop:
		return "hop " + strconv.Itoa(w.Hop)
	}
	return w.Kind
}

// Condition kinds.
const (
	condLost     = "lost"     // N lost [in a row | within T]
	condSlow     = "slow"     // N replies over X [in a row | within T]
	condLoss     = "loss"     // loss over X% for T
	condLatency  = "latency"  // latency over X for T
	condJitter   = "jitter"   // jitter over Xms for T
	condDown     = "down"     // down for T
	condDropouts = "dropouts" // N dropouts within T
	// The rest are fixed phrases.
	condFails        = "fails"
	condAllLookups   = "all lookups fail"
	condSystemFails  = "system fails"
	condAnyFails     = "any check fails"
	condChanges      = "changes"
	condGoesDown     = "goes down"
	condClock        = "clock not synced"
	condDisk         = "disk below DISK_MIN_FREE"
	condMonitorStart = "monitor starts or stops"
)

// phraseWatches says which watches each fixed phrase makes sense for.
var phraseWatches = map[string][]string{
	condFails:        {watchDNS, watchTCP, watchPublicIP},
	condAllLookups:   {watchDNS},
	condSystemFails:  {watchDNS},
	condAnyFails:     {watchDNS, watchTCP},
	condChanges:      {watchPublicIP, watchRoute},
	condGoesDown:     {watchAdapter},
	condClock:        {watchSystem},
	condDisk:         {watchSystem},
	condMonitorStart: {watchSystem},
}

// Latency limits can name LATENCY_HIGH or LATENCY_SEVERE instead of a number,
// so "auto" (per target, from the baseline) flows into the rules.
const (
	limitHigh   = "LATENCY_HIGH"
	limitSevere = "LATENCY_SEVERE"
)

type Condition struct {
	Kind   string
	Count  int           // lost, slow, dropouts
	InARow bool          // lost, slow
	Window time.Duration // lost, slow ("within"), dropouts
	For    time.Duration // loss, latency, jitter, down
	Value  float64       // ms or %, when Limit is ""
	Limit  string        // limitHigh or limitSevere
}

func (c Condition) String() string {
	limit := func() string {
		if c.Limit != "" {
			return c.Limit
		}
		return fmtNum(c.Value) + "ms"
	}
	tail := func() string {
		switch {
		case c.InARow:
			return " in a row"
		case c.Window > 0:
			return " within " + fmtRuleDur(c.Window)
		}
		return ""
	}
	switch c.Kind {
	case condLost:
		return strconv.Itoa(c.Count) + " lost" + tail()
	case condSlow:
		w := "replies"
		if c.Count == 1 {
			w = "reply"
		}
		return fmt.Sprintf("%d %s over %s%s", c.Count, w, limit(), tail())
	case condLoss:
		return "loss over " + fmtNum(c.Value) + "% for " + fmtRuleDur(c.For)
	case condLatency:
		return "latency over " + limit() + " for " + fmtRuleDur(c.For)
	case condJitter:
		return "jitter over " + fmtNum(c.Value) + "ms for " + fmtRuleDur(c.For)
	case condDown:
		return "down for " + fmtRuleDur(c.For)
	case condDropouts:
		return fmt.Sprintf("%d dropouts within %s", c.Count, fmtRuleDur(c.Window))
	}
	return c.Kind
}

type Rule struct {
	Key      string // EVENT_CONSECUTIVE_LOSS
	Title    string // Consecutive loss
	Severity Severity
	Watch    Watch
	Cond     Condition
	Alert    string        // "", "always" or "never"
	Cooldown time.Duration // 0: the default
}

func (r Rule) Off() bool { return r.Severity == sevOff }

// String writes the rule back in its canonical form.
func (r Rule) String() string {
	s := r.Severity.String() + " | " + r.Watch.String() + " | " + r.Cond.String()
	var opts []string
	if r.Alert != "" {
		opts = append(opts, "alert="+r.Alert)
	}
	if r.Cooldown > 0 {
		opts = append(opts, "cooldown="+fmtRuleDur(r.Cooldown))
	}
	if len(opts) > 0 {
		s += " | " + strings.Join(opts, " ")
	}
	return s
}

var eventKeyRe = regexp.MustCompile(`^EVENT_[A-Z0-9][A-Z0-9_]*$`)

// isEventKey says whether k names an event rule (a built-in one or the
// person's own).
func isEventKey(k string) bool { return eventKeyRe.MatchString(k) }

// ruleTitle turns EVENT_IPV6_DOWN into "IPv6 down".
func ruleTitle(key string) string {
	words := strings.Split(strings.ToLower(strings.TrimPrefix(key, "EVENT_")), "_")
	fix := map[string]string{"ipv6": "IPv6", "ipv4": "IPv4", "dns": "DNS", "tcp": "TCP", "ip": "IP", "isp": "ISP",
		"lan": "LAN", "wan": "WAN", "wifi": "Wi-Fi", "nbn": "NBN", "mtu": "MTU", "cgnat": "CGNAT"}
	var out []string
	for i, w := range words {
		if w == "" {
			continue
		}
		if f, ok := fix[w]; ok {
			w = f
		} else if i == 0 {
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// parseRule reads one rule's value. Every problem is a plain sentence the
// Settings page and `check` can show as it is.
func parseRule(key, value string) (Rule, error) {
	r := Rule{Key: key, Title: ruleTitle(key)}
	parts := strings.Split(value, "|")
	for i := range parts {
		parts[i] = strings.Join(strings.Fields(parts[i]), " ")
	}
	if len(parts) < 3 || len(parts) > 4 {
		return r, fmt.Errorf("must be \"severity | watch | condition\", with options after a fourth | if wanted")
	}
	var err error
	if r.Severity, err = parseSeverity(parts[0]); err != nil {
		return r, err
	}
	if r.Watch, err = parseWatch(parts[1]); err != nil {
		return r, err
	}
	if r.Cond, err = parseCondition(parts[2]); err != nil {
		return r, err
	}
	if err = checkWatchCondition(r.Watch, r.Cond); err != nil {
		return r, err
	}
	if len(parts) == 4 {
		for _, o := range strings.FieldsFunc(parts[3], func(c rune) bool { return c == ' ' || c == ',' }) {
			k, v, ok := strings.Cut(strings.ToLower(o), "=")
			switch {
			case !ok:
				return r, fmt.Errorf("option %q must be name=value (alert=always, alert=never or cooldown=5m)", o)
			case k == "alert" && (v == "always" || v == "never"):
				r.Alert = v
			case k == "alert":
				return r, fmt.Errorf("alert must be always or never (got %q)", v)
			case k == "cooldown":
				d, err := parseRuleDur(v)
				if err != nil {
					return r, fmt.Errorf("cooldown: %v", err)
				}
				r.Cooldown = d
			default:
				return r, fmt.Errorf("unknown option %q (use alert= or cooldown=)", k)
			}
		}
	}
	return r, nil
}

func parseWatch(s string) (Watch, error) {
	l := strings.ToLower(s)
	switch {
	case strings.HasPrefix(l, "target "):
		ip := net.ParseIP(strings.Trim(strings.TrimSpace(s[len("target "):]), "[]"))
		if ip == nil {
			return Watch{}, fmt.Errorf("%q: \"target\" needs an IP address, e.g. target 1.1.1.1", s)
		}
		return Watch{Kind: watchTarget, IP: ip}, nil
	case strings.HasPrefix(l, "hop "):
		n, err := strconv.Atoi(strings.TrimSpace(l[len("hop "):]))
		if err != nil || n < 1 || n > 64 {
			return Watch{}, fmt.Errorf("%q: \"hop\" needs a hop number from 1 to 64, e.g. hop 2", s)
		}
		return Watch{Kind: watchHop, Hop: n}, nil
	case l == "public_ip" || l == "publicip":
		l = watchPublicIP
	}
	for _, k := range watchKinds {
		if k == l && k != watchTarget && k != watchHop {
			return Watch{Kind: k}, nil
		}
	}
	return Watch{}, fmt.Errorf("can't watch %q (choose from any target, all targets, target <ip>, router, hop <n>, any hop, internet, ipv6, dns, tcp, public ip, route, adapter, system)", s)
}

var (
	countRe = regexp.MustCompile(`^(\d+) (lost|repl(?:y|ies) over (\S+))(?: (in a row|within (\S+)))?$`)
	overRe  = regexp.MustCompile(`^(loss|latency|jitter) over (\S+) for (\S+)$`)
	downRe  = regexp.MustCompile(`^down for (\S+)$`)
	dropsRe = regexp.MustCompile(`^(\d+) dropouts? within (\S+)$`)
)

func parseCondition(s string) (Condition, error) {
	l := strings.ToLower(s)
	for p := range phraseWatches {
		if strings.ToLower(p) == l {
			return Condition{Kind: p}, nil
		}
	}
	var c Condition
	var err error
	switch m := countRe.FindStringSubmatch(l); {
	case m != nil:
		c.Count, _ = strconv.Atoi(m[1])
		if c.Count < 1 || c.Count > 10000 {
			return c, fmt.Errorf("%q: the count must be from 1 to 10000", s)
		}
		c.Kind = condLost
		if m[3] != "" {
			c.Kind = condSlow
			if c.Value, c.Limit, err = parseLimit(m[3], "ms"); err != nil {
				return c, fmt.Errorf("%q: %v", s, err)
			}
		}
		switch {
		case m[4] == "in a row":
			c.InARow = true
		case m[5] != "":
			if c.Window, err = parseRuleDur(m[5]); err != nil {
				return c, fmt.Errorf("%q: %v", s, err)
			}
		}
		if c.Count > 1 && !c.InARow && c.Window == 0 {
			return c, fmt.Errorf("%q: with more than one, say \"in a row\" or \"within\" a time, e.g. %d lost in a row", s, c.Count)
		}
		return c, nil
	}
	if m := overRe.FindStringSubmatch(l); m != nil {
		c.Kind = m[1]
		unit := "ms"
		if c.Kind == condLoss {
			unit = "%"
		}
		if c.Value, c.Limit, err = parseLimit(m[2], unit); err != nil {
			return c, fmt.Errorf("%q: %v", s, err)
		}
		if c.Limit != "" && c.Kind != condLatency {
			return c, fmt.Errorf("%q: only latency can use %s", s, c.Limit)
		}
		if c.Kind == condLoss && c.Value >= 100 {
			return c, fmt.Errorf("%q: loss must be under 100%%", s)
		}
		if c.For, err = parseRuleDur(m[3]); err != nil {
			return c, fmt.Errorf("%q: %v", s, err)
		}
		return c, nil
	}
	if m := downRe.FindStringSubmatch(l); m != nil {
		c.Kind = condDown
		if c.For, err = parseRuleDur(m[1]); err != nil {
			return c, fmt.Errorf("%q: %v", s, err)
		}
		return c, nil
	}
	if m := dropsRe.FindStringSubmatch(l); m != nil {
		c.Kind = condDropouts
		c.Count, _ = strconv.Atoi(m[1])
		if c.Count < 1 {
			return c, fmt.Errorf("%q: the count must be 1 or more", s)
		}
		if c.Window, err = parseRuleDur(m[2]); err != nil {
			return c, fmt.Errorf("%q: %v", s, err)
		}
		return c, nil
	}
	return c, fmt.Errorf("don't understand the condition %q (e.g. \"4 lost in a row\", \"latency over 150ms for 2m\", \"down for 60s\")", s)
}

// parseLimit reads "150ms", "150", "10%", "LATENCY_HIGH" or "LATENCY_SEVERE".
func parseLimit(s, unit string) (float64, string, error) {
	switch strings.ToUpper(s) {
	case limitHigh, "HIGH":
		return 0, limitHigh, nil
	case limitSevere, "SEVERE":
		return 0, limitSevere, nil
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, unit), 64)
	if err != nil || v <= 0 {
		if unit == "%" {
			return 0, "", fmt.Errorf("%q isn't a percentage like 10%%", s)
		}
		return 0, "", fmt.Errorf("%q isn't a time in ms like 150ms (or LATENCY_HIGH / LATENCY_SEVERE)", s)
	}
	return v, "", nil
}

// parseRuleDur reads "60s", "2m", "1h", "1h30m" or "1d". Rules work in whole
// seconds or more.
func parseRuleDur(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	var d time.Duration
	var err error
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var v int
		v, err = strconv.Atoi(n)
		d = time.Duration(v) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(s)
	}
	if err != nil || d < time.Second || d > 7*24*time.Hour {
		return 0, fmt.Errorf("%q isn't a time from 1s to 7d, like 30s, 5m or 1h", s)
	}
	return d, nil
}

// fmtRuleDur writes a duration the way people write rules: 90s, 5m, 1h30m.
func fmtRuleDur(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d >= time.Hour && d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h" + strconv.Itoa(int(d%time.Hour/time.Minute)) + "m"
	case d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return strconv.Itoa(int(d/time.Second)) + "s"
}

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func checkWatchCondition(w Watch, c Condition) error {
	allowed := pingWatches
	switch c.Kind {
	case condDropouts:
		allowed = []string{watchInternet, watchAllTargets, watchIPv6}
	case condLost, condSlow, condLoss, condLatency, condJitter, condDown:
	default:
		allowed = phraseWatches[c.Kind]
	}
	for _, a := range allowed {
		if a == w.Kind {
			return nil
		}
	}
	return fmt.Errorf("%q doesn't apply to %s (it works with: %s)", c.String(), w.String(), strings.Join(allowed, ", "))
}

// parseRules reads every EVENT_ key in the settings. Rules come out in a
// stable order: the built-in ones as shipped, then the person's own by name.
func parseRules(raw map[string]string) ([]Rule, map[string]string) {
	var keys []string
	for k := range raw {
		if isEventKey(k) {
			keys = append(keys, k)
		}
	}
	order := map[string]int{}
	for i, d := range settingDefs {
		order[d.Key] = i
	}
	sort.Slice(keys, func(a, b int) bool {
		oa, ka := order[keys[a]]
		ob, kb := order[keys[b]]
		if ka != kb {
			return ka
		}
		if ka {
			return oa < ob
		}
		return keys[a] < keys[b]
	})
	var rules []Rule
	errs := map[string]string{}
	for _, k := range keys {
		if strings.TrimSpace(raw[k]) == "" {
			continue // an empty value removes a rule
		}
		r, err := parseRule(k, raw[k])
		if err != nil {
			errs[k] = err.Error()
			continue
		}
		rules = append(rules, r)
	}
	return rules, errs
}

// Rule returns the rule with this key, if it's set and on.
func (c *Config) Rule(key string) (Rule, bool) {
	for _, r := range c.Rules {
		if r.Key == key && !r.Off() {
			return r, true
		}
	}
	return Rule{}, false
}

// interimKinds maps the monitor's event kinds to the rules that stand for
// them, for webhooks, until alerts follow severities (v1 commit 5).
var interimKinds = map[string][]string{
	"dropout":   {"EVENT_DROPOUT", "EVENT_EXTENDED_OUTAGE", "EVENT_REPEATED_DROPOUTS"},
	"degraded":  {"EVENT_HEAVY_PACKET_LOSS", "EVENT_SEVERE_LATENCY", "EVENT_HIGH_JITTER"},
	"target":    {"EVENT_CONSECUTIVE_LOSS", "EVENT_ROUTER_UNREACHABLE"},
	"ipv6":      {"EVENT_IPV6_DOWN"},
	"dns":       {"EVENT_DNS_OUTAGE", "EVENT_DNS_SERVER_FAILING"},
	"tcp":       {"EVENT_TCP_FAILING"},
	"public_ip": {"EVENT_PUBLIC_IP_CHANGED"},
	"route":     {"EVENT_ROUTE_CHANGED"},
	"monitor":   {"EVENT_MONITOR"},
	"cleanup":   {"EVENT_LOW_DISK_SPACE"},
	"adapter":   {"EVENT_ADAPTER_DOWN"},
}

// deriveInterim fills in what's worked out from the rules: the dropout count
// (EVENT_DROPOUT, also used for single targets and the router going down),
// the charts' threshold lines, and the webhook kinds.
func (c *Config) deriveInterim() {
	c.DropAfter = 3
	if r, ok := c.Rule("EVENT_DROPOUT"); ok && r.Cond.Count > 0 {
		c.DropAfter = r.Cond.Count
	}
	c.DegLoss, c.DegJitter = 0, 0
	c.DegLatency = c.LatencyHigh
	if c.DegLatency == 0 {
		c.DegLatency = fallbackLatencyHigh
	}
	for _, r := range c.Rules {
		if r.Off() || r.Watch.Kind != watchInternet {
			continue
		}
		switch {
		case r.Cond.Kind == condLoss && c.DegLoss == 0:
			c.DegLoss = r.Cond.Value
		case r.Cond.Kind == condJitter && c.DegJitter == 0:
			c.DegJitter = r.Cond.Value
		}
	}
	c.WebhookEvents = map[string]bool{}
	for kind, keys := range interimKinds {
		for _, k := range keys {
			r, ok := c.Rule(k)
			if !ok || r.Alert == "never" {
				continue
			}
			if r.Alert == "always" || (c.WebhookSeverity != sevOff && r.Severity >= c.WebhookSeverity) {
				c.WebhookEvents[kind] = true
			}
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
