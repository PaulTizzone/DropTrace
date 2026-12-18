// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// The raw log's lines (docs/log-format.md): what the engine measured, and
// when it decided to measure more. They're all made here, and read back by
// rawread.go, so what's written and what's read can't drift apart.

// The daily files, by extension.
const (
	RawExt    = ".log"        // the raw log: the evidence
	EventsExt = ".events.log" // what was concluded from it
	SystemExt = ".system.log" // DropTrace's own operations
)

// ExportExts are the day's files exports carry. The system log stays behind:
// it has web sign-ins and the router's MAC address. .hits.log is the
// scripts' (they write the earlier format until #20).
var ExportExts = []string{RawExt, ".hits.log", EventsExt}

// How a ping in a PING line failed.
const (
	NoReply     = "*"            // no reply within PING_TIMEOUT
	Unreachable = "!unreachable" // a router said the target can't be reached
	Expired     = "!expired"     // a router said the ping's hop limit ran out
	NotSent     = "!notsent"     // the operating system didn't send it
)

// HeaderLine is the first line of each raw file: the format, and who wrote it.
func HeaderLine(t time.Time) string {
	host, _ := os.Hostname()
	return fmt.Sprintf("DROPTRACE log format %d; DropTrace %s (%s); host %s; time zone %s",
		config.LogFormat, about.Version, about.Edition(), clean(host), ZoneName(t))
}

// StartLine is written each time the monitor starts.
func StartLine() string {
	return fmt.Sprintf("START DropTrace %s (%s), log format %d", about.Version, about.Edition(), config.LogFormat)
}

// StopLine is written when the monitor stops.
func StopLine(ran time.Duration) string {
	return "STOP (ran for " + human.Dur(ran) + ")"
}

// SettingsLine records the settings that shape the measuring. ipv6 says
// whether the IPv6 targets are being pinged (IPV6 "auto" depends on the
// machine having an IPv6 address).
func SettingsLine(cfg *config.Config, ipv6 bool) string {
	names := func(ts []config.Target) string {
		var out []string
		for _, t := range ts {
			out = append(out, clean(t.Name()))
		}
		return strings.Join(out, ", ")
	}
	every := func(what string, d time.Duration, list []string) string {
		if d <= 0 || len(list) == 0 {
			return what + " off"
		}
		return what + " every " + human.Secs(d) + ": " + clean(strings.Join(list, ", "))
	}
	parts := []string{"targets " + names(cfg.Targets)}
	if ipv6 && len(cfg.Targets6) > 0 {
		parts = append(parts, "IPv6 targets "+names(cfg.Targets6))
	} else {
		parts = append(parts, "IPv6 off")
	}
	parts = append(parts, "ping every "+human.Secs(cfg.PingEvery)+", timeout "+human.Secs(cfg.PingTimeout))
	parts = append(parts, "router "+cfg.Gateway)
	if len(cfg.LanAddrs) > 0 {
		parts = append(parts, "LAN "+names(cfg.LanAddrs))
	} else {
		parts = append(parts, "LAN off")
	}
	switch {
	case cfg.HopCount == 0:
		parts = append(parts, "hops off")
	case cfg.HopAuto:
		parts = append(parts, "hops auto")
	default:
		parts = append(parts, "hops "+strconv.Itoa(cfg.HopCount))
	}
	parts = append(parts, fmt.Sprintf("traceroute every %s, %d hops max", human.Secs(cfg.TraceEvery), cfg.TraceMaxHops))
	var dns []string
	for _, n := range cfg.DNSNames {
		for _, s := range cfg.DNSServers {
			dns = append(dns, n+" via "+s)
		}
	}
	parts = append(parts, every("DNS", cfg.DNSEvery, dns), every("TCP", cfg.TCPEvery, cfg.TCPChecks))
	if cfg.PublicIP {
		parts = append(parts, "public IP every "+human.Secs(cfg.PublicIPEvery))
	} else {
		parts = append(parts, "public IP off")
	}
	iface := cfg.Interface
	if iface == "" {
		iface = "any"
	}
	parts = append(parts, "interface "+clean(iface), fmt.Sprintf("dropout after %s", human.Plural("round", cfg.DropAfter)))
	return "SETTINGS " + strings.Join(parts, "; ")
}

// Reply is one probe's answer in a PING line.
type Reply struct {
	Probe string  // "" for a target, "router", "lan" (one of LAN_ADDRESSES), or "hop2" for the address that was hop 2
	IP    string  // the address pinged
	RTT   float64 // ms, when it answered
	Fail  string  // "" when it answered, otherwise NoReply, Unreachable, Expired or NotSent
}

