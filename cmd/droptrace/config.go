package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Every setting can be set three ways. The last one found wins:
//  1. the built-in default
//  2. the config file (KEY="value")
//  3. an environment variable named DT_KEY (handy for Docker and RMM scripts)
//
// The config file is the only place settings are kept: nothing goes in the
// registry. Every edition of DropTrace (scripts, CLI, server, GUI, on Linux,
// Windows and macOS) reads the same keys with the same meanings, so one file
// can be copied between them unchanged. A key that one edition has no use for
// (WEB_PORT on Windows, TRACE_PROTOCOL in the programs) is simply not used
// there: it's never an error. `check` lists which settings this edition skips.

const envPrefix = "DT_"

type settingDef struct {
	Key     string
	Default string
	Section string
	Help    string
}

var settingDefs = []settingDef{
	// What to test
	{"TARGETS", "8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9", "What to test",
		"Internet targets to ping, comma-separated, each an IP with an optional label.\nAn internet dropout is only declared when ALL of them stop answering at once.\nUse IPs rather than hostnames, so a DNS fault can't look like a dropout."},
	{"IPV6", "auto", "What to test",
		"IPv6 testing: auto (test IPv6 if this machine has a public IPv6 address), on, or off."},
	{"TARGETS6", "2001:4860:4860::8888 Google, 2606:4700:4700::1111 Cloudflare", "What to test",
		"IPv6 targets, used when IPv6 testing is on. An IPv6 dropout needs ALL of them to fail."},
	{"GATEWAY", "auto", "What to test",
		"Your router: auto (detect the default gateway), an IP address, or off.\nPinging it is how a LAN fault is told apart from an internet fault."},
	{"HOP_COUNT", "3", "What to test",
		"How many hops along the route to ping every second, found automatically by\ntraceroute (hop 1 is usually your router). 0 turns hop monitoring off."},
	{"INTERFACE", "", "What to test",
		"Network interface to test from: e.g. eth0 (Linux), en0 (macOS), or the adapter's\nname in Network Connections, like Ethernet or Wi-Fi (Windows). Empty uses the\ndefault route."},
	{"DROP_AFTER", "2", "What to test",
		"Missed pings in a row before a dropout (or a single target) is declared down."},

	// Traceroute
	{"TRACE_EVERY", "300", "Traceroute",
		"Seconds between scheduled traceroutes. One also runs at the start and end of\nevery dropout. Scheduled ones also refresh the list of hops being pinged."},
	{"TRACE_MAX_HOPS", "20", "Traceroute", "Maximum hops per traceroute."},
	{"TRACE_PROTOCOL", "udp", "Traceroute",
		"Scripts only: traceroute probe type, udp, icmp or tcp. If most hops show \"*\"\neven when the connection is fine, try icmp. The programs always use icmp."},

	// DNS and TCP
	{"DNS_CHECK_NAMES", "google.com, cloudflare.com", "DNS and TCP checks",
		"Names to look up. A DNS outage is only declared when ALL lookups fail."},
	{"DNS_SERVERS", "system, 1.1.1.1, 8.8.8.8", "DNS and TCP checks",
		"DNS servers to ask. \"system\" means this machine's own DNS servers (on Windows,\nasked directly so the DNS cache can't hide an outage). Asking public servers\ntoo shows whether only your usual DNS is at fault."},
	{"DNS_EVERY", "30", "DNS and TCP checks", "Seconds between DNS checks. 0 turns them off."},
	{"TCP_CHECKS", "1.1.1.1:443, 8.8.8.8:443", "DNS and TCP checks",
		"host:port pairs to open a TCP connection to. These show whether real traffic\nworks when pings don't (some networks deprioritise pings)."},
	{"TCP_EVERY", "30", "DNS and TCP checks", "Seconds between TCP checks. 0 turns them off."},

	// Public IP
	{"PUBLIC_IP_CHECK", "on", "Public IP",
		"on or off. Asks an outside service for your public IP. A change usually means\nyour connection re-authenticated, which is a line drop even if pings barely blipped."},
	{"PUBLIC_IP_URLS", "https://api.ipify.org, https://icanhazip.com", "Public IP",
		"Services to ask, tried in order. Each must return just the IP as plain text."},
	{"PUBLIC_IP_EVERY", "300", "Public IP", "Seconds between public IP checks."},

	// Degraded
	{"DEGRADED_LOSS", "2", "Degraded connection",
		"Packet loss % in a minute that counts as degraded. 0 turns this check off."},
	{"DEGRADED_LATENCY", "150", "Degraded connection",
		"Average latency (ms) in a minute that counts as degraded. 0 turns this check off."},
	{"DEGRADED_JITTER", "50", "Degraded connection",
		"Jitter (ms) in a minute that counts as degraded. 0 turns this check off."},

	// Web page
	{"WEB_PORT", "80", "Web page (server edition)",
		"Port for the report page. 0 turns the web page off."},
	{"WEB_BIND", "0.0.0.0", "Web page (server edition)",
		"Address to listen on. 0.0.0.0 is every address; set one IP to limit it.\nThere is no login: keep this on a trusted network, never expose it to the internet."},
	{"METRICS", "off", "Web page (server edition)",
		"on or off. Serves Prometheus metrics at http://<server>:<WEB_PORT>/metrics."},

	// Alerts
	{"WEBHOOK_URL", "", "Alerts",
		"Where to send alerts. Empty turns alerts off. Works with Discord, Slack, ntfy,\nGotify, or any service that accepts a JSON POST."},
	{"WEBHOOK_FORMAT", "auto", "Alerts",
		"auto (worked out from the URL), discord, slack, ntfy, gotify or json."},
	{"WEBHOOK_EVENTS", "dropout, ipv6, dns, public_ip", "Alerts",
		"Which events to alert on: dropout, degraded, target, ipv6, dns, tcp, public_ip,\nroute, monitor, cleanup, adapter. \"all\" for everything."},

	// Storage
	{"LOG_DIR", "", "Logs and cleanup",
		"Where logs and report data go. Empty uses the standard place for this system:\n  Linux:   /var/log/droptrace           (scripts run as a user: ~/.local/state/droptrace)\n  Windows: C:\\ProgramData\\DropTrace\\logs   (scripts run as a user: %LOCALAPPDATA%\\DropTrace\\logs)\n  macOS:   /Library/Logs/DropTrace       (scripts run as a user: ~/Library/Logs/DropTrace)\n  Docker:  /data\nLeave it empty if this file is shared between systems. %VARIABLES% work on Windows."},
	{"KEEP_DAYS", "90", "Logs and cleanup",
		"Delete days older than this. 0 keeps logs forever (disk space still applies)."},
	{"DISK_MIN_FREE", "10%", "Logs and cleanup",
		"Delete the oldest days when the disk's free space drops below this. A % of the\ndisk (\"10%\") or a size (\"500M\", \"2G\"). 0 turns this off. Today is never deleted."},
	{"MAX_LOG_SIZE", "0", "Logs and cleanup",
		"Most space the logs may use, e.g. \"1G\". Oldest days go first. 0 means no limit."},
	{"TIMEZONE", "", "Logs and cleanup",
		"Time zone for timestamps, e.g. Australia/Sydney. Empty uses the system's."},

	// Updates
	{"UPDATE_CHECK", "off", "Updates",
		"GUI edition only: on or off. When on, the desktop app checks GitHub once a day\nfor a new release and offers to install it. The service never goes online for this."},
}

