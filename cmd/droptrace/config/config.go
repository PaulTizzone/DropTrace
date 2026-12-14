package config

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Every setting can be set three ways. The last one found wins:
//  1. the built-in default
//  2. the config files (KEY="value")
//  3. an environment variable named DT_KEY (handy for Docker and RMM scripts)
//
// Settings live in three files side by side (see configPaths):
//
//	droptrace.conf  the core: what to test, timing, thresholds, checks, storage
//	events.conf     the event rules (EVENT_...) and where alerts go
//	report.conf     optional service details printed on the ISP report
//
// Each key has a home file, which is where it's written. A key found in
// another of the three files still counts, and is changed where it is.
// Nothing goes in the registry. A key that this edition has no use for is
// simply not used here: it's never an error. `check` lists which it skips.

// The three config files.
const (
	FileCore   = "droptrace.conf"
	FileEvents = "events.conf"
	FileReport = "report.conf"
	// Passwords and webhook URLs: readable only by root / administrators and
	// the service, so other users of the machine can't see them.
	FileSecrets = "secrets.conf"
	// The scripts' own config: not read by the programs, but written from the
	// same settings so the two can't drift (default-config scripts).
	FileScripts = "droptrace-scripts.conf"
)

var ConfigFileNames = []string{FileCore, FileEvents, FileReport, FileSecrets}

type settingDef struct {
	Key     string
	Default string
	Section string
	Help    string
	File    string
}

var SettingDefs = append(append(append(coreDefs, eventDefs...), reportDefs...), SecretDefs...)

// SecretDefs live in secrets.conf, which only root / administrators (and the
// service) can read. The Settings page never shows their values.
var SecretDefs = withFile(FileSecrets, []settingDef{
	{Key: "WEBHOOK_URL", Default: "", Section: "Alerts",
		Help: "Where to send webhook alerts (WEBHOOK_SEVERITY and WEBHOOK_FORMAT are in\nevents.conf). Empty turns them off. Works with Discord, Slack, ntfy, Gotify, or\nany service that accepts a JSON POST. The URL is usually the secret itself."},
	{Key: "WEB_PASSWORD_HASH", Default: "", Section: "Web page",
		Help: "The web page's password, as a salted hash (WEB_USER is in droptrace.conf). Set\nit with `droptrace web-password`, which asks for the password; or paste in a\nhash it made. Needs WEB_USER too to turn the login on."},
})

// PlainPasswordKey is the web password in the clear. It's never stored:
// `set WEB_PASSWORD=...` saves its hash as WEB_PASSWORD_HASH. It's still
// read from the DT_WEB_PASSWORD environment variable (Docker).
const PlainPasswordKey = "WEB_PASSWORD"

// hiddenValue stands for a secret this user can't read (secrets.conf).
const hiddenValue = "(hidden)"

// IsSecretKey says whether a key belongs in secrets.conf.
func IsSecretKey(k string) bool {
	if k == PlainPasswordKey {
		return true
	}
	for _, d := range SecretDefs {
		if d.Key == k {
			return true
		}
	}
	return false
}