// PingLine is one round of pings: the targets, then the router, the LAN
// addresses and the hops.
func PingLine(rs []Reply) string {
	var b strings.Builder
	b.WriteString("PING ")
	for i, r := range rs {
		if i > 0 {
			b.WriteString(" | ")
		}
		if r.Probe != "" {
			b.WriteString(r.Probe + " ")
		}
		b.WriteString(r.IP + " ")
		if r.Fail != "" {
			b.WriteString(r.Fail)
		} else {
			b.WriteString(strconv.FormatFloat(r.RTT, 'f', 1, 64))
		}
	}
	return b.String()
}

// Check is one DNS lookup or TCP connection in a DNS or TCP line.
type Check struct {
	Label string  `json:"label"`         // "google.com via 1.1.1.1", or "1.1.1.1:443"
	OK    bool    `json:"ok"`            //
	Ms    float64 `json:"ms,omitempty"`  // how long it took, when it worked
	Err   string  `json:"err,omitempty"` // why it failed
}

// DuringDropout marks the TCP checks the engine runs every 2 seconds during a
// dropout: "TCP (dropout) 1.1.1.1:443 ...". The usual ones, every TCP_EVERY,
// have no mark.
const DuringDropout = "(dropout)"

// ChecksLine is a DNS or TCP line: every check that ran, each with how long
// it took or why it failed. kind is "DNS", "TCP", or "TCP (dropout)".
func ChecksLine(kind string, cs []Check) string {
	var b strings.Builder
	b.WriteString(kind + " ")
	for i, c := range cs {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(clean(c.Label) + " ")
		if c.OK {
			b.WriteString(strconv.FormatFloat(c.Ms, 'f', 1, 64))
		} else {
			b.WriteString("failed (" + clean(c.Err) + ")")
		}
	}
	return b.String()
}

// TraceLine is a TRACEROUTE entry, with a line for each hop, and how it ended
// ("reached the target", "stopped after hop 3 (10.0.0.1)", "no hop answered").
func TraceLine(reason, dst string, maxHops int, hops []netprobe.Hop) (string, string) {
	var b strings.Builder
	last := ""
	for _, h := range hops {
		if h.IP == "" {
			fmt.Fprintf(&b, "\n    %2d  *", h.TTL)
			continue
		}
		last = fmt.Sprintf("hop %d (%s)", h.TTL, h.IP)
		extra := ""
		if h.Unreach {
			extra = "  " + Unreachable
		}
		fmt.Fprintf(&b, "\n    %2d  %-15s  %s ms%s", h.TTL, h.IP, strconv.FormatFloat(human.Round1(h.RTTms), 'f', 1, 64), extra)
	}
	summary := "reached the target"
	if len(hops) == 0 || !hops[len(hops)-1].Reached {
		summary = "no hop answered"
		if last != "" {
			summary = "stopped after " + last
		}
	}
	return fmt.Sprintf("TRACEROUTE (%s) to %s, %d hops max: %s%s", reason, dst, maxHops, summary, b.String()), summary
}

// PublicIPLine is the result of one public IP check.
func PublicIPLine(ip, err string) string {
	if err != "" {
		return "PUBLIC IP failed (" + clean(err) + ")"
	}
	return "PUBLIC IP " + ip
}

// RouterLine says which address the router (the default gateway) has: when
// it's first found, and when it changes.
func RouterLine(ip, was string) string {
	if was == "" {
		return "ROUTER " + ip
	}
	return "ROUTER " + ip + " (was " + was + ")"
}

// ClockLine is the system clock's state, at the start and when it changes.
func ClockLine(synced bool, why string) string {
	if synced {
		return "CLOCK synchronised"
	}
	return "CLOCK not synchronised (" + clean(why) + ")"
}

// SleepLine and ResumeLine: the computer going to sleep and waking up.
func SleepLine() string { return "SLEEP the computer is going to sleep" }

func ResumeLine(asleep time.Duration) string {
	return "RESUME the computer woke up (asleep for " + human.Dur(asleep) + ")"
}

// AdapterLine is a network adapter going down or coming back.
func AdapterLine(name string, up bool, detail string) string {
	if up {
		return "ADAPTER " + clean(name) + " up"
	}
	s := "ADAPTER " + clean(name) + " down"
	if detail != "" {
		s += " (" + clean(detail) + ")"
	}
	return s
}

// WifiLine is a Wi-Fi adapter connecting or disconnecting. The network's
// name isn't in it: the raw log is shared as evidence.
func WifiLine(name string, connected bool) string {
	if connected {
		return "WIFI " + clean(name) + " connected"
	}
	return "WIFI " + clean(name) + " disconnected"
}

// WifiSignalLine is the Wi-Fi signal quality, written when it changes.
func WifiSignalLine(name string, quality int) string {
	return fmt.Sprintf("WIFI %s signal %d%%", clean(name), quality)
}