// unusedKeys says which settings this build has no use for, and why. They're
// still valid (another edition may use the same file); `check` mentions them.
func unusedKeys() map[string]string {
	out := map[string]string{
		"TRACE_PROTOCOL": "only the scripts use it; the programs always trace with ICMP",
	}
	if !hasWebServer {
		for _, k := range []string{"WEB_PORT", "WEB_BIND", "METRICS"} {
			out[k] = "only the server edition has a web page"
		}
	}
	if !hasGUI {
		out["UPDATE_CHECK"] = "only the GUI edition checks for updates"
	}
	return out
}

type Target struct {
	IP    net.IP
	Label string
}

func (t Target) Name() string {
	if t.Label != "" {
		return t.IP.String() + " (" + t.Label + ")"
	}
	return t.IP.String()
}

type Config struct {
	Raw     map[string]string
	Sources map[string]string
	File    string

	Targets       []Target
	IPv6          string
	Targets6      []Target
	Gateway       string // "auto", "off" or an IP
	HopCount      int
	Interface     string
	DropAfter     int
	TraceEvery    time.Duration
	TraceMaxHops  int
	DNSNames      []string
	DNSServers    []string
	DNSEvery      time.Duration
	TCPChecks     []string
	TCPEvery      time.Duration
	PublicIP      bool
	PublicIPURLs  []string
	PublicIPEvery time.Duration
	DegLoss       float64
	DegLatency    float64
	DegJitter     float64
	WebPort       int
	WebBind       string
	Metrics       bool
	WebhookURL    string
	WebhookFormat string
	WebhookEvents map[string]bool
	LogDir        string
	KeepDays      int
	DiskMinFree   SizeOrPct
	MaxLogSize    int64
	Timezone      string
	UpdateCheck   bool
}