var coreDefs = withFile(FileCore, []settingDef{
	// What to test
	{Key: "TARGETS", Default: "8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9", Section: "What to test",
		Help: "Internet targets to ping, comma-separated, each an IP with an optional label.\nThe internet only counts as down when ALL of them stop answering (EVENT_DROPOUT\nin events.conf says how long). Use IPs, so a DNS fault can't look like a dropout."},
	{Key: "IPV6", Default: "auto", Section: "What to test",
		Help: "IPv6 testing: auto (test IPv6 if this machine has a public IPv6 address), on, or off."},
	{Key: "TARGETS6", Default: "2001:4860:4860::8888 Google, 2606:4700:4700::1111 Cloudflare", Section: "What to test",
		Help: "IPv6 targets, used when IPv6 testing is on. IPv6 is only down when ALL of them fail."},
	{Key: "GATEWAY", Default: "auto", Section: "What to test",
		Help: "Your router: auto (detect the default gateway), an IP address, or off.\nPinging it is how a LAN fault is told apart from an internet fault."},
	{Key: "LAN_ADDRESSES", Default: "", Section: "What to test",
		Help: "Devices on your side that a traceroute never shows, to ping as well: comma-separated,\neach a private IPv4 address with an optional label, at most 5. For example a\nbridged modem (\"192.168.1.2 modem\"). They count as your side in the verdicts. Not every router\npasses traffic to a modem's own address: droptrace check says when one never\nanswers. Empty pings none."},
	{Key: "HOP_COUNT", Default: "auto", Section: "What to test",
		Help: "How many hops along the route to ping, found by traceroute (hop 1 is usually\nyour router). auto watches up to the first ISP hop (the first public or CGNAT\naddress, past any modem or second router) and one more, at most 6. A number\nfrom 1 to 10 watches that many; 0 turns hop monitoring off."},
	{Key: "INTERFACE", Default: "", Section: "What to test",
		Help: "Network interface to test from: e.g. eth0 (Linux), en0 (macOS), or the adapter's\nname in Network Connections, like Ethernet or Wi-Fi (Windows). Empty uses the\ndefault route."},

	// Timing and thresholds
	{Key: "PING_EVERY", Default: "1", Section: "Timing and thresholds",
		Help: "Seconds between pings to each target, the router and each hop (0.5 to 60).\nRules that count pings (\"4 lost in a row\") count these."},
	{Key: "PING_TIMEOUT", Default: "2", Section: "Timing and thresholds",
		Help: "Seconds to wait for each reply before it counts as lost (0.1 to 10). It can be\nlonger than PING_EVERY, so a busy link's slow replies aren't counted as lost."},
	{Key: "LATENCY_HIGH", Default: "auto", Section: "Timing and thresholds",
		Help: "Latency (ms) that counts as high, used by rules that say LATENCY_HIGH. \"auto\"\nworks it out per target from the measured baseline (DYNAMIC_SETUP), or uses\n150 ms until there is one. A number always wins."},
	{Key: "LATENCY_SEVERE", Default: "auto", Section: "Timing and thresholds",
		Help: "Latency (ms) that counts as severe, used by rules that say LATENCY_SEVERE.\n\"auto\" works it out from the baseline, or uses 400 ms until there is one."},
	{Key: "JITTER_HIGH", Default: "auto", Section: "Timing and thresholds",
		Help: "Jitter (ms) that counts as high, used by rules that say JITTER_HIGH. \"auto\"\nworks it out per target from the measured baseline (DYNAMIC_SETUP), or uses\n30 ms until there is one. A number always wins."},
	{Key: "DYNAMIC_SETUP", Default: "on", Section: "Timing and thresholds",
		Help: "on or off. When on, the first start measures the connection for 5 minutes (only\nwhile it's healthy) and saves a baseline that \"auto\" thresholds use. It never\nre-runs by itself: run \"droptrace setup\" (or Re-measure in the app) for that."},

	// Traceroute
	{Key: "TRACE_EVERY", Default: "300", Section: "Traceroute",
		Help: "Seconds between scheduled traceroutes. One also runs at the start and end of\nevery dropout. Scheduled ones also refresh the list of hops being pinged."},
	{Key: "TRACE_MAX_HOPS", Default: "20", Section: "Traceroute", Help: "Maximum hops per traceroute."},

	// DNS and TCP
	{Key: "DNS_CHECK_NAMES", Default: "google.com, cloudflare.com", Section: "DNS and TCP checks",
		Help: "Names to look up. A DNS outage is only declared when ALL lookups fail."},
	{Key: "DNS_SERVERS", Default: "system, 1.1.1.1, 8.8.8.8", Section: "DNS and TCP checks",
		Help: "DNS servers to ask. \"system\" means this machine's own DNS servers (on Windows,\nasked directly so the DNS cache can't hide an outage). Asking public servers\ntoo shows whether only your usual DNS is at fault."},
	{Key: "DNS_EVERY", Default: "30", Section: "DNS and TCP checks", Help: "Seconds between DNS checks. 0 turns them off."},
	{Key: "TCP_CHECKS", Default: "1.1.1.1:443, 8.8.8.8:443", Section: "DNS and TCP checks",
		Help: "host:port pairs to open a TCP connection to. These show whether real traffic\nworks when pings don't (some networks deprioritise pings)."},
	{Key: "TCP_EVERY", Default: "30", Section: "DNS and TCP checks", Help: "Seconds between TCP checks. 0 turns them off."},

	// Public IP
	{Key: "PUBLIC_IP_CHECK", Default: "on", Section: "Public IP",
		Help: "on or off. Asks an outside service for your public IP and records every change.\nA new public IP can show the connection to the ISP was set up again, even when pings\nbarely missed. Also checks whether the public IP is on your own equipment (CGNAT)."},
	{Key: "PUBLIC_IP_URLS", Default: "https://api.ipify.org, https://icanhazip.com", Section: "Public IP",
		Help: "Services to ask, tried in order, over HTTPS. Each must return just the IP as plain text."},
	{Key: "PUBLIC_IP_EVERY", Default: "300", Section: "Public IP", Help: "Seconds between public IP checks. It's also checked as soon as a dropout ends,\nso the report can say whether it changed."},

	// Speed test (only when someone runs one)
	{Key: "SPEEDTEST_LIBRESPEED", Default: "off", Section: "Speed test",
		Help: "on or off. On offers a LibreSpeed server (SPEEDTEST_SERVER) for speed tests,\nbeside Cloudflare's. A result from a second network helps tell whether a\nslowdown is on the line or with one provider."},
	{Key: "SPEEDTEST_SERVER", Default: "", Section: "Speed test",
		Help: "The LibreSpeed server, your own or one you trust: the address of the folder\nholding garbage.php and empty.php, e.g. https://speed.example.com/backend/.\nNeeded while SPEEDTEST_LIBRESPEED is on."},
	{Key: "SPEEDTEST_OOKLA", Default: "off", Section: "Speed test",
		Help: "on or off. On offers Ookla's Speedtest CLI for speed tests, beside Cloudflare's\nservers. DropTrace never includes or installs the CLI: install it yourself from\nspeedtest.net/apps/cli. The service's tests need SPEEDTEST_OOKLA_ACCEPT too."},
	{Key: "SPEEDTEST_OOKLA_ACCEPT", Default: "off", Section: "Speed test",
		Help: "on or off. On says you've read and accept Ookla's EULA, Terms of Use and Privacy\nPolicy (speedtest.net/about/eula, /terms, /privacy), so DropTrace passes your\nacceptance to Ookla's Speedtest CLI when it runs a test. The service needs it:\nnobody can answer the CLI's question as the service's account. Ookla's licence is\nfor personal, non-commercial use on a personal computer. Each result goes to\nOokla, which gives it a result page."},
	{Key: "SPEEDTEST_OOKLA_SERVER", Default: "", Section: "Speed test",
		Help: "An Ookla server's ID, to test against that server (speedtest --servers lists\nnearby ones). Empty lets Ookla pick the nearest."},
	{Key: "SPEEDTEST_PROVIDER", Default: "cloudflare", Section: "Speed test",
		Help: "Whose servers a speed test uses unless another is picked: cloudflare (their\npublic servers, no account), or librespeed or ookla while it's turned on above."},

	// Web page
	{Key: "WEB_PORT", Default: "0", Section: "Web page",
		Help: "Port for the web page (the dashboard in a browser), e.g. 443. 0 turns it\noff. Installing with --server (or the MSI's WEB_PORT=443) sets it to 443;\n--http sets 80 with WEB_TLS off."},
	{Key: "WEB_TLS", Default: "on", Section: "Web page",
		Help: "on or off. On serves the page over HTTPS, with a self-signed certificate made\nfor this machine (browsers warn about it once) unless WEB_CERT and WEB_KEY name\nyour own. Off serves plain HTTP: simpler, but passwords and pages cross the\nnetwork readable."},
	{Key: "WEB_CERT", Default: "", Section: "Web page",
		Help: "Your own certificate and its key (PEM files), instead of the self-signed one.\nSet both. The service must be able to read them."},
	{Key: "WEB_KEY", Default: "", Section: "Web page", Help: "See WEB_CERT."},
	{Key: "WEB_REDIRECT_PORT", Default: "80", Section: "Web page",
		Help: "With WEB_TLS on, a plain HTTP port that only sends browsers on to the HTTPS\npage, so typing the address without https:// still works. 0 turns it off."},
	{Key: "WEB_FIREWALL", Default: "off", Section: "Web page",
		Help: "on or off. Off (the default) leaves the firewall to you. On opens the page's\nports (WEB_PORT, and WEB_REDIRECT_PORT with HTTPS) in the firewall: Windows\nFirewall (private and domain networks only), or firewalld, or ufw when it's\nactive, on Linux (with only nftables or iptables, it prints the commands to\nrun). Changes to the ports move them, and off or uninstall closes them. On\nLinux only ports DropTrace opened are ever closed. Turn it on with\ninstall --firewall, the MSI's WEB_FIREWALL=on or the Settings page."},
	{Key: "WEB_BIND", Default: "0.0.0.0", Section: "Web page",
		Help: "Address to listen on. 0.0.0.0 is every address; set one IP to limit it.\nKeep the page on a trusted network: never expose it to the internet."},
	{Key: "WEB_USER", Default: "", Section: "Web page",
		Help: "A user name and password for the web page (a browser login box). The page\nneeds both: without them it doesn't start, unless WEB_NO_LOGIN is yes. Set\nboth with `droptrace web-password --user NAME` (the password goes in\nsecrets.conf, only as a hash: WEB_PASSWORD_HASH)."},
	{Key: "WEB_NO_LOGIN", Default: "no", Section: "Web page",
		Help: "yes serves the web page without a login, to anyone who can reach it (it shows\nyour public IP, router and route). Its reports then leave your service details\n(report.conf) out. no (the default) keeps the page off until there's a login."},
	{Key: "WEB_SETTINGS", Default: "on", Section: "Web page",
		Help: "on or off. On lets someone signed in to the web page change the settings and\nprofiles, run a speed test and re-measure the baseline, as in the desktop app.\nThe web login then counts like an administrator's password: keep it as safe.\nNever without a login (WEB_NO_LOGIN), nor from Docker or a Linux without\nsystemd. A few settings can't be changed from the page: this one, WEB_TLS,\nWEB_PORT, WEB_REDIRECT_PORT, WEB_FIREWALL, WEB_NO_LOGIN, WEB_CERT, WEB_KEY, and\na LOG_DIR outside the standard logs folder. Off keeps the page read-only. Change it with `droptrace set` or the desktop\napp, never from the web page."},
	{Key: "WEB_LOGIN_ATTEMPTS", Default: "5", Section: "Web page",
		Help: "Wrong logins from one address before it's locked out for WEB_LOGIN_LOCKOUT.\n0 turns the lockout off."},
	{Key: "WEB_LOGIN_LOCKOUT", Default: "1h", Section: "Web page",
		Help: "How long an address is locked out, and how long wrong logins are remembered:\ne.g. 15m, 1h, 1d. A right login clears them. Lockouts end when the service restarts."},
	{Key: "WEB_TRUSTED_PROXY", Default: "", Section: "Web page",
		Help: "Reverse proxies in front of the page (HAProxy, nginx...), as IPs or ranges like\n192.168.1.0/24. From them, the visitor's address is read from X-Forwarded-For,\nso the lockout locks out the visitor, not the proxy."},
	{Key: "METRICS", Default: "off", Section: "Web page",
		Help: "on or off. Serves Prometheus metrics at /metrics on the web page (behind its\nlogin, if there is one)."},

	// Storage
	{Key: "LOG_DIR", Default: "", Section: "Logs and cleanup",
		Help: "Where logs and report data go. Empty uses the standard place for this system,\nin a folder named after the profile (e.g. default):\n  Linux:   /var/log/droptrace/<profile>\n  Windows: C:\\ProgramData\\DropTrace\\logs\\<profile>\n  macOS:   /Library/Logs/DropTrace/<profile>\n  Docker:  /data/<profile>\nLeave it empty if this file is shared between systems or profiles. %VARIABLES%\nwork on Windows."},
	{Key: "KEEP_DAYS", Default: "90", Section: "Logs and cleanup",
		Help: "Delete days older than this. 0 keeps logs forever (disk space still applies)."},
	{Key: "DISK_MIN_FREE", Default: "10%", Section: "Logs and cleanup",
		Help: "Delete the oldest days when the disk's free space drops below this. A % of the\ndisk (\"10%\") or a size (\"500M\", \"2G\"). 0 turns this off. Today is never deleted."},
	{Key: "MAX_LOG_SIZE", Default: "0", Section: "Logs and cleanup",
		Help: "Most space the logs may use, e.g. \"1G\". Oldest days go first. 0 means no limit."},
	{Key: "TIMEZONE", Default: "", Section: "Logs and cleanup",
		Help: "Time zone for timestamps, e.g. Australia/Sydney. Empty uses the system's; check\nwarns when that's UTC (reports go to your ISP, so use the service's location)."},
	{Key: "LOGS_READABLE_BY", Default: "users", Section: "Logs and cleanup",
		Help: "Who can read the logs, the live status and the settings (they hold your public\nIP, router, route and Wi-Fi name), and ask the service for a speed test.\nusers: on Windows every local user, on Linux the droptrace-logs group (desktop\napp users are added to it). admins: only administrators (root) and the\nservice, for shared or managed machines; the tray app and dashboard window\nthen only say so (pair it with TRAY=0)."},

	// Updates
	{Key: "UPDATE_CHECK", Default: "off", Section: "Updates",
		Help: "On or off. When on, the desktop app checks GitHub every six hours for a new\nrelease and offers to install it (Check for updates now in its menu asks\nstraight away, on or off). With the web page on, the service checks too, every\nsix hours, for the dashboard's update banner: it only asks GitHub for the\nlatest version, and installs nothing."},
})

