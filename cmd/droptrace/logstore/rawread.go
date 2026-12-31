// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// Reading the raw log back (docs/log-format.md). Each line parses into what
// raw.go made it from.

// RawEntry is one entry of the raw log: a line, and any indented lines under it.
type RawEntry struct {
	T    time.Time
	Kind string   // one of RawKinds, or "" for a line this format doesn't have
	Text string   // the rest of the line, after the kind
	More []string // the indented lines under it (a traceroute's hops), indent removed
}

// RawKinds are the raw log's lines. The two triggers are written between
// "***" marks: "*** DROPOUT DETECTED *** no internet target...".
var RawKinds = []string{"DROPTRACE", "START", "SETTINGS", "STOP", "PING", "TRACEROUTE", "DNS", "TCP", "TLS", "MTU", "PUBLIC IP",
	"ROUTER", "CLOCK", "SLEEP", "RESUME", "ADAPTER", "WIFI", "TRAFFIC", "ADDRESS", "SPEEDTEST", "DIAGNOSTICS", "DROPOUT DETECTED", "CONNECTION RESTORED"}

// ParseRawLine reads one "[time] KIND text" line.
func ParseRawLine(line string) (RawEntry, bool) {
	if len(line) < 28 || line[0] != '[' || line[26] != ']' || line[27] != ' ' {
		return RawEntry{}, false
	}
	t, err := time.Parse(human.TsFormat, line[1:26])
	if err != nil {
		return RawEntry{}, false
	}
	e := RawEntry{T: t, Text: line[28:]}
	body := e.Text
	if rest, ok := strings.CutPrefix(body, "*** "); ok {
		if kind, after, ok := strings.Cut(rest, " ***"); ok && (kind == "DROPOUT DETECTED" || kind == "CONNECTION RESTORED") {
			e.Kind, e.Text = kind, strings.TrimPrefix(after, " ")
		}
		return e, true
	}
	for _, k := range RawKinds {
		if body == k || strings.HasPrefix(body, k+" ") {
			e.Kind, e.Text = k, strings.TrimPrefix(body[len(k):], " ")
			break
		}
	}
	return e, true
}

// ReadRaw calls fn for each entry of a raw log, in the order they were
// written, until fn returns false. Lines that aren't entries are skipped.
func ReadRaw(r io.Reader, fn func(RawEntry) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var cur *RawEntry
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, " ") {
			if cur != nil {
				cur.More = append(cur.More, strings.TrimLeft(line, " "))
			}
			continue
		}
		if cur != nil && !fn(*cur) {
			return nil
		}
		cur = nil
		if e, ok := ParseRawLine(line); ok {
			cur = &e
		}
	}
	if cur != nil {
		fn(*cur)
	}
	return sc.Err()
}

// RawHeader is what a DROPTRACE line says.
type RawHeader struct {
	Format                       int
	Version, Edition, Host, Zone string
}

var headerRe = regexp.MustCompile(`^log format (\d+); DropTrace (\S+) \(([^)]*)\); host (.*); time zone (.*)$`)

// ParseHeader reads a DROPTRACE line's text. Only the format is needed: a
// header from another format still gives it, so the reader can refuse it.
func ParseHeader(text string) (RawHeader, error) {
	m := headerRe.FindStringSubmatch(text)
	if m == nil {
		if f, ok := leadingFormat(text); ok {
			return RawHeader{Format: f}, nil
		}
		return RawHeader{}, errors.New("not a DROPTRACE line")
	}
	f, _ := strconv.Atoi(m[1])
	return RawHeader{Format: f, Version: m[2], Edition: m[3], Host: m[4], Zone: m[5]}, nil
}

func leadingFormat(text string) (int, bool) {
	rest, ok := strings.CutPrefix(text, "log format ")
	if !ok {
		return 0, false
	}
	n, _, _ := strings.Cut(rest, ";")
	f, err := strconv.Atoi(n)
	return f, err == nil
}

var startRe = regexp.MustCompile(`^DropTrace (\S+) \(([^)]*)\), log format (\d+)$`)

// ParseStart reads a START line's text: the version and edition that started,
// and the format it writes.
func ParseStart(text string) (version, edition string, format int, err error) {
	m := startRe.FindStringSubmatch(text)
	if m == nil {
		return "", "", 0, errors.New("not a START line")
	}
	f, _ := strconv.Atoi(m[3])
	return m[1], m[2], f, nil
}