// SizeOrPct is either a percentage of the disk or a number of bytes.
type SizeOrPct struct {
	Pct   float64
	Bytes int64
}

func (s SizeOrPct) Off() bool { return s.Pct == 0 && s.Bytes == 0 }

func (s SizeOrPct) String() string {
	if s.Pct > 0 {
		return strconv.FormatFloat(s.Pct, 'f', -1, 64) + "%"
	}
	if s.Bytes > 0 {
		return humanBytes(s.Bytes)
	}
	return "off"
}

// Where things live when nothing says otherwise. The scripts use the same
// places (see scripts/), so a script and a program on one machine agree.
//
//	          config                                        logs
//	Linux     /etc/droptrace.conf                           /var/log/droptrace
//	Windows   C:\ProgramData\DropTrace\droptrace.conf       C:\ProgramData\DropTrace\logs
//	macOS     /Library/Application Support/DropTrace/...    /Library/Logs/DropTrace
//
// DT_CONFIG (or --config) picks another config file.

// dataDir is DropTrace's folder on Windows: C:\ProgramData\DropTrace.
func dataDir() string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "DropTrace")
}

func defaultConfigPath() string {
	if p := os.Getenv(envPrefix + "CONFIG"); p != "" {
		return p
	}
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(dataDir(), "droptrace.conf")
	case "darwin":
		return "/Library/Application Support/DropTrace/droptrace.conf"
	}
	return "/etc/droptrace.conf"
}

// defaultLogDir is where logs go when LOG_DIR is empty.
func defaultLogDir() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(dataDir(), "logs")
	case "darwin":
		return "/Library/Logs/DropTrace"
	}
	return "/var/log/droptrace"
}

// decodeText turns a config file's bytes into text, whatever Notepad saved it
// as: UTF-8 with or without a BOM, or UTF-16 ("Unicode"). Line endings are
// left alone; the reader accepts both CRLF and LF.
func decodeText(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:])
	case len(b) >= 2 && ((b[0] == 0xFF && b[1] == 0xFE) || (b[0] == 0xFE && b[1] == 0xFF)):
		be := b[0] == 0xFE
		b = b[2:]
		u := make([]uint16, len(b)/2)
		for i := range u {
			if be {
				u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
			} else {
				u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
			}
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}

// parseConfigLine splits one line into key and value. ok is false for blank
// lines, comments and anything that isn't KEY=value.
func parseConfigLine(line string) (key, val string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	line = strings.TrimPrefix(line, "export ")
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", false
	}
	key = strings.ToUpper(strings.TrimSpace(line[:eq]))
	val = strings.TrimSpace(line[eq+1:])
	if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') {
		q := val[0]
		if end := strings.IndexByte(val[1:], q); end >= 0 {
			val = val[1 : end+1]
		}
	} else if i := strings.Index(val, " #"); i >= 0 {
		val = strings.TrimSpace(val[:i])
	}
	return key, val, true
}