var eventDefs = withFile(FileEvents, append([]settingDef{
	{Key: "NOTIFY_SEVERITY", Default: "medium", Section: "Alerts",
		Help: "Desktop notifications from the app for events of this severity or worse:\ninfo, low, medium, high, critical, or off."},
	{Key: "WEBHOOK_SEVERITY", Default: "high", Section: "Alerts",
		Help: "Webhook alerts for events of this severity or worse: info, low, medium, high,\ncritical, or off. Alerts that can't be sent during a dropout go when it ends."},
	{Key: "WEBHOOK_FORMAT", Default: "auto", Section: "Alerts",
		Help: "auto (worked out from the URL), discord, slack, ntfy, gotify or json."},
}, inSection("Event rules", defaultRuleDefs)...))

// The rules shipped in events.conf, in order. Each is a normal setting with a
// default, so a missing line means the default, and "off" turns one off.
var defaultRuleDefs = []settingDef{
	{Key: "EVENT_PACKET_LOST", Default: "low | any target | 1 lost", Help: "Any single ping lost."},
	{Key: "EVENT_CONSECUTIVE_LOSS", Default: "medium | any target | 4 lost in a row", Help: "One target losing several pings in a row."},
	{Key: "EVENT_LATENCY_SPIKE", Default: "low | any target | 1 reply over LATENCY_HIGH", Help: "A single slow reply."},
	{Key: "EVENT_REPEATED_LATENCY_SPIKES", Default: "medium | any target | 4 replies over LATENCY_HIGH within 60s", Help: "Slow replies that keep coming."},
	{Key: "EVENT_SEVERE_LATENCY", Default: "high | internet | latency over LATENCY_SEVERE for 2m", Help: "The connection as a whole very slow for a while."},
	{Key: "EVENT_HEAVY_PACKET_LOSS", Default: "high | internet | loss over 10% for 5m", Help: "Sustained packet loss."},
	{Key: "EVENT_HIGH_JITTER", Default: "low | internet | jitter over JITTER_HIGH for 1m", Help: "Unsteady latency (bad for calls and games)."},
	{Key: "EVENT_DROPOUT", Default: "high | all targets | 2 lost in a row",
		Help: "A dropout: when the internet counts as down. This rule decides uptime, the\nreport's dropout list and the verdicts, so it can't be turned off."},
	{Key: "EVENT_EXTENDED_OUTAGE", Default: "critical | all targets | down for 60s", Help: "A dropout that lasts."},
	{Key: "EVENT_REPEATED_DROPOUTS", Default: "critical | internet | 3 dropouts within 1h", Help: "Dropouts that keep happening."},
	{Key: "EVENT_ROUTER_UNREACHABLE", Default: "high | router | 3 lost in a row", Help: "Your router stopped answering (a LAN or Wi-Fi fault)."},
	{Key: "EVENT_LAN_UNREACHABLE", Default: "high | any lan | 3 lost in a row", Help: "A device in LAN_ADDRESSES (a modem, say) stopped answering."},
	{Key: "EVENT_IPV6_DOWN", Default: "medium | ipv6 | 3 lost in a row", Help: "IPv6 stopped working while IPv4 may still work."},
	{Key: "EVENT_DNS_OUTAGE", Default: "high | dns | all lookups fail", Help: "No DNS server answers."},
	{Key: "EVENT_DNS_SERVER_FAILING", Default: "medium | dns | system fails", Help: "Your usual DNS fails while public ones work."},
	{Key: "EVENT_TCP_FAILING", Default: "medium | tcp | any check fails", Help: "A TCP connection check failed."},
	{Key: "EVENT_PUBLIC_IP_CHANGED", Default: "medium | public ip | changes", Help: "Your public IP changed (the connection to the ISP set up again, the ISP reassigned it, or a VPN)."},
	{Key: "EVENT_ROUTE_CHANGED", Default: "info | route | changes", Help: "The route to the internet changed."},
	{Key: "EVENT_ADAPTER_DOWN", Default: "medium | adapter | goes down", Help: "Windows: the network adapter disconnected."},
	{Key: "EVENT_CLOCK_NOT_SYNCED", Default: "low | system | clock not synced", Help: "The clock isn't synchronised, so times may be off."},
	{Key: "EVENT_LOW_DISK_SPACE", Default: "medium | system | disk below DISK_MIN_FREE", Help: "Old logs are being deleted for space."},
	{Key: "EVENT_MONITOR", Default: "info | system | monitor starts or stops", Help: "The monitor started or stopped."},
	{Key: "EVENT_WEB_LOCKOUT", Default: "medium | system | web login locked out", Help: "Someone (an address) got the web page's password wrong WEB_LOGIN_ATTEMPTS times and is locked out."},
	{Key: "EVENT_WRONG_NETWORK", Default: "medium | router | not this profile's network", Help: "With two or more profiles: the router (by its MAC address) isn't one this profile has been used on."},
}

func inSection(section string, defs []settingDef) []settingDef {
	for i := range defs {
		defs[i].Section = section
	}
	return defs
}

var reportDefs = withFile(FileReport, []settingDef{
	{Key: "CUSTOMER_NAME", Section: "Service details", Help: "The account holder's name."},
	{Key: "ISP_NAME", Section: "Service details", Help: "Your internet provider."},
	{Key: "SERVICE_ID", Section: "Service details", Help: "Your service or account number (on your bill)."},
	{Key: "CONNECTION_TYPE", Section: "Service details",
		Help: "How you're connected, in any words: FTTP / FTTH, FTTN, VDSL, HFC / Cable, Fixed Wireless, 5G home internet, Satellite (Starlink)..."},

	// Steps already taken (#94): the help desk's first questions, answered
	// in the report as the customer's own account.
	{Key: "STEP_RESTARTED", Section: "Steps already taken",
		Help: "The date you restarted the modem and router (YYYY-MM-DD, not after today),\nor empty. Each step's date goes in the fault report as your own account, so\nthe ISP's help desk can see it's done."},
	{Key: "STEP_OTHER_CABLE", Section: "Steps already taken", Help: "The date you tried another cable, or empty."},
	{Key: "STEP_WIRED", Section: "Steps already taken", Help: "The date you plugged a computer straight into the router with a cable, or empty."},
	{Key: "STEP_NBN_LIGHTS", Section: "Steps already taken", Help: "The date you checked the lights on the NBN connection box (or modem), or empty."},
	{Key: "STEP_DEVICES_OFF", Section: "Steps already taken", Help: "The date you turned off or disconnected the other devices on the network, or empty."},
	{Key: "STEPS_OTHER", Section: "Steps already taken", Help: "Anything else you've tried, in your own words, with when."},
})

// ServiceSteps are the steps report.conf can date (#94), in the report's
// order, with how the report words each.
var ServiceSteps = []struct{ Key, Label string }{
	{"STEP_RESTARTED", "Restarted the modem and router"},
	{"STEP_OTHER_CABLE", "Tried another cable"},
	{"STEP_WIRED", "Plugged a computer straight into the router"},
	{"STEP_NBN_LIGHTS", "Checked the NBN connection box's lights"},
	{"STEP_DEVICES_OFF", "Turned off the other devices on the network"},
}

func withFile(file string, defs []settingDef) []settingDef {
	for i := range defs {
		defs[i].File = file
	}
	return defs
}

// removedKeys are settings from before v1.0, with what replaced them. `check`
// and the Settings page point them out; they're otherwise ignored.
var removedKeys = map[string]string{
	"DROP_AFTER":       "EVENT_DROPOUT in events.conf decides when the internet counts as down",
	"DEGRADED_LOSS":    "the EVENT_HEAVY_PACKET_LOSS rule in events.conf replaces it",
	"DEGRADED_LATENCY": "LATENCY_HIGH and the latency rules in events.conf replace it",
	"DEGRADED_JITTER":  "the EVENT_HIGH_JITTER rule in events.conf replaces it",
	"WEBHOOK_EVENTS":   "WEBHOOK_SEVERITY in events.conf picks what to alert on",
	"TARGET":           "use TARGETS (a list); TARGET was the old scripts' setting",
	"TRACE_PROTOCOL":   "the programs always trace with ICMP; it's the scripts' setting, in droptrace-scripts.conf",
}

// UnusedKeys says which settings this build and packaging have no use for,
// and why. They're still valid and kept (the same files work in every
// edition, so they can be swapped); `check` notes the ones that are set.
func UnusedKeys() map[string]string {
	out := map[string]string{}
	if !about.HasGUI {
		out["UPDATE_CHECK"] = "without the desktop app, only the web page's update banner uses it, and the web page is off"
		out["NOTIFY_SEVERITY"] = "only the desktop app shows notifications"
	}
	if platform.Docker() {
		out["WEB_SETTINGS"] = "in Docker the web page can't save: the settings come from docker-compose.yml"
		out["WEB_FIREWALL"] = "in Docker the host's firewall is left to you"
		out["EVENT_WRONG_NETWORK"] = "Docker has no wrong-network check: each container keeps to its own profile"
	}
	if platform.UserMode() {
		noTrace := "in user mode, pings can't trace the route"
		out["HOP_COUNT"], out["TRACE_EVERY"], out["TRACE_MAX_HOPS"] = noTrace, noTrace, noTrace
		out["WEB_FIREWALL"] = "in user mode no firewall ports are opened"
		out["WEB_SETTINGS"] = "in user mode there's no web page"
	}
	if CfgExplicit {
		out["EVENT_WRONG_NETWORK"] = "the wrong-network check needs profiles, which --config doesn't use"
	}
	return out
}