// RawSettings is what a SETTINGS line records.
type RawSettings struct {
	Targets, Targets6       []string // "8.8.8.8 (Google)"
	Lan                     []string // LAN_ADDRESSES, as targets are: "192.168.1.2 (modem)"
	PingEvery, PingTimeout  float64  // seconds
	TraceEvery              float64
	TraceMaxHops            int
	DropAfter               int // rounds
	Router, Hops, Interface string
	DNS, TCP, TLS, PublicIP string // as written: "every 60s: ...", or "off"
	MTU, IPv6               string // MTU as written: "every 3600s to 8.8.8.8", or "off"
}

var (
	settingsPingRe  = regexp.MustCompile(`^ping every ([0-9.]+)s, timeout ([0-9.]+)s$`)
	settingsTraceRe = regexp.MustCompile(`^traceroute every ([0-9.]+)s, ([0-9]+) hops max$`)
	settingsDropRe  = regexp.MustCompile(`^dropout after ([0-9]+) rounds?$`)
)

// ParseSettings reads a SETTINGS line's text. Parts it doesn't know are left out.
func ParseSettings(text string) RawSettings {
	var s RawSettings
	for _, part := range strings.Split(text, "; ") {
		switch {
		case strings.HasPrefix(part, "targets "):
			s.Targets = SplitTargets(strings.TrimPrefix(part, "targets "))
		case strings.HasPrefix(part, "IPv6 targets "):
			s.Targets6 = SplitTargets(strings.TrimPrefix(part, "IPv6 targets "))
			s.IPv6 = "on"
		case part == "IPv6 off":
			s.IPv6 = "off"
		case settingsPingRe.MatchString(part):
			m := settingsPingRe.FindStringSubmatch(part)
			s.PingEvery, _ = strconv.ParseFloat(m[1], 64)
			s.PingTimeout, _ = strconv.ParseFloat(m[2], 64)
		case settingsTraceRe.MatchString(part):
			m := settingsTraceRe.FindStringSubmatch(part)
			s.TraceEvery, _ = strconv.ParseFloat(m[1], 64)
			s.TraceMaxHops, _ = strconv.Atoi(m[2])
		case settingsDropRe.MatchString(part):
			s.DropAfter, _ = strconv.Atoi(settingsDropRe.FindStringSubmatch(part)[1])
		case part == "LAN off":
		case strings.HasPrefix(part, "LAN "):
			s.Lan = SplitTargets(strings.TrimPrefix(part, "LAN "))
		case strings.HasPrefix(part, "router "):
			s.Router = strings.TrimPrefix(part, "router ")
		case strings.HasPrefix(part, "hops "):
			s.Hops = strings.TrimPrefix(part, "hops ")
		case strings.HasPrefix(part, "interface "):
			s.Interface = strings.TrimPrefix(part, "interface ")
		case strings.HasPrefix(part, "DNS "):
			s.DNS = strings.TrimPrefix(part, "DNS ")
		case strings.HasPrefix(part, "TCP "):
			s.TCP = strings.TrimPrefix(part, "TCP ")
		case strings.HasPrefix(part, "TLS "):
			s.TLS = strings.TrimPrefix(part, "TLS ")
		case strings.HasPrefix(part, "path MTU "):
			s.MTU = strings.TrimPrefix(part, "path MTU ")
		case strings.HasPrefix(part, "public IP "):
			s.PublicIP = strings.TrimPrefix(part, "public IP ")
		}
	}
	return s
}