// readConfigFile reads KEY="value" lines. It is read as data, never run.
func readConfigFile(path string) (map[string]string, []string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}, nil, err
	}
	vals, warnings := parseConfigText(decodeText(raw))
	return vals, warnings, nil
}

func parseConfigText(text string) (map[string]string, []string) {
	vals := map[string]string{}
	var warnings []string
	for n, text := range strings.Split(text, "\n") {
		key, val, ok := parseConfigLine(text)
		if !ok {
			if t := strings.TrimSpace(text); t != "" && !strings.HasPrefix(t, "#") {
				warnings = append(warnings, fmt.Sprintf("line %d: not KEY=\"value\", ignored", n+1))
			}
			continue
		}
		if key == "TARGET" {
			// The old single-target setting from network-trace's scripts.
			warnings = append(warnings, fmt.Sprintf("line %d: TARGET is the old name, ignored: use TARGETS (a list) instead", n+1))
			continue
		}
		if !isKnownKey(key) {
			warnings = append(warnings, fmt.Sprintf("line %d: unknown setting %s, ignored", n+1, key))
			continue
		}
		vals[key] = val
	}
	return vals, warnings
}

func isKnownKey(k string) bool {
	for _, d := range settingDefs {
		if d.Key == k {
			return true
		}
	}
	return false
}

func settingDefault(k string) string {
	for _, d := range settingDefs {
		if d.Key == k {
			return d.Default
		}
	}
	return ""
}

// LoadConfig merges defaults, the config file and NT_ environment variables,
// then parses and checks the result. Problems are returned all together.
func LoadConfig(path string) (*Config, []string, error) {
	var file map[string]string
	var warnings []string
	if path != "" {
		vals, w, err := readConfigFile(path)
		if err != nil && !os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("can't read %s: %v", path, err)
		}
		if err == nil {
			file = vals
		}
		for _, x := range w {
			warnings = append(warnings, path+": "+x)
		}
	}
	c, err := buildConfig(file, true)
	if file != nil {
		c.File = path
	}
	return c, warnings, err
}