// Unused are the settings changed from their defaults that this edition has
// no use for (UnusedKeys), in the order of SettingDefs. (The config files
// list every setting, so being in a file says nothing.)
func (c *Config) Unused() []string {
	unused := UnusedKeys()
	if c.WebPort != 0 {
		delete(unused, "UPDATE_CHECK") // the service checks for the web page's banner (#81)
	}
	var keys []string
	for _, d := range SettingDefs {
		if _, skip := unused[d.Key]; skip && !strings.EqualFold(strings.TrimSpace(c.Raw[d.Key]), d.Default) {
			keys = append(keys, d.Key)
		}
	}
	return keys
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
	File    string   // droptrace.conf, if it exists
	Path    string   // the droptrace.conf it was loaded from (whether or not it exists)
	Profile string   // the profile it belongs to, or "" for --config
	Files   []string // every config file that was read

	Targets       []Target
	IPv6          string
	Targets6      []Target
	Gateway       string   // "auto", "off" or an IP
	LanAddrs      []Target // LAN_ADDRESSES: devices on your side a traceroute never shows
	HopCount      int      // hops to watch at most (maxAutoHops with "auto")
	HopAuto       bool     // HOP_COUNT="auto": up to the first ISP hop and one more
	Interface     string
	PingEvery     time.Duration
	PingTimeout   time.Duration
	LatencyHigh   float64 // ms; 0 means auto
	LatencySevere float64 // ms; 0 means auto
	JitterHigh    float64 // ms; 0 means auto
	DynamicSetup  bool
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
	SpeedProvider string // cloudflare, or librespeed or ookla while it's on: the speed test's default
	SpeedLibre    bool   // SPEEDTEST_LIBRESPEED: LibreSpeed is offered
	SpeedOokla    bool   // SPEEDTEST_OOKLA: Ookla's CLI is offered
	SpeedServer   string // the LibreSpeed server, or ""
	OoklaAccept   bool   // SPEEDTEST_OOKLA_ACCEPT: the person accepts Ookla's terms, for DropTrace to pass on
	OoklaServer   string // an Ookla server ID, or ""
	WebPort       int
	WebBind       string
	WebTLS        bool
	WebCert       string
	WebKey        string
	WebRedirect   int
	WebFirewall   bool
	LoginAttempts int
	LoginLockout  time.Duration
	TrustedProxy  []*net.IPNet
	Metrics       bool
	WebUser       string
	WebNoLogin    bool   // WEB_NO_LOGIN: serve the page without a login
	WebSettings   bool   // WEB_SETTINGS: saving from the web page (#80)
	WebPassHash   string // WEB_PASSWORD_HASH
	WebPassPlain  string // WEB_PASSWORD, from DT_WEB_PASSWORD (Docker)
	SecretsHidden bool   // secrets.conf couldn't be read (not an administrator)
	LogDir        string
	KeepDays      int
	DiskMinFree   SizeOrPct
	MaxLogSize    int64
	LogsAdminOnly bool // LOGS_READABLE_BY="admins"
	Timezone      string
	UpdateCheck   bool

	// events.conf
	Rules           []Rule
	NotifySeverity  Severity
	WebhookSeverity Severity
	WebhookURL      string
	WebhookFormat   string

	// report.conf
	Service ServiceDetails
	Origin  *ExportOrigin // the Viewer: where these logs came from (analyser/viewer.go)

	// Worked out from the rules (see deriveInterim): the dropout count and
	// the charts' threshold lines.
	DropAfter  int
	DegLoss    float64
	DegLatency float64
	DegJitter  float64
}

// ServiceDetails are what report.conf says about the internet service.
type ServiceDetails struct {
	Customer   string        `json:"customer,omitempty"`
	ISP        string        `json:"isp,omitempty"`
	ServiceID  string        `json:"service_id,omitempty"`
	Connection string        `json:"connection,omitempty"`
	Steps      []ServiceStep `json:"steps,omitempty"`       // the steps already taken, by date (#94)
	StepsOther string        `json:"steps_other,omitempty"` // anything else tried, in the person's words
}

// A ServiceStep is one step already taken, as the person says.
type ServiceStep struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Date  string `json:"date"` // YYYY-MM-DD
}

// Empty says whether report.conf gave nothing.
func (s ServiceDetails) Empty() bool {
	return s.Customer == "" && s.ISP == "" && s.ServiceID == "" && s.Connection == "" && len(s.Steps) == 0 && s.StepsOther == ""
}

// serviceSteps reads the dated steps from the settings, oldest first; a
// date that isn't one is a setting error.
func serviceSteps(raw map[string]string, bad func(k, msg string)) []ServiceStep {
	var out []ServiceStep
	for _, s := range ServiceSteps {
		v := strings.TrimSpace(raw[s.Key])
		if v == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", v); err != nil {
			bad(s.Key, "must be a date like 2026-12-10 (year, month, day), or empty")
			continue
		}
		out = append(out, ServiceStep{Key: s.Key, Label: s.Label, Date: v})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Date < out[b].Date })
	return out
}

// StepsAfterToday gives the steps in values dated after today on this
// computer's clock, by key (#94). Saving and checking a change use it, never
// reading the settings: a clock that's wrong at start-up mustn't stop the
// monitor, and an export opened a time zone behind keeps its steps.
func StepsAfterToday(values map[string]string, now time.Time) map[string]string {
	today := now.Format("2006-01-02")
	out := map[string]string{}
	for _, s := range ServiceSteps {
		v := strings.TrimSpace(values[s.Key])
		if _, err := time.Parse("2006-01-02", v); err == nil && v > today {
			out[s.Key] = "can't be after today (" + today + " by this computer's clock)"
		}
	}
	return out
}

// withProblems adds "KEY: message" lines to a settings error.
func withProblems(err error, more map[string]string) error {
	var lines []string
	if err != nil {
		lines = append(lines, err.Error())
	}
	for _, k := range human.SortedKeys(more) {
		lines = append(lines, k+": "+more[k])
	}
	if len(lines) == 0 {
		return nil
	}
	return errors.New(strings.Join(lines, "\n"))
}

// The limits used when LATENCY_HIGH / LATENCY_SEVERE / JITTER_HIGH are "auto"
// and there's no baseline yet.
const (
	FallbackLatencyHigh   = 150.0
	FallbackLatencySevere = 400.0
	FallbackJitterHigh    = 30.0
)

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
		return human.Bytes(s.Bytes)
	}
	return "off"
}

// Where things live when nothing says otherwise: each profile's folders (see
// profile.go). events.conf and report.conf sit beside droptrace.conf,
// wherever that is. --config picks another droptrace.conf.

// DataDir is DropTrace's folder on Windows: C:\ProgramData\DropTrace.
func DataDir() string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "DropTrace")
}

// DefaultConfigPath is the active profile's droptrace.conf (see profile.go).
func DefaultConfigPath() string { return ProfileConfigPath(ActiveProfile()) }

// ConfigPaths gives the three config files that go with this droptrace.conf,
// keyed by file name. An empty path means no files at all.
func ConfigPaths(main string) map[string]string {
	if main == "" {
		return map[string]string{}
	}
	dir := filepath.Dir(main)
	return map[string]string{
		FileCore:    main,
		FileEvents:  filepath.Join(dir, FileEvents),
		FileReport:  filepath.Join(dir, FileReport),
		FileSecrets: filepath.Join(dir, FileSecrets),
	}
}

// DefaultLogDir is where logs go when LOG_DIR is empty and the config isn't one
// of the profiles (--config).
func DefaultLogDir() string { return LogRoot() }

// SystemLogDir is where a system service keeps its logs on this platform.
func SystemLogDir() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(DataDir(), "logs")
	case "darwin":
		return "/Library/Logs/DropTrace"
	}
	return "/var/log/droptrace"
}

// RequestsDir is where the desktop app asks the service to run a speed test
// (engine/speedservice.go): "" where there's no system service to ask
// (Docker, user mode, macOS).
func RequestsDir() string {
	if platform.Docker() || platform.UserMode() {
		return ""
	}
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(DataDir(), "requests")
	case "linux":
		return "/var/lib/droptrace/requests"
	}
	return ""
}

// DockerRequestsDir is Docker's requests folder, in the container's own
// /tmp (a tmpfs): the service makes it at start (0700), so only the
// container's own user (`docker exec`) can add requests. It's there for
// `droptrace diagnostics` (#100).
const DockerRequestsDir = "/tmp/droptrace-requests"