// SplitTargets splits "8.8.8.8 (Google), 1.1.1.1 (Cloud, flare)" at the
// commas outside brackets.
func SplitTargets(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

// ParsePing reads a PING line's text.
func ParsePing(text string) ([]Reply, error) {
	var out []Reply
	for _, seg := range strings.Split(text, " | ") {
		f := strings.Split(seg, " ")
		var r Reply
		switch len(f) {
		case 2:
			r.IP = f[0]
		case 3:
			r.Probe, r.IP = f[0], f[1]
			if r.Probe != "router" && r.Probe != "lan" {
				n, ok := strings.CutPrefix(r.Probe, "hop")
				if v, err := strconv.Atoi(n); !ok || err != nil || v < 1 || n != strconv.Itoa(v) {
					return nil, fmt.Errorf("unknown probe %q", r.Probe)
				}
			}
		default:
			return nil, fmt.Errorf("can't read %q", seg)
		}
		if net.ParseIP(r.IP) == nil {
			return nil, fmt.Errorf("%q isn't an IP address", r.IP)
		}
		v := f[len(f)-1]
		switch v {
		case NoReply, Unreachable, Expired, NotSent:
			r.Fail = v
		default:
			ms, err := parseMs(v)
			if err != nil {
				return nil, fmt.Errorf("%q isn't a reply time", v)
			}
			r.RTT = ms
		}
		out = append(out, r)
	}
	return out, nil
}

// parseMs reads a time in milliseconds with one decimal place: "12.4".
func parseMs(v string) (float64, error) {
	whole, frac, ok := strings.Cut(v, ".")
	if !ok || len(frac) != 1 || whole == "" || strings.Trim(whole+frac, "0123456789") != "" {
		return 0, errors.New("not a time")
	}
	return strconv.ParseFloat(v, 64)
}

// CutDropout reads the mark on a TCP line's text from the checks during a
// dropout: the rest of the text, and whether it was there.
func CutDropout(text string) (string, bool) {
	return strings.CutPrefix(text, DuringDropout+" ")
}

// ParseChecks reads a DNS or TCP line's text (after CutDropout, for TCP).
func ParseChecks(text string) ([]Check, error) {
	var out []Check
	for _, seg := range strings.Split(text, " | ") {
		if label, why, ok := strings.Cut(seg, " failed ("); ok && strings.HasSuffix(why, ")") && label != "" {
			out = append(out, Check{Label: label, Err: strings.TrimSuffix(why, ")")})
			continue
		}
		i := strings.LastIndex(seg, " ")
		if i <= 0 {
			return nil, fmt.Errorf("can't read %q", seg)
		}
		ms, err := parseMs(seg[i+1:])
		if err != nil {
			return nil, fmt.Errorf("can't read %q", seg)
		}
		out = append(out, Check{Label: seg[:i], OK: true, Ms: ms})
	}
	return out, nil
}

// ParseTLS reads a TLS line's text.
func ParseTLS(text string) ([]TLSCheck, error) {
	var out []TLSCheck
	for _, seg := range strings.Split(text, " | ") {
		label, rest, ok := strings.Cut(seg, " ")
		if !ok || label == "" || label != clean(label) {
			return nil, fmt.Errorf("can't read %q", seg)
		}
		c := TLSCheck{Label: label}
		if why, ok := strings.CutPrefix(rest, "failed ("); ok && strings.HasSuffix(why, ")") {
			c.Err = strings.TrimSuffix(why, ")")
			out = append(out, c)
			continue
		}
		conn, hs, ok := strings.Cut(rest, ", handshake ")
		v, ok2 := strings.CutPrefix(conn, "connect ")
		if !ok || !ok2 {
			return nil, fmt.Errorf("can't read %q", seg)
		}
		ms, err := parseMs(v)
		if err != nil {
			return nil, fmt.Errorf("can't read %q", seg)
		}
		c.Connected, c.ConnectMs = true, ms
		if why, ok := strings.CutPrefix(hs, "failed ("); ok && strings.HasSuffix(why, ")") {
			c.Err = strings.TrimSuffix(why, ")")
		} else if c.Ms, err = parseMs(hs); err != nil {
			return nil, fmt.Errorf("can't read %q", seg)
		} else {
			c.OK = true
		}
		out = append(out, c)
	}
	return out, nil
}

var mtuRe = regexp.MustCompile(`^to (\S+): (?:failed \((.*)\)|([1-9]\d{2,4}) bytes got through(?: \(the most tried\)|; ([1-9]\d{2,4}) (?:got no reply|refused by this computer \(too big for its adapter\)|refused by (\S+)(?: \(next-hop MTU (\d{1,5})\))?)))$`)

// ParseMTU reads an MTU line's text.
func ParseMTU(text string) (netprobe.MTUResult, error) {
	m := mtuRe.FindStringSubmatch(text)
	if m == nil || m[1] != clean(m[1]) || m[5] != clean(m[5]) {
		return netprobe.MTUResult{}, fmt.Errorf("can't read %q", text)
	}
	r := netprobe.MTUResult{Dst: m[1], Err: m[2], By: m[5]}
	r.Largest, _ = strconv.Atoi(m[3])
	r.Next, _ = strconv.Atoi(m[4])
	r.NextHop, _ = strconv.Atoi(m[6])
	if r.By == "" && strings.Contains(text, "refused by this computer") {
		r.By = netprobe.MTUHere
	}
	if m[2] == "" && r.Largest == 0 {
		return netprobe.MTUResult{}, fmt.Errorf("can't read %q", text)
	}
	return r, nil
}

// RawTrace is a TRACEROUTE entry.
type RawTrace struct {
	Reason, Dst string
	MaxHops     int
	Summary     string // how it ended: "reached the target", "stopped after hop 3 (10.0.0.1)", "no hop answered"
	Hops        []netprobe.Hop
}

var (
	traceRe    = regexp.MustCompile(`^\(([^)]+)\) to (\S+), (\d+) hops max: (reached the target|stopped after hop \d+ \(\S+\)|no hop answered)$`)
	traceHopRe = regexp.MustCompile(`^(\d+)  (?:\*|(\S+) +([0-9]+\.[0-9]) ms(  !unreachable)?)$`)
)

// ParseTrace reads a TRACEROUTE entry and its hops.
func ParseTrace(e RawEntry) (RawTrace, error) {
	m := traceRe.FindStringSubmatch(e.Text)
	if m == nil {
		return RawTrace{}, errors.New("not a TRACEROUTE line")
	}
	tr := RawTrace{Reason: m[1], Dst: m[2], Summary: m[4]}
	tr.MaxHops, _ = strconv.Atoi(m[3])
	for _, l := range e.More {
		h := traceHopRe.FindStringSubmatch(l)
		if h == nil {
			return RawTrace{}, fmt.Errorf("can't read the hop %q", l)
		}
		hop := netprobe.Hop{IP: h[2], Unreach: h[4] != ""}
		hop.TTL, _ = strconv.Atoi(h[1])
		hop.RTTms, _ = strconv.ParseFloat(h[3], 64)
		tr.Hops = append(tr.Hops, hop)
	}
	if m[4] == "reached the target" && len(tr.Hops) > 0 {
		tr.Hops[len(tr.Hops)-1].Reached = true
	}
	return tr, nil
}

// ParsePublicIP reads a PUBLIC IP line's text: the address, or why the check
// failed.
func ParsePublicIP(text string) (ip, why string, err error) {
	if w, ok := strings.CutPrefix(text, "failed ("); ok && strings.HasSuffix(w, ")") {
		return "", strings.TrimSuffix(w, ")"), nil
	}
	if net.ParseIP(text) == nil {
		return "", "", fmt.Errorf("%q isn't an IP address", text)
	}
	return text, "", nil
}

// ParseRouter reads a ROUTER line's text: the router's address, and the one
// before it ("" when it was first found).
func ParseRouter(text string) (ip, was string, err error) {
	ip, rest, _ := strings.Cut(text, " ")
	if rest != "" {
		w, ok := strings.CutPrefix(rest, "(was ")
		if !ok || !strings.HasSuffix(w, ")") {
			return "", "", fmt.Errorf("can't read %q", text)
		}
		was = strings.TrimSuffix(w, ")")
	}
	if net.ParseIP(ip) == nil || (was != "" && net.ParseIP(was) == nil) {
		return "", "", fmt.Errorf("can't read %q", text)
	}
	return ip, was, nil
}

// ParseClock reads a CLOCK line's text: whether the clock is synchronised,
// and why not.
func ParseClock(text string) (synced bool, why string, err error) {
	if text == "synchronised" {
		return true, "", nil
	}
	if w, ok := strings.CutPrefix(text, "not synchronised ("); ok && strings.HasSuffix(w, ")") {
		return false, strings.TrimSuffix(w, ")"), nil
	}
	return false, "", fmt.Errorf("can't read %q", text)
}

var adapterRe = regexp.MustCompile(`^(.+) (up|down)(?: \((.*)\))?$`)

// ParseAdapter reads an ADAPTER line's text: the adapter, whether it came
// up, and what the system said about it going down.
func ParseAdapter(text string) (name string, up bool, detail string, err error) {
	m := adapterRe.FindStringSubmatch(text)
	if m == nil || (m[2] == "up" && m[3] != "") {
		return "", false, "", fmt.Errorf("can't read %q", text)
	}
	return m[1], m[2] == "up", m[3], nil
}

var wifiRe = regexp.MustCompile(`^(.+) (connected|disconnected|signal (\d{1,3})%)$`)

// ParseWifi reads a WIFI line's text: the adapter, and whether it connected
// or disconnected, or its signal quality (a percentage; 0 for the others).
func ParseWifi(text string) (name string, connected bool, quality int, err error) {
	m := wifiRe.FindStringSubmatch(text)
	if m == nil {
		return "", false, 0, fmt.Errorf("can't read %q", text)
	}
	if m[3] != "" {
		q, _ := strconv.Atoi(m[3])
		return m[1], true, q, nil
	}
	return m[1], m[2] == "connected", 0, nil
}

var trafficRe = regexp.MustCompile(`^(.+) in (\d+\.\d\d) out (\d+\.\d\d) Mbps, busiest second in (\d+\.\d\d) out (\d+\.\d\d)$`)

// ParseTraffic reads a TRAFFIC line's text.
func ParseTraffic(text string) (Traffic, error) {
	m := trafficRe.FindStringSubmatch(text)
	if m == nil {
		return Traffic{}, fmt.Errorf("can't read %q", text)
	}
	t := Traffic{Adapter: m[1]}
	for i, p := range []*float64{&t.In, &t.Out, &t.PeakIn, &t.PeakOut} {
		*p, _ = strconv.ParseFloat(m[i+2], 64)
	}
	return t, nil
}

var (
	healthLinkRe  = regexp.MustCompile(`^(\S(?:.*\S)?) link (\d{1,7}) Mbps(?: (full|half) duplex)?(?: \(was (\d{1,7}) Mbps(?: (full|half) duplex)?\))?$`)
	healthErrRe   = regexp.MustCompile(`^(\S(?:.*\S)?) errors in (\d{1,7})s: (\d{1,18}) receive(?: \((\d{1,18}) CRC\))?, (\d{1,18}) send$`)
	healthDropsRe = regexp.MustCompile(`^(\S(?:.*\S)?) link dropped (\d{1,7}) times? between checks$`)
)

// ParseAdapterHealth reads an ADAPTER line about the adapter's health: its
// link speed, its errors, or its link dropping between checks. Other ADAPTER
// lines (up and down) are for ParseAdapter.
func ParseAdapterHealth(text string) (AdapterHealth, error) {
	n := func(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }
	if m := healthLinkRe.FindStringSubmatch(text); m != nil && m[1] == clean(m[1]) {
		h := AdapterHealth{Adapter: m[1], What: "link", Mbps: int(n(m[2])), Duplex: m[3], WasDuplex: m[5]}
		if m[4] != "" {
			h.WasMbps = int(n(m[4]))
		}
		return h, nil
	}
	if m := healthErrRe.FindStringSubmatch(text); m != nil && m[1] == clean(m[1]) {
		h := AdapterHealth{Adapter: m[1], What: "errors", Secs: int(n(m[2])), Receive: n(m[3]), CRC: -1, Send: n(m[5])}
		if m[4] != "" {
			h.CRC = n(m[4])
		}
		return h, nil
	}
	if m := healthDropsRe.FindStringSubmatch(text); m != nil && m[1] == clean(m[1]) {
		return AdapterHealth{Adapter: m[1], What: "dropped", Drops: int(n(m[2]))}, nil
	}
	return AdapterHealth{}, fmt.Errorf("can't read %q", text)
}

var addressRe = regexp.MustCompile(`^(\S(?:.*\S)?) (IPv4|IPv6 prefix) (none|[0-9a-fA-F.:/, ]+?)(?: \(was (none|[0-9a-fA-F.:/, ]+)\))?$`)

// ParseAddress reads an ADDRESS line's text.
func ParseAddress(text string) (Address, error) {
	m := addressRe.FindStringSubmatch(text)
	if m == nil || m[1] != clean(m[1]) {
		return Address{}, fmt.Errorf("can't read %q", text)
	}
	a := Address{Adapter: m[1], IPv6: m[2] != "IPv4", Changed: m[4] != ""}
	list := func(s string) ([]string, bool) {
		if s == "none" || s == "" {
			return nil, true
		}
		v := strings.Split(s, ", ")
		for _, c := range v {
			ip, _, err := net.ParseCIDR(c)
			if err != nil || (ip.To4() == nil) != a.IPv6 {
				return nil, false
			}
		}
		return v, true
	}
	var ok1, ok2 bool
	a.Now, ok1 = list(m[3])
	a.Was, ok2 = list(m[4])
	if !ok1 || !ok2 {
		return Address{}, fmt.Errorf("can't read %q", text)
	}
	return a, nil
}

var speedRe = regexp.MustCompile(`^(\S+) test(?: \(scheduled ([0-9]{2}:[0-9]{2})\))?: ([0-9.]+) Mbps down( \(capped\))?, ([0-9.]+) Mbps up( \(capped\))?; latency ([0-9.]+|\?) ms idle, ([0-9.]+|\?) ms downloading, ([0-9.]+|\?) ms uploading; used ([0-9.]+) MB down, ([0-9.]+) MB up(?:; took ([0-9]+)s)?(?:; jitter ([0-9.]+) ms)?(?:; loss ([0-9.]+)%)?(?:; connection ([^;]+))?(?:; server (\S+)(?: ([^;]+))?)?(?:; result (\S+))?$`)

// ParseSpeedTest reads a SPEEDTEST line's text. At is left for the caller
// (the line's time).
func ParseSpeedTest(text string) (*SpeedResult, error) {
	m := speedRe.FindStringSubmatch(text)
	if m == nil {
		return nil, fmt.Errorf("can't read %q", text)
	}
	f := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v } // "?" (not measured) reads as 0
	secs, _ := strconv.Atoi(m[12])
	r := &SpeedResult{Mode: m[1], Scheduled: m[2], DownMbps: f(m[3]), DownCapped: m[4] != "", UpMbps: f(m[5]), UpCapped: m[6] != "",
		IdleMs: f(m[7]), DownLoadMs: f(m[8]), UpLoadMs: f(m[9]), DownMB: f(m[10]), UpMB: f(m[11]), Secs: secs, JitterMs: f(m[13]),
		Connection: m[15], Provider: m[16], Server: m[17], ResultURL: m[18]}
	if m[14] != "" {
		loss := f(m[14])
		r.LossPct = &loss
	}
	return r, nil
}