// buildConfig makes a Config from defaults, file values and (optionally) the
// environment. The Settings page uses it without the environment to check
// what it's about to save, with the same rules as the service.
func buildConfig(file map[string]string, env bool) (*Config, error) {
	c := &Config{Raw: map[string]string{}, Sources: map[string]string{}}
	for _, d := range settingDefs {
		c.Raw[d.Key] = d.Default
		c.Sources[d.Key] = "default"
	}
	for k, v := range file {
		if isKnownKey(k) {
			c.Raw[k] = v
			c.Sources[k] = "config file"
		}
	}
	if env {
		for _, d := range settingDefs {
			if v, ok := os.LookupEnv(envPrefix + d.Key); ok {
				c.Raw[d.Key] = v
				c.Sources[d.Key] = "environment (" + envPrefix + d.Key + ")"
			}
		}
	}
	if errs := c.parse(); len(errs) > 0 {
		return c, fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return c, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseTargets(s string, want6 bool) ([]Target, error) {
	var out []Target
	for _, item := range splitList(s) {
		fields := strings.Fields(item)
		ip := net.ParseIP(strings.Trim(fields[0], "[]"))
		if ip == nil {
			return nil, fmt.Errorf("%q is not an IP address (use IPs, not hostnames)", fields[0])
		}
		is6 := ip.To4() == nil
		if is6 != want6 {
			if want6 {
				return nil, fmt.Errorf("%s is not an IPv6 address", ip)
			}
			return nil, fmt.Errorf("%s is IPv6: put IPv6 targets in TARGETS6", ip)
		}
		label := strings.Join(fields[1:], " ")
		label = strings.Trim(label, "()")
		out = append(out, Target{IP: ip, Label: label})
	}
	return out, nil
}

func (c *Config) parse() []string {
	var errs []string
	bad := func(key, msg string) { errs = append(errs, key+": "+msg) }
	intIn := func(key string, min, max int) int {
		v, err := strconv.Atoi(strings.TrimSpace(c.Raw[key]))
		if err != nil || v < min || v > max {
			bad(key, fmt.Sprintf("must be a whole number from %d to %d (got %q)", min, max, c.Raw[key]))
			return min
		}
		return v
	}
	floatIn := func(key string) float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(c.Raw[key]), 64)
		if err != nil || v < 0 {
			bad(key, fmt.Sprintf("must be a number of 0 or more (got %q)", c.Raw[key]))
			return 0
		}
		return v
	}
	onOff := func(key string) bool {
		switch strings.ToLower(strings.TrimSpace(c.Raw[key])) {
		case "on", "yes", "true", "1":
			return true
		case "off", "no", "false", "0", "":
			return false
		}
		bad(key, fmt.Sprintf("must be on or off (got %q)", c.Raw[key]))
		return false
	}
	secs := func(key string, min, max int) time.Duration {
		return time.Duration(intIn(key, min, max)) * time.Second
	}

	var err error
	if c.Targets, err = parseTargets(c.Raw["TARGETS"], false); err != nil {
		bad("TARGETS", err.Error())
	} else if len(c.Targets) == 0 {
		bad("TARGETS", "needs at least one IPv4 address")
	} else if len(c.Targets) > 20 {
		bad("TARGETS", "at most 20 targets")
	}
	c.IPv6 = strings.ToLower(strings.TrimSpace(c.Raw["IPV6"]))
	if c.IPv6 != "auto" && c.IPv6 != "on" && c.IPv6 != "off" {
		bad("IPV6", "must be auto, on or off")
	}
	if c.Targets6, err = parseTargets(c.Raw["TARGETS6"], true); err != nil {
		bad("TARGETS6", err.Error())
	} else if c.IPv6 == "on" && len(c.Targets6) == 0 {
		bad("TARGETS6", "IPV6 is on, so at least one IPv6 target is needed")
	} else if len(c.Targets6) > 20 {
		bad("TARGETS6", "at most 20 targets")
	}
	c.Gateway = strings.ToLower(strings.TrimSpace(c.Raw["GATEWAY"]))
	if c.Gateway == "" {
		c.Gateway = "off"
	}
	if c.Gateway != "auto" && c.Gateway != "off" {
		if ip := net.ParseIP(c.Gateway); ip == nil || ip.To4() == nil {
			bad("GATEWAY", "must be auto, off or an IPv4 address")
		}
	}
	c.HopCount = intIn("HOP_COUNT", 0, 10)
	c.Interface = strings.TrimSpace(c.Raw["INTERFACE"])
	if c.Interface != "" {
		if _, e := net.InterfaceByName(c.Interface); e != nil {
			bad("INTERFACE", fmt.Sprintf("no network adapter called %q on this machine", c.Interface))
		}
	}
	c.DropAfter = intIn("DROP_AFTER", 1, 60)
	c.TraceEvery = secs("TRACE_EVERY", 30, 86400)
	c.TraceMaxHops = intIn("TRACE_MAX_HOPS", 1, 64)
	if c.HopCount > c.TraceMaxHops {
		bad("HOP_COUNT", "can't be more than TRACE_MAX_HOPS")
	}
	c.DNSNames = splitList(c.Raw["DNS_CHECK_NAMES"])
	c.DNSServers = nil
	for _, s := range splitList(c.Raw["DNS_SERVERS"]) {
		if strings.EqualFold(s, "system") {
			c.DNSServers = append(c.DNSServers, "system")
			continue
		}
		host := s
		if h, _, e := net.SplitHostPort(s); e == nil {
			host = h
		}
		if net.ParseIP(strings.Trim(host, "[]")) == nil {
			bad("DNS_SERVERS", fmt.Sprintf("%q is not \"system\" or an IP address", s))
		}
		c.DNSServers = append(c.DNSServers, s)
	}
	c.DNSEvery = secs("DNS_EVERY", 0, 86400)
	if c.DNSEvery > 0 && c.DNSEvery < 5*time.Second {
		bad("DNS_EVERY", "must be 0 (off) or at least 5")
	}
	if c.DNSEvery > 0 && (len(c.DNSNames) == 0 || len(c.DNSServers) == 0) {
		bad("DNS_CHECK_NAMES", "DNS checks need at least one name and one server (or set DNS_EVERY=0)")
	}
	c.TCPChecks = splitList(c.Raw["TCP_CHECKS"])
	for _, hp := range c.TCPChecks {
		if _, p, e := net.SplitHostPort(hp); e != nil || p == "" {
			bad("TCP_CHECKS", fmt.Sprintf("%q must be host:port (IPv6 as [addr]:port)", hp))
		}
	}
	c.TCPEvery = secs("TCP_EVERY", 0, 86400)
	if c.TCPEvery > 0 && c.TCPEvery < 5*time.Second {
		bad("TCP_EVERY", "must be 0 (off) or at least 5")
	}
	c.PublicIP = onOff("PUBLIC_IP_CHECK")
	c.PublicIPURLs = splitList(c.Raw["PUBLIC_IP_URLS"])
	for _, u := range c.PublicIPURLs {
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			bad("PUBLIC_IP_URLS", fmt.Sprintf("%q must start with http:// or https://", u))
		}
	}
	if c.PublicIP && len(c.PublicIPURLs) == 0 {
		bad("PUBLIC_IP_URLS", "needs at least one URL while PUBLIC_IP_CHECK is on")
	}
	c.PublicIPEvery = secs("PUBLIC_IP_EVERY", 60, 86400)
	c.DegLoss = floatIn("DEGRADED_LOSS")
	c.DegLatency = floatIn("DEGRADED_LATENCY")
	c.DegJitter = floatIn("DEGRADED_JITTER")
	c.WebhookURL = strings.TrimSpace(c.Raw["WEBHOOK_URL"])
	if c.WebhookURL != "" && !strings.HasPrefix(c.WebhookURL, "http://") && !strings.HasPrefix(c.WebhookURL, "https://") {
		bad("WEBHOOK_URL", "must start with http:// or https://")
	}
	c.WebhookFormat = strings.ToLower(strings.TrimSpace(c.Raw["WEBHOOK_FORMAT"]))
	switch c.WebhookFormat {
	case "auto", "discord", "slack", "ntfy", "gotify", "json":
	default:
		bad("WEBHOOK_FORMAT", "must be auto, discord, slack, ntfy, gotify or json")
	}
	c.WebhookEvents = map[string]bool{}
	for _, e := range splitList(strings.ToLower(c.Raw["WEBHOOK_EVENTS"])) {
		if e == "all" {
			for _, k := range webhookEventKinds {
				c.WebhookEvents[k] = true
			}
			continue
		}
		known := false
		for _, k := range webhookEventKinds {
			if k == e {
				known = true
			}
		}
		if !known {
			bad("WEBHOOK_EVENTS", fmt.Sprintf("unknown event %q (choose from %s, or all)", e, strings.Join(webhookEventKinds, ", ")))
		}
		c.WebhookEvents[e] = true
	}
	c.LogDir = expandEnv(strings.TrimSpace(c.Raw["LOG_DIR"]))
	if c.LogDir == "" {
		c.LogDir = defaultLogDir()
	} else if !isAbsPath(c.LogDir) {
		bad("LOG_DIR", "must be a full path (e.g. "+defaultLogDir()+"), or empty for the standard place")
	}
	c.WebPort = intIn("WEB_PORT", 0, 65535)
	c.WebBind = strings.TrimSpace(c.Raw["WEB_BIND"])
	if c.WebBind == "" {
		c.WebBind = "0.0.0.0"
	}
	if net.ParseIP(c.WebBind) == nil {
		bad("WEB_BIND", "must be an IP address, e.g. 0.0.0.0")
	}
	c.Metrics = onOff("METRICS")
	if c.Metrics && c.WebPort == 0 && hasWebServer {
		bad("METRICS", "needs the web page on (WEB_PORT isn't 0)")
	}
	if p := strings.ToLower(strings.TrimSpace(c.Raw["TRACE_PROTOCOL"])); p != "udp" && p != "icmp" && p != "tcp" {
		bad("TRACE_PROTOCOL", "must be udp, icmp or tcp")
	}
	c.KeepDays = intIn("KEEP_DAYS", 0, 36500)
	if c.DiskMinFree, err = parseSizeOrPct(c.Raw["DISK_MIN_FREE"]); err != nil {
		bad("DISK_MIN_FREE", err.Error())
	} else if c.DiskMinFree.Pct >= 100 {
		bad("DISK_MIN_FREE", "must be below 100%")
	}
	if s, e := parseSizeOrPct(c.Raw["MAX_LOG_SIZE"]); e != nil || s.Pct > 0 {
		bad("MAX_LOG_SIZE", "must be a size like 500M or 2G, or 0")
	} else {
		c.MaxLogSize = s.Bytes
	}
	c.Timezone = strings.TrimSpace(c.Raw["TIMEZONE"])
	if c.Timezone != "" {
		if _, e := time.LoadLocation(c.Timezone); e != nil {
			bad("TIMEZONE", fmt.Sprintf("unknown time zone %q (use a name like Australia/Sydney)", c.Timezone))
		}
	}
	c.UpdateCheck = onOff("UPDATE_CHECK")
	return errs
}