// DiagRequestsDir is where the command line and the desktop app hand a
// Diagnostics change to the service: the requests folder, or Docker's.
func DiagRequestsDir() string {
	if platform.Docker() {
		return DockerRequestsDir
	}
	return RequestsDir()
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

// readConfigFile reads KEY="value" lines from one file. It is read as data,
// never run.
func readConfigFile(path string) (map[string]string, []string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}, nil, err
	}
	vals, warnings := ParseConfigText(decodeText(raw))
	return vals, warnings, nil
}

func ParseConfigText(text string) (map[string]string, []string) {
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
		if key == VersionKey {
			continue // the file's format (formats.go), not a setting
		}
		if why, gone := removedKeys[key]; gone {
			warnings = append(warnings, fmt.Sprintf("line %d: %s was removed in v1.0 and is ignored: %s", n+1, key, why))
			continue
		}
		if !IsKnownKey(key) {
			warnings = append(warnings, fmt.Sprintf("line %d: unknown setting %s, ignored", n+1, key))
			continue
		}
		vals[key] = val
	}
	return vals, warnings
}

// configSet is what's in the config files right now: each file's text and
// values, and the values all together (a later file wins over an earlier one).
type configSet struct {
	Paths    map[string]string // file name -> path
	Text     map[string]string // file name -> text, for files that exist
	Vals     map[string]map[string]string
	All      map[string]string
	Warnings []string
	// secrets.conf exists but this user can't read it (the desktop app as a
	// normal user): its values are unknown, not empty.
	SecretsHidden bool
}

func (s *configSet) Exists(file string) bool { _, ok := s.Text[file]; return ok }

// ReadConfigSet reads droptrace.conf and the files beside it. Missing files
// are fine; other read errors aren't.
func ReadConfigSet(main string) (*configSet, error) {
	s := &configSet{Paths: ConfigPaths(main), Text: map[string]string{}, Vals: map[string]map[string]string{}, All: map[string]string{}}
	for _, f := range ConfigFileNames {
		p, ok := s.Paths[f]
		if !ok {
			continue
		}
		raw, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		if f == FileSecrets && os.IsPermission(err) {
			s.SecretsHidden = true // fine: only administrators and the service read it
			continue
		}
		if err != nil {
			return s, fmt.Errorf("can't read %s: %v", p, err)
		}
		text := decodeText(raw)
		if n := FileFormat(text); n != ConfigVersion {
			return s, FormatError(p, n)
		}
		vals, w := ParseConfigText(text)
		if _, plain := vals[PlainPasswordKey]; plain {
			// A password is only ever stored as its hash.
			delete(vals, PlainPasswordKey)
			w = append(w, PlainPasswordKey+" holds a password in the clear, which isn't used: set it with `droptrace web-password` (it saves it hashed, as WEB_PASSWORD_HASH)")
		}
		s.Text[f], s.Vals[f] = text, vals
		for _, x := range w {
			s.Warnings = append(s.Warnings, p+": "+x)
		}
		for k, v := range vals {
			if home := KeyFile(k); home != f && home == FileSecrets && v != "" {
				s.Warnings = append(s.Warnings, fmt.Sprintf("%s: %s is a secret, but anyone on this computer can read this file: move it to %s (droptrace set %s=... does that)", p, k, FileSecrets, k))
			} else if home != f {
				s.Warnings = append(s.Warnings, fmt.Sprintf("%s: %s belongs in %s, but is used from here", p, k, home))
			}
			s.All[k] = v
		}
	}
	return s, nil
}

// KeyFile is the file a key is written to.
func KeyFile(k string) string {
	if IsEventKey(k) {
		return FileEvents
	}
	if k == PlainPasswordKey {
		return FileSecrets
	}
	for _, d := range SettingDefs {
		if d.Key == k {
			return d.File
		}
	}
	return FileCore
}

func IsKnownKey(k string) bool {
	if IsEventKey(k) || k == PlainPasswordKey {
		return true
	}
	for _, d := range SettingDefs {
		if d.Key == k {
			return true
		}
	}
	return false
}

func SettingDefault(k string) string {
	for _, d := range SettingDefs {
		if d.Key == k {
			return d.Default
		}
	}
	return ""
}

func HasDefault(k string) bool {
	for _, d := range SettingDefs {
		if d.Key == k {
			return true
		}
	}
	return false
}

// LoadConfig merges defaults, the config files and DT_ environment
// variables, then parses and checks the result. Problems are returned all
// together.
func LoadConfig(path string) (*Config, []string, error) {
	set, err := ReadConfigSet(path)
	if err != nil {
		return nil, nil, err
	}
	vals := set.All
	if set.SecretsHidden && strings.TrimSpace(vals["WEB_USER"]) != "" {
		// A normal user can't read secrets.conf; the password is there (the
		// service checks it), so don't call the login half-set.
		vals = MergeValues(vals, map[string]string{"WEB_PASSWORD_HASH": hiddenValue})
	}
	c, err := BuildConfig(vals, true)
	c.SecretsHidden = set.SecretsHidden
	c.Path, c.Profile = path, ProfileOf(path)
	if c.Profile != "" && strings.TrimSpace(c.Raw["LOG_DIR"]) == "" {
		c.LogDir = ProfileLogDir(c.Profile) // each profile keeps its own logs
	}
	if set.Exists(FileCore) {
		c.File = path
	}
	for _, f := range ConfigFileNames {
		if set.Exists(f) {
			c.Files = append(c.Files, set.Paths[f])
		}
	}
	return c, set.Warnings, err
}