// SpeedTestLine is a speed test's result, stamped when the test started and
// saying how long it took. It ends with the provider and its server: "server
// Cloudflare SYD" (the provider is one word).
func SpeedTestLine(r *SpeedResult) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }
	capped := func(c bool) string {
		if c {
			return " (capped)"
		}
		return ""
	}
	// A latency that wasn't measured (a test too quick to sample it) is "?",
	// not 0 (#75).
	ms := func(v float64) string {
		if v <= 0 {
			return "?"
		}
		return f(v)
	}
	s := fmt.Sprintf("SPEEDTEST %s test: %s Mbps down%s, %s Mbps up%s; latency %s ms idle, %s ms downloading, %s ms uploading; used %s MB down, %s MB up",
		strings.ReplaceAll(clean(r.Mode), " ", ""), f(r.DownMbps), capped(r.DownCapped), f(r.UpMbps), capped(r.UpCapped), ms(r.IdleMs), ms(r.DownLoadMs), ms(r.UpLoadMs), f(r.DownMB), f(r.UpMB))
	if r.Secs > 0 {
		s += fmt.Sprintf("; took %ds", r.Secs)
	}
	if r.JitterMs > 0 {
		s += "; jitter " + f(r.JitterMs) + " ms"
	}
	if r.LossPct != nil {
		s += "; loss " + f(*r.LossPct) + "%"
	}
	if r.Connection != "" {
		s += "; connection " + clean(r.Connection)
	}
	if r.Provider != "" {
		s += "; server " + strings.ReplaceAll(clean(r.Provider), " ", "")
		if r.Server != "" {
			s += " " + clean(r.Server)
		}
	}
	if u := strings.Join(strings.Fields(clean(r.ResultURL)), ""); u != "" {
		s += "; result " + u
	}
	return s
}

// The engine's triggers: a dropout starts extra measuring, and its end
// stops it. Each says what it saw and what it started.

// What a Diagnostics change was (#100), and where it came from.
const (
	DiagAdded   = "added"
	DiagEdited  = "edited"
	DiagDeleted = "deleted"

	DiagFromApp     = "the desktop app"
	DiagFromWeb     = "the web page"
	DiagFromCommand = "the command line"
)

// DiagnosticsLine is a change to the Diagnostics tab's entries: which entry,
// and from where. The entry's text isn't in it (that's the person's own, in
// diagnostics.json): the line shows only that a change was made, and when.
func DiagnosticsLine(op string, id int, from string) string {
	return fmt.Sprintf("DIAGNOSTICS %s entry %d (from %s)", op, id, from)
}

// DropoutLine: no internet target answered for rounds rounds in a row, the
// first of them at since.
func DropoutLine(rounds int, since time.Time, started []string) string {
	s := fmt.Sprintf("*** DROPOUT DETECTED *** no internet target answered %s in a row (since %s)", human.Plural("round", rounds), since.Format("15:04:05"))
	if len(started) > 0 {
		s += "; " + andList(started) + " started"
	}
	return s
}

// RestoredLine: these targets answered again.
func RestoredLine(answered, started, stopped []string) string {
	s := "*** CONNECTION RESTORED *** " + andList(answered) + " answered again"
	var then []string
	if len(started) > 0 {
		then = append(then, andList(started)+" started")
	}
	if len(stopped) > 0 {
		then = append(then, andList(stopped)+" stopped")
	}
	if len(then) > 0 {
		s += "; " + strings.Join(then, ", ")
	}
	return s
}

func andList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// clean keeps text from outside (labels, error messages, host names) on one
// line and out of the separators the lines use.
func clean(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "|", "/", ";", ",").Replace(strings.TrimSpace(s))
}

// ZoneName is the local time zone, by name when it has one:
// "Australia/Sydney (AEDT)", or just "AEDT".
func ZoneName(t time.Time) string {
	abbr, _ := t.Zone()
	name := time.Local.String()
	if name == "Local" || name == "" {
		name = ZoneIANA(nil)
	}
	if name == "" || name == abbr {
		return abbr
	}
	return name + " (" + abbr + ")"
}

// ZoneIANA is this system's time zone as an IANA name, or "" when it can't
// be told (Windows, or a zone without a name).
func ZoneIANA(cfg *config.Config) string {
	if cfg != nil && cfg.Timezone != "" {
		return cfg.Timezone
	}
	if tz := os.Getenv("TZ"); tz != "" && !strings.HasPrefix(tz, ":") {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if runtime.GOOS == "windows" {
		return ""
	}
	if p, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(p, "zoneinfo/"); ok {
			if _, err := time.LoadLocation(name); err == nil {
				return name
			}
		}
	}
	return ""
}