// isAbsPath accepts C:\... and \\server\share paths (and /... away from
// Windows, so the tests can run on Linux too).
func isAbsPath(p string) bool {
	if len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		return true
	}
	if strings.HasPrefix(p, `\\`) && len(p) > 2 {
		return true
	}
	return runtime.GOOS != "windows" && strings.HasPrefix(p, "/")
}

// expandEnv expands Windows-style %VARIABLE% references, e.g. %ProgramData%.
// Unknown names are left as they are.
func expandEnv(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '%')
		if i < 0 {
			break
		}
		j := strings.IndexByte(s[i+1:], '%')
		if j < 0 {
			break
		}
		name := s[i+1 : i+1+j]
		v, ok := os.LookupEnv(name)
		if !ok || name == "" {
			v = s[i : i+2+j]
		}
		b.WriteString(s[:i])
		b.WriteString(v)
		s = s[i+2+j:]
	}
	b.WriteString(s)
	return b.String()
}

// parseSizeOrPct reads "10%", "500M", "2G", "1.5T", "123456" (bytes) or "0".
func parseSizeOrPct(s string) (SizeOrPct, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimSuffix(strings.TrimSuffix(s, "IB"), "B")
	if s == "" || s == "0" || s == "OFF" {
		return SizeOrPct{}, nil
	}
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil || v < 0 {
			return SizeOrPct{}, fmt.Errorf("%q isn't a valid percentage", s)
		}
		return SizeOrPct{Pct: v}, nil
	}
	mult := int64(1)
	switch s[len(s)-1] {
	case 'K':
		mult = 1 << 10
	case 'M':
		mult = 1 << 20
	case 'G':
		mult = 1 << 30
	case 'T':
		mult = 1 << 40
	}
	if mult > 1 {
		s = s[:len(s)-1]
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return SizeOrPct{}, fmt.Errorf("%q isn't a size like 500M, 2G or 10%%", s)
	}
	return SizeOrPct{Bytes: int64(v * float64(mult))}, nil
}

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