// BuildConfig makes a Config from defaults, file values and (optionally) the
// environment. The Settings page uses it without the environment to check
// what it's about to save, with the same rules as the service.
func BuildConfig(file map[string]string, env bool) (*Config, error) {
	c := &Config{Raw: map[string]string{}, Sources: map[string]string{}}
	for _, d := range SettingDefs {
		c.Raw[d.Key] = d.Default
		c.Sources[d.Key] = "default"
	}
	for k, v := range file {
		if IsKnownKey(k) {
			c.Raw[k] = v
			c.Sources[k] = "config file"
		}
	}
	if env {
		for _, kv := range os.Environ() {
			k, v, _ := strings.Cut(kv, "=")
			k, ok := strings.CutPrefix(strings.ToUpper(k), platform.EnvPrefix) // Windows names ignore case
			if !ok || !IsKnownKey(k) {
				continue
			}
			c.Raw[k] = v
			c.Sources[k] = "environment (" + platform.EnvPrefix + k + ")"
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

func ParseTargets(s string, want6 bool) ([]Target, error) {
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

// MaxLanAddrs is the most LAN_ADDRESSES there can be.
const MaxLanAddrs = 5

// ParseLanAddrs reads LAN_ADDRESSES: devices on your side that a traceroute
// never shows (a bridged modem, say). They count as your side in
// the verdicts, so only private and link-local IPv4 addresses are taken.
func ParseLanAddrs(s string) ([]Target, error) {
	for _, item := range splitList(s) {
		if ip := net.ParseIP(strings.Trim(strings.Fields(item)[0], "[]")); ip != nil && ip.To4() == nil {
			return nil, fmt.Errorf("%s is IPv6: only IPv4 addresses go here", ip)
		}
	}
	ts, err := ParseTargets(s, false)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, t := range ts {
		if !LanAddr(t.IP) {
			return nil, fmt.Errorf("%s isn't a private address (10.x, 172.16-31.x, 192.168.x or 169.254.x): only devices on your side go here", t.IP)
		}
		if seen[t.IP.String()] {
			return nil, fmt.Errorf("%s is listed twice", t.IP)
		}
		seen[t.IP.String()] = true
	}
	if len(ts) > MaxLanAddrs {
		return nil, fmt.Errorf("at most %d addresses", MaxLanAddrs)
	}
	return ts, nil
}

// LanAddr says whether ip can be one of LAN_ADDRESSES: a private or
// link-local IPv4 address.
func LanAddr(ip net.IP) bool {
	return ip.To4() != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func (c *Config) parse() []string {
	var errs []string
	bad := func(key, msg string) { errs = append(errs, key+": "+msg) }
	// A value sits inside "quotes" in the file, so it can't hold one itself.
	for _, k := range human.SortedKeys(c.Raw) {
		if strings.Contains(c.Raw[k], `"`) {
			bad(k, `can't contain a double quote (")`)
		}
	}
	intIn := func(key string, min, max int) int {
		v, err := strconv.Atoi(strings.TrimSpace(c.Raw[key]))
		if err != nil || v < min || v > max {
			bad(key, fmt.Sprintf("must be a whole number from %d to %d (got %q)", min, max, c.Raw[key]))
			return min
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
	secsF := func(key string, min, max float64) time.Duration {
		v, err := parseFinite(strings.TrimSpace(c.Raw[key]))
		if err != nil || v < min || v > max {
			bad(key, fmt.Sprintf("must be a number of seconds from %s to %s (got %q)", human.Num(min), human.Num(max), c.Raw[key]))
			return time.Duration(min * float64(time.Second))
		}
		return time.Duration(v * float64(time.Second))
	}
	autoMs := func(key string) float64 {
		v := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(c.Raw[key]), "ms"))
		if v == "auto" || v == "" {
			return 0
		}
		f, err := parseFinite(v)
		if err != nil || f <= 0 || f > 60000 {
			bad(key, fmt.Sprintf("must be auto or a time in ms, like 150 (got %q)", c.Raw[key]))
			return 0
		}
		return f
	}

	var err error
	if c.Targets, err = ParseTargets(c.Raw["TARGETS"], false); err != nil {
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
	if c.Targets6, err = ParseTargets(c.Raw["TARGETS6"], true); err != nil {
		bad("TARGETS6", err.Error())
	} else if c.IPv6 == "on" && len(c.Targets6) == 0 {
		bad("TARGETS6", "IPV6 is on, so at least one IPv6 target is needed")
	} else if len(c.Targets6) > 20 {
		bad("TARGETS6", "at most 20 targets")
	}
	if c.LanAddrs, err = ParseLanAddrs(c.Raw["LAN_ADDRESSES"]); err != nil {
		bad("LAN_ADDRESSES", err.Error())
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
	if strings.EqualFold(strings.TrimSpace(c.Raw["HOP_COUNT"]), "auto") {
		c.HopAuto, c.HopCount = true, MaxAutoHops
	} else {
		c.HopCount = intIn("HOP_COUNT", 0, 10)
	}
	c.Interface = strings.TrimSpace(c.Raw["INTERFACE"])
	if c.Interface != "" {
		if _, e := net.InterfaceByName(c.Interface); e != nil {
			bad("INTERFACE", fmt.Sprintf("no network adapter called %q on this machine", c.Interface))
		}
	}
	c.PingEvery = secsF("PING_EVERY", 0.5, 60)
	c.PingTimeout = secsF("PING_TIMEOUT", 0.1, 10)
	c.LatencyHigh = autoMs("LATENCY_HIGH")
	c.LatencySevere = autoMs("LATENCY_SEVERE")
	c.JitterHigh = autoMs("JITTER_HIGH")
	if c.LatencyHigh > 0 && c.LatencySevere > 0 && c.LatencySevere <= c.LatencyHigh {
		bad("LATENCY_SEVERE", "must be more than LATENCY_HIGH")
	}
	c.DynamicSetup = onOff("DYNAMIC_SETUP")
	c.TraceEvery = secs("TRACE_EVERY", 30, 86400)
	c.TraceMaxHops = intIn("TRACE_MAX_HOPS", 1, 64)
	if c.HopCount > c.TraceMaxHops && !c.HopAuto {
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
		if !strings.HasPrefix(u, "https://") {
			// Over plain HTTP anyone on the path could report a false IP.
			bad("PUBLIC_IP_URLS", fmt.Sprintf("%q must start with https://", u))
		}
	}
	if c.PublicIP && len(c.PublicIPURLs) == 0 {
		bad("PUBLIC_IP_URLS", "needs at least one URL while PUBLIC_IP_CHECK is on")
	}
	c.PublicIPEvery = secs("PUBLIC_IP_EVERY", 60, 86400)
	// LibreSpeed and Ookla are each turned on or off (#60); a provider's own
	// settings are kept while it's off, and checked only while it's on.
	c.SpeedLibre = onOff("SPEEDTEST_LIBRESPEED")
	c.SpeedOokla = onOff("SPEEDTEST_OOKLA")
	c.SpeedProvider = strings.ToLower(strings.TrimSpace(c.Raw["SPEEDTEST_PROVIDER"]))
	switch c.SpeedProvider {
	case "cloudflare":
	case "librespeed":
		if !c.SpeedLibre {
			bad("SPEEDTEST_PROVIDER", "is librespeed, but SPEEDTEST_LIBRESPEED is off: turn it on, or make the default cloudflare")
		}
	case "ookla":
		if !c.SpeedOokla {
			bad("SPEEDTEST_PROVIDER", "is ookla, but SPEEDTEST_OOKLA is off: turn it on, or make the default cloudflare")
		}
	default:
		bad("SPEEDTEST_PROVIDER", "must be cloudflare, librespeed or ookla")
	}
	c.OoklaAccept = onOff("SPEEDTEST_OOKLA_ACCEPT")
	c.OoklaServer = strings.TrimSpace(c.Raw["SPEEDTEST_OOKLA_SERVER"])
	if c.SpeedOokla && c.OoklaServer != "" {
		if n, err := strconv.Atoi(c.OoklaServer); err != nil || n < 1 || len(c.OoklaServer) > 9 || strings.Trim(c.OoklaServer, "0123456789") != "" {
			bad("SPEEDTEST_OOKLA_SERVER", "must be an Ookla server's ID (a number), or empty for the nearest")
		}
	}
	c.SpeedServer = strings.TrimSpace(c.Raw["SPEEDTEST_SERVER"])
	switch {
	case !c.SpeedLibre:
	case c.SpeedServer == "":
		bad("SPEEDTEST_SERVER", "needs a LibreSpeed server's address while SPEEDTEST_LIBRESPEED is on")
	default:
		if err := checkSpeedServer(c.SpeedServer); err != nil {
			bad("SPEEDTEST_SERVER", err.Error())
		}
	}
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
	sev := func(key string) Severity {
		v, err := ParseSeverity(c.Raw[key])
		if err != nil {
			bad(key, err.Error())
		}
		return v
	}
	c.NotifySeverity = sev("NOTIFY_SEVERITY")
	c.WebhookSeverity = sev("WEBHOOK_SEVERITY")
	rules, ruleErrs := parseRules(c.Raw)
	c.Rules = rules
	for _, k := range human.SortedKeys(ruleErrs) {
		bad(k, ruleErrs[k])
	}
	if ruleErrs["EVENT_DROPOUT"] == "" {
		if d, ok := c.Rule("EVENT_DROPOUT"); !ok {
			bad("EVENT_DROPOUT", "can't be off or empty: it decides when the internet counts as down")
		} else if d.Cond.Kind != CondLost || !d.Cond.InARow || (d.Watch.Kind != WatchAllTargets && d.Watch.Kind != WatchInternet) {
			bad("EVENT_DROPOUT", "must be \"<severity> | all targets | N lost in a row\"")
		}
	}
	c.Service = ServiceDetails{Customer: strings.TrimSpace(c.Raw["CUSTOMER_NAME"]), ISP: strings.TrimSpace(c.Raw["ISP_NAME"]),
		ServiceID: strings.TrimSpace(c.Raw["SERVICE_ID"]), Connection: strings.TrimSpace(c.Raw["CONNECTION_TYPE"]),
		Steps: serviceSteps(c.Raw, bad), StepsOther: strings.TrimSpace(c.Raw["STEPS_OTHER"])}
	c.deriveInterim()
	c.LogDir = expandEnv(strings.TrimSpace(c.Raw["LOG_DIR"]))
	if c.LogDir == "" {
		c.LogDir = DefaultLogDir()
	} else if !isAbsPath(c.LogDir) {
		bad("LOG_DIR", "must be a full path (e.g. "+DefaultLogDir()+"), or empty for the standard place")
	}
	c.WebPort = intIn("WEB_PORT", 0, 65535)
	c.WebBind = strings.TrimSpace(c.Raw["WEB_BIND"])
	if c.WebBind == "" {
		c.WebBind = "0.0.0.0"
	}
	if net.ParseIP(c.WebBind) == nil {
		bad("WEB_BIND", "must be an IP address, e.g. 0.0.0.0")
	}
	c.WebUser = strings.TrimSpace(c.Raw["WEB_USER"])
	c.WebPassHash, c.WebPassPlain = strings.TrimSpace(c.Raw["WEB_PASSWORD_HASH"]), c.Raw[PlainPasswordKey]
	if c.WebPassHash != "" && c.WebPassHash != hiddenValue {
		if _, err := ParsePasswordHash(c.WebPassHash); err != nil {
			bad("WEB_PASSWORD_HASH", err.Error())
		}
	}
	if strings.Contains(c.WebUser, ":") {
		bad("WEB_USER", "can't contain a colon (the browser's login can't carry one)")
	}
	// WEB_USER alone is fine (the page stays off until the password is set,
	// #9); a password with no user name isn't.
	if c.WebUser == "" && (c.WebPassHash != "" || c.WebPassPlain != "") {
		bad("WEB_USER", "a password is set but no user name: set WEB_USER too (`droptrace web-password --user NAME` sets both), or empty WEB_PASSWORD_HASH for no login")
	}
	c.WebNoLogin = onOff("WEB_NO_LOGIN")
	c.WebSettings = onOff("WEB_SETTINGS")
	c.WebTLS = onOff("WEB_TLS")
	c.WebCert, c.WebKey = strings.TrimSpace(c.Raw["WEB_CERT"]), strings.TrimSpace(c.Raw["WEB_KEY"])
	if (c.WebCert == "") != (c.WebKey == "") {
		bad("WEB_KEY", "set WEB_CERT and WEB_KEY together (or leave both empty for the self-signed certificate)")
	}
	c.WebRedirect = intIn("WEB_REDIRECT_PORT", 0, 65535)
	c.WebFirewall = onOff("WEB_FIREWALL")
	if c.WebTLS && c.WebPort != 0 && c.WebRedirect == c.WebPort {
		bad("WEB_REDIRECT_PORT", "can't be the same port as WEB_PORT (use 0 to turn it off)")
	}
	c.LoginAttempts = intIn("WEB_LOGIN_ATTEMPTS", 0, 1000)
	if v := strings.TrimSpace(c.Raw["WEB_LOGIN_LOCKOUT"]); v != "0" {
		if c.LoginLockout, err = parseRuleDur(v); err != nil {
			bad("WEB_LOGIN_LOCKOUT", "must be a time from 1s to 7d, like 15m or 1h, or 0 (got "+strconv.Quote(v)+")")
		}
	}
	for _, p := range splitList(c.Raw["WEB_TRUSTED_PROXY"]) {
		if !strings.Contains(p, "/") {
			if ip := net.ParseIP(p); ip != nil {
				if ip.To4() != nil {
					p += "/32"
				} else {
					p += "/128"
				}
			}
		}
		_, n, e := net.ParseCIDR(p)
		if e != nil {
			bad("WEB_TRUSTED_PROXY", fmt.Sprintf("%q isn't an IP address or a range like 192.168.1.0/24", p))
			continue
		}
		c.TrustedProxy = append(c.TrustedProxy, n)
	}
	c.Metrics = onOff("METRICS")
	if c.Metrics && c.WebPort == 0 {
		bad("METRICS", "needs the web page on (WEB_PORT isn't 0)")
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
	switch v := strings.ToLower(strings.TrimSpace(c.Raw["LOGS_READABLE_BY"])); v {
	case "", "users":
	case "admins":
		c.LogsAdminOnly = true
	default:
		bad("LOGS_READABLE_BY", fmt.Sprintf("must be users or admins (got %q)", c.Raw["LOGS_READABLE_BY"]))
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
		v, err := parseFinite(strings.TrimSuffix(s, "%"))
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
	v, err := parseFinite(s)
	if err != nil || v < 0 || v*float64(mult) > 1<<62 {
		return SizeOrPct{}, fmt.Errorf("%q isn't a size like 500M, 2G or 10%%", s)
	}
	return SizeOrPct{Bytes: int64(v * float64(mult))}, nil
}

// configHeaders start each file defaultConfigText writes.
var configHeaders = map[string]string{ // #nosec G101 -- config file headers that mention secrets.conf, not credentials
	FileScripts: `# DropTrace scripts configuration
#
# The scripts edition's settings. Each one means the same, with the same
# default and syntax, as the setting of the same name in the programs'
# droptrace.conf; the scripts just have fewer. One setting per line, as
# KEY="value". This file is read as data, never run.
#
# Every setting can also be set with an environment variable named DT_<KEY>,
# e.g. DT_TARGETS="1.1.1.1 Cloudflare". Environment variables win over this file.
#
# After editing by hand, check it and restart (as root/administrator):
#   droptrace check
#   droptrace restart
`,
	FileCore: `# DropTrace configuration
#
# One setting per line, as KEY="value". This file is read as data, never run.
# The event rules and alerts are in events.conf, and the service details for
# the ISP report in report.conf, both beside this file.
#
# Every setting can also be set with an environment variable named DT_<KEY>,
# e.g. DT_TARGETS="1.1.1.1 Cloudflare". Environment variables win over files.
#
# After editing by hand, check it and restart the service (as root/administrator):
#   droptrace check
#   droptrace restart
`,
	FileEvents: `# DropTrace events and alerts
#
# Each rule is one line:
#
#   EVENT_<NAME>="severity | watch | condition [| options]"
#
# The name becomes the title (EVENT_CONSECUTIVE_LOSS is "Consecutive loss").
# Add your own with any name; set a rule's severity to "off" to turn it off.
#
# severity:  info, low, medium, high, critical, or off
# watch:     any target, all targets, target <ip>, router, lan <ip>, any lan,
#            hop <n>, any hop, internet, ipv6, dns, tcp, public ip, route,
#            adapter (Windows), system
# condition: N lost [in a row | within <time>]
#            N replies over <ms | LATENCY_HIGH | LATENCY_SEVERE> [in a row | within <time>]
#            loss over X% for <time>
#            latency over <ms | LATENCY_HIGH | LATENCY_SEVERE> for <time>
#            jitter over <ms | JITTER_HIGH> for <time>
#            down for <time>
#            N dropouts within <time>
#            fails, all lookups fail, system fails, any check fails, changes,
#            goes down, clock not synced, disk below DISK_MIN_FREE,
#            monitor starts or stops, web login locked out,
#            not this profile's network
# options:   alert=always or alert=never (ignore the severity settings below),
#            cooldown=<time> (quiet time before this rule shows or alerts again)
#
# Times look like 30s, 5m, 1h. Counted conditions count pings (one every
# PING_EVERY seconds in droptrace.conf). Every event is logged, whatever its
# severity; the severities below decide which ones alert.
`,
	FileReport: `# DropTrace service details
#
# Printed at the top of the ISP fault report. All optional.
`,
	FileSecrets: `# DropTrace secrets
#
# The webhook URL and the web page's password (as a hash). Only root /
# administrators and the DropTrace service can read this file, so other people
# using this computer can't see them. The desktop app's Settings page can replace them
# (after the administrator prompt) but never shows them.
`,
}

// DefaultConfigText is one of the commented config files written on install:
// file is fileCore, fileEvents, fileReport or fileSecrets. It's the same text everywhere
// (and identical to the copies in the repo); on Windows it gets CRLF line
// endings so Notepad on older Windows Server shows it properly.
func DefaultConfigText(file string, overrides map[string]string) string {
	var b strings.Builder
	b.WriteString(configHeaders[file])
	b.WriteString("\n" + VersionComment + "\n" + VersionKey + "=\"" + strconv.Itoa(ConfigVersion) + "\"\n")
	section := ""
	defs := SettingDefs
	if file == FileScripts {
		defs = ScriptsSettingDefs()
	}
	for _, d := range defs {
		if d.File != file {
			continue
		}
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
	var extra []string
	for _, k := range human.SortedKeys(overrides) {
		if KeyFile(k) == file && !HasDefault(k) && strings.TrimSpace(overrides[k]) != "" {
			extra = append(extra, k+"=\""+cleanValue(overrides[k])+"\"")
		}
	}
	if len(extra) > 0 {
		b.WriteString("\n# ---- Your own rules " + strings.Repeat("-", 45) + "\n\n" + strings.Join(extra, "\n") + "\n")
	}
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(b.String(), "\n", "\r\n")
	}
	return b.String()
}

// cleanValue keeps a value on one line and inside its quotes. Values with a
// double quote are rejected before they get here (Config.parse); dropping
// one is only a last resort.
func cleanValue(v string) string {
	return strings.ReplaceAll(oneLine(v), "\"", "")
}

// oneLine puts a value typed on several lines onto one.
func oneLine(v string) string {
	v = strings.ReplaceAll(v, "\r", " ")
	return strings.TrimSpace(strings.ReplaceAll(v, "\n", ", "))
}

// updateConfigText changes settings in a config file's text while keeping
// everything else exactly as it was: comments, order, blank lines, unknown
// settings and line endings. Only the lines for changed keys are rewritten.
// A key not in the file is added at the end. A key set to its default that
// isn't in the file is left out, so the file only holds what was chosen. An
// event rule of the person's own set to "" is removed.
func updateConfigText(text string, changes map[string]string) string {
	nl := "\n"
	if strings.Contains(text, "\r\n") || (text == "" && runtime.GOOS == "windows") {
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
		done[key] = true
		if removable(key, v) {
			lines[i] = "\x00" // dropped below
			continue
		}
		lines[i] = indent + prefix + key + "=\"" + cleanValue(v) + "\""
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
		switch {
		case seen[key] > 1 && removable(key, changes[key]):
			lines[i] = "\x00"
		case seen[key] > 1:
			lines[i] = "# " + strings.TrimSpace(l) + "   # (replaced by the line above)"
		}
	}
	kept := lines[:0]
	for _, l := range lines {
		if l != "\x00" {
			kept = append(kept, l)
		}
	}
	lines = kept
	var add []string
	for _, d := range SettingDefs { // keep a stable, sensible order
		v, change := changes[d.Key]
		if !change || done[d.Key] {
			continue
		}
		if v == d.Default {
			continue
		}
		add = append(add, d.Key+"=\""+cleanValue(v)+"\"")
	}
	for _, k := range human.SortedKeys(changes) { // then the person's own rules
		if !HasDefault(k) && !done[k] && !removable(k, changes[k]) {
			add = append(add, k+"=\""+cleanValue(changes[k])+"\"")
		}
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

// removable says whether setting key to v takes its line out: only the
// person's own rules can go; a built-in one is turned off instead.
func removable(key, v string) bool {
	return v == dropKey || (IsEventKey(key) && !HasDefault(key) && strings.TrimSpace(v) == "")
}

// dropKey, as a change, removes the key's line from a file (a secret moving
// out of droptrace.conf or events.conf into secrets.conf).
const dropKey = "\x00drop"

// WebHasLogin says WEB_USER and a password are both set, so the web page asks
// for them. WEB_USER alone isn't a login: the page stays off (#9).
func (c *Config) WebHasLogin() bool {
	return c.WebUser != "" && (c.WebPassHash != "" || c.WebPassPlain != "")
}

// WebSaveOff says why this profile's web page can't save (so it can't change
// the settings or profiles back), or "" when it can (#80, #87).
func (c *Config) WebSaveOff() string {
	switch {
	case c.WebPort == 0:
		return "the web page is turned off"
	case !c.WebSettings:
		return "saving from the web page is turned off (WEB_SETTINGS)"
	case c.WebNoLogin || !c.WebHasLogin():
		return "saving from the web page needs its login"
	}
	return ""
}

// WebPageKeys are the web page's own settings and login: what a profile made
// from the web page with the standard settings keeps of the monitored
// profile's, so the page can still reach it (#87).
var WebPageKeys = []string{"WEB_PORT", "WEB_TLS", "WEB_CERT", "WEB_KEY", "WEB_REDIRECT_PORT", "WEB_FIREWALL", "WEB_BIND",
	"WEB_USER", "WEB_PASSWORD_HASH", "WEB_NO_LOGIN", "WEB_SETTINGS", "WEB_LOGIN_ATTEMPTS", "WEB_LOGIN_LOCKOUT", "WEB_TRUSTED_PROXY"}

// Describe lists every setting with its value and where it came from,
// grouped by file.
func (c *Config) Describe() string {
	var b strings.Builder
	keys := map[string][]string{}
	width := 0
	for _, d := range SettingDefs {
		keys[d.File] = append(keys[d.File], d.Key)
	}
	for _, k := range human.SortedKeys(c.Raw) {
		if !HasDefault(k) {
			keys[KeyFile(k)] = append(keys[KeyFile(k)], k)
		}
	}
	for _, ks := range keys {
		for _, k := range ks {
			width = max(width, len(k))
		}
	}
	for _, f := range ConfigFileNames {
		fmt.Fprintf(&b, "  %s\n", f)
		for _, k := range keys[f] {
			v := c.Raw[k]
			switch {
			case IsSecretKey(k) && c.SecretsHidden && c.Sources[k] == "default":
				v = "(only an administrator can see this)"
			case k == "WEBHOOK_URL" && v != "":
				v = RedactURL(v)
			case (k == "WEB_PASSWORD_HASH" || k == PlainPasswordKey) && v != "":
				v = "(set, hidden)"
			}
			fmt.Fprintf(&b, "    %-*s  %-46s  [%s]\n", width, k, "\""+v+"\"", c.Sources[k])
		}
	}
	return b.String()
}

// RedactURL hides everything after the host, since webhook URLs carry secrets.
func RedactURL(u string) string {
	i := strings.Index(u, "://")
	if i < 0 {
		return "(set)"
	}
	rest := u[i+3:]
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	// A login in the URL (user:password@host) is a secret too.
	if j := strings.LastIndexByte(rest, '@'); j >= 0 {
		rest = rest[j+1:]
	}
	return u[:i+3] + rest + "/…"
}

// scriptsDefs are the scripts' settings (scripts/droptrace-scripts.conf). Each
// is the programs' setting of the same name, with the same default, syntax and
// section; only the help is reworded where the scripts do less. TARGETS ships
// with one target (the scripts use the last one in a list), PING_TIMEOUT stays
// within PING_EVERY (the scripts ping one at a time), and TRACE_PROTOCOL is the
// scripts' own.
var scriptsDefs = []settingDef{
	{Key: "TARGETS", Default: "8.8.8.8 Google",
		Help: "The internet target to ping: an IP with an optional label, written the same way\nas in droptrace.conf. The scripts ping one target: given a list, they use the\nlast one. Use an IP, so a DNS fault can't look like a dropout. IPv4 by default;\nan IPv6 address works too (ping6 / traceroute6 on Linux and macOS)."},
	{Key: "INTERFACE",
		Help: "Network interface to test from: e.g. eth0 (Linux) or en0 (macOS). Empty uses the\ndefault route. Windows always uses the default route."},
	{Key: "PING_EVERY", Help: "Seconds between pings (0.5 to 60)."},
	{Key: "PING_TIMEOUT", Default: "1",
		Help: "Seconds to wait for each reply before it counts as lost. No more than PING_EVERY\n(the scripts send one ping at a time)."},
	{Key: "TRACE_EVERY", Help: "Seconds between scheduled traceroutes. One also runs at the start and end of\nevery dropout."},
	{Key: "TRACE_MAX_HOPS"},
	{Key: "TRACE_PROTOCOL", Default: "icmp", Section: "Traceroute",
		Help: "Scripts only: traceroute probe type on Linux and macOS, icmp, udp or tcp. icmp\nmatches the programs' traceroutes; where it isn't allowed (Linux without root)\nudp is used instead. Windows always uses icmp."},
	{Key: "LOG_DIR",
		Help: "Where the logs go. Empty uses the standard place for this system, the same\nfolder as the programs' default profile, so a program carries on the history:\n  Linux:   /var/log/droptrace/default           (run as a user: ~/.local/state/droptrace/default)\n  Windows: C:\\ProgramData\\DropTrace\\logs\\default   (run as a user: %LOCALAPPDATA%\\DropTrace\\logs\\default)\n  macOS:   /Library/Logs/DropTrace/default       (run as a user: ~/Library/Logs/DropTrace/default)"},
	{Key: "KEEP_DAYS"},
	{Key: "MAX_LOG_SIZE"},
	{Key: "DISK_MIN_FREE"},
	{Key: "LOGS_READABLE_BY",
		Help: "Who can read the logs and this config (they show your route to the internet\nand when you were offline). users: every local user. admins: only\nadministrators (root) and the logger, for shared or managed machines. Applies\nto the service (system) install; a per-user install's folders are its own."},
}

// ScriptsSettingDefs fills each scripts setting from the programs' own.
func ScriptsSettingDefs() []settingDef {
	var out []settingDef
	for _, sd := range scriptsDefs {
		d := sd
		for _, main := range SettingDefs {
			if main.Key != sd.Key {
				continue
			}
			d.Section = main.Section
			if sd.Default == "" {
				d.Default = main.Default
			}
			if sd.Help == "" {
				d.Help = main.Help
			}
		}
		d.File = FileScripts
		out = append(out, d)
	}
	sort.SliceStable(out, func(a, b int) bool { return sectionOrder(out[a].Section) < sectionOrder(out[b].Section) })
	return out
}

// sectionOrder is where a section comes in droptrace.conf.
func sectionOrder(section string) int {
	for i, d := range SettingDefs {
		if d.Section == section {
			return i
		}
	}
	return len(SettingDefs)
}

// parseFinite reads a number, refusing NaN and infinity (which ParseFloat
// accepts, and which slip past every "v < min || v > max" check).
func parseFinite(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err == nil && (math.IsNaN(v) || math.IsInf(v, 0)) {
		err = fmt.Errorf("%q isn't a number", s)
	}
	return v, err
}

// CfgExplicit is set when the settings come from a file outside the profiles
// folder (--config): then there are no profiles to switch.
var CfgExplicit bool

func LatencyText(v, fallback float64) string {
	if v > 0 {
		return human.Num(v) + " ms"
	}
	return "auto (" + human.Num(fallback) + " ms until there's a baseline)"
}

// MaxAutoHops is the most hops HOP_COUNT="auto" watches.
const MaxAutoHops = 6

// ExportOrigin says where the logs being viewed came from. A Config that has
// one belongs to the Viewer: reports name that machine, not this one.
type ExportOrigin struct {
	Host    string
	Version string // the DropTrace that wrote the logs, when known
	Edition string // the edition that wrote them
	Partial bool   // the settings came from the logs' SETTINGS line: the rest weren't recorded
}

// checkSpeedServer checks SPEEDTEST_SERVER: an http or https address with a
// host, and no user name, password, query or fragment (secrets live only in
// secrets.conf).
func checkSpeedServer(s string) error {
	u, err := url.Parse(s)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "":
		return fmt.Errorf("%q must be an address starting with https:// (or http://)", s)
	case u.User != nil:
		return errors.New("can't hold a user name or password")
	case u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(strings.ToLower(u.Path), ".php"):
		return errors.New("is the folder that holds garbage.php and empty.php, e.g. https://speed.example.com/backend/, with nothing after it")
	}
	return nil
}