var speedMissedRe = regexp.MustCompile(`^scheduled ([0-9]{2}:[0-9]{2}) not (run|finished): (.+)$`)

// ParseSpeedMissed reads a SPEEDTEST line's text about a scheduled test that
// gave no result. At is left for the caller (the line's time).
func ParseSpeedMissed(text string) (SpeedMissed, error) {
	m := speedMissedRe.FindStringSubmatch(text)
	if m == nil {
		return SpeedMissed{}, fmt.Errorf("can't read %q", text)
	}
	return SpeedMissed{Scheduled: m[1], Started: m[2] == "finished", Why: m[3]}, nil
}

var diagRe = regexp.MustCompile(`^(added|edited|upgraded|deleted) entry ([1-9][0-9]{0,8}) \(from (the desktop app|the web page|the command line)\)(?:; photos sha256 ([0-9a-f]{64}(?:, [0-9a-f]{64}){0,3}))?$`)

// ParseDiagnostics reads a DIAGNOSTICS line's text: what was done to which
// entry, from where, and the entry's photos then.
func ParseDiagnostics(text string) (DiagLine, error) {
	m := diagRe.FindStringSubmatch(text)
	if m == nil {
		return DiagLine{}, fmt.Errorf("can't read %q", text)
	}
	d := DiagLine{Op: m[1], From: m[3]}
	d.ID, _ = strconv.Atoi(m[2])
	if m[4] != "" {
		d.Photos = strings.Split(m[4], ", ")
	}
	return d, nil
}

// ParseStop reads a STOP line's text: how long the monitor ran, as written
// ("3m 12s").
func ParseStop(text string) (string, error) {
	ran, ok := strings.CutPrefix(text, "(ran for ")
	if !ok || !strings.HasSuffix(ran, ")") {
		return "", fmt.Errorf("can't read %q", text)
	}
	return strings.TrimSuffix(ran, ")"), nil
}

// DropoutStarted reads what a DROPOUT DETECTED line says was started:
// whether a traceroute was.
func DropoutStarted(text string) (traceroute bool) {
	_, then, _ := strings.Cut(text, "; ")
	return strings.Contains(then, "traceroute to ")
}