// defaultConfigText is the commented config file written on install. It's
// the same text everywhere (and identical to droptrace.conf in the repo); on
// Windows it gets CRLF line endings so Notepad on older Windows Server shows
// it properly.
func defaultConfigText(overrides map[string]string) string {
	var b strings.Builder
	b.WriteString(`# DropTrace configuration
#
# One setting per line, as KEY="value". This file is read as data, never run.
# Every edition of DropTrace reads this same file: the scripts, the CLI, the
# server (web page and Docker) and the desktop app, on Linux, Windows and macOS.
# Settings an edition has no use for are skipped there, never an error.
#
# Every setting can also be set with an environment variable named DT_<KEY>,
# e.g. DT_TARGETS="1.1.1.1 Cloudflare". Environment variables win over this file.
#
# After editing by hand, check it and restart the service (as root/administrator):
#   droptrace check
#   droptrace restart
`)
	section := ""
	for _, d := range settingDefs {
		if d.Section != section {
			section = d.Section
			b.WriteString("\n# ---- " + section + " " + strings.Repeat("-", 60-len(section)) + "\n")
		}
		b.WriteString("\n")
		for _, l := range strings.Split(d.Help, "\n") {
			b.WriteString("# " + l + "\n")
		}
		v := d.Default
		if o, ok := overrides[d.Key]; ok {
			v = o
		}
		b.WriteString(d.Key + "=\"" + cleanValue(v) + "\"\n")
	}
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(b.String(), "\n", "\r\n")
	}
	return b.String()
}

// cleanValue keeps a value on one line and inside its quotes.
func cleanValue(v string) string {
	v = strings.ReplaceAll(v, "\"", "")
	v = strings.ReplaceAll(v, "\r", " ")
	return strings.TrimSpace(strings.ReplaceAll(v, "\n", ", "))
}

// updateConfigText changes settings in a config file's text while keeping
// everything else exactly as it was: comments, order, blank lines, unknown
// settings and line endings. Only the lines for changed keys are rewritten.
// A key not in the file is added at the end. A key set to its default that
// isn't in the file is left out, so the file only holds what was chosen.
func updateConfigText(text string, changes map[string]string) string {
	nl := "\n"
	if strings.Contains(text, "\r\n") || text == "" {
		nl = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	done := map[string]bool{}
	for i, l := range lines {
		key, _, ok := parseConfigLine(l)
		if !ok {
			continue
		}
		v, change := changes[key]
		if !change {
			continue
		}
		indent := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		prefix := ""
		if strings.HasPrefix(strings.TrimSpace(l), "export ") {
			prefix = "export "
		}
		if done[key] {
			continue // a second copy of the same key: handled below
		}
		lines[i] = indent + prefix + key + "=\"" + cleanValue(v) + "\""
		done[key] = true
	}
	// When reading, the last copy of a key wins. If a changed key appeared more
	// than once, comment out the later copies so the rewritten line counts.
	seen := map[string]int{}
	for i, l := range lines {
		key, _, ok := parseConfigLine(l)
		if !ok || !done[key] {
			continue
		}
		seen[key]++
		if seen[key] > 1 {
			lines[i] = "# " + strings.TrimSpace(l) + "   # (replaced by the line above)"
		}
	}
	var add []string
	for _, d := range settingDefs { // keep a stable, sensible order
		v, change := changes[d.Key]
		if !change || done[d.Key] {
			continue
		}
		if v == d.Default {
			continue
		}
		add = append(add, d.Key+"=\""+cleanValue(v)+"\"")
	}
	out := strings.Join(lines, "\n")
	if len(add) > 0 {
		out = strings.TrimRight(out, "\n")
		if out != "" {
			out += "\n"
		}
		out += strings.Join(add, "\n") + "\n"
	}
	if nl == "\r\n" {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return out
}

func (c *Config) describe() string {
	var b strings.Builder
	width := 0
	for _, d := range settingDefs {
		if len(d.Key) > width {
			width = len(d.Key)
		}
	}
	for _, d := range settingDefs {
		v := c.Raw[d.Key]
		if d.Key == "WEBHOOK_URL" && v != "" {
			v = redactURL(v)
		}
		fmt.Fprintf(&b, "  %-*s  %-46s  [%s]\n", width, d.Key, "\""+v+"\"", c.Sources[d.Key])
	}
	return b.String()
}

// redactURL hides everything after the host, since webhook URLs carry secrets.
func redactURL(u string) string {
	i := strings.Index(u, "://")
	if i < 0 {
		return "(set)"
	}
	rest := u[i+3:]
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		return u[:i+3+j] + "/…"
	}
	return u
}
