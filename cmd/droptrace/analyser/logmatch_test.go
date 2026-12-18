// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The log view's filters pick the right lines from the three logs.
func TestLogMatcherKinds(t *testing.T) {
	ts := "[2026-12-08 21:22:41 +1100] "
	entries := map[string]logstore.LogEntry{
		"ping":      {Text: ts + "PING 8.8.8.8 12.4 | 1.1.1.1 9.8", File: logstore.RawExt},
		"missed":    {Text: ts + "PING 8.8.8.8 * | 1.1.1.1 9.8", File: logstore.RawExt},
		"hopmiss":   {Text: ts + "PING 8.8.8.8 12.4 | 1.1.1.1 9.8 | router 192.168.1.1 0.4 | hop3 203.0.113.1 *", File: logstore.RawExt},
		"retrace":   {Text: ts + "TRACEROUTE (restored) to 8.8.8.8, 20 hops max: reached the target", File: logstore.RawExt},
		"start":     {Text: ts + "START DropTrace v0.4.0-beta (cli), log format 3", File: logstore.RawExt},
		"notsent":   {Text: ts + "PING 8.8.8.8 !notsent | 1.1.1.1 9.8", File: logstore.RawExt},
		"dropout":   {Text: ts + "*** DROPOUT DETECTED *** no internet target answered 2 rounds in a row (since 21:22:41)", File: logstore.RawExt},
		"verdict":   {Text: ts + "VERDICT internet dropout from 21:22:41, down for 8s: ...", File: logstore.EventsExt},
		"dns":       {Text: ts + "DNS google.com via system 14.2", File: logstore.RawExt},
		"trace":     {Text: ts + "TRACEROUTE (scheduled) to 8.8.8.8, 20 hops max: reached the target", File: logstore.RawExt},
		"wifi":      {Text: ts + "WIFI Wi-Fi disconnected", File: logstore.RawExt},
		"signal":    {Text: ts + "WIFI Wi-Fi signal 78%", File: logstore.RawExt},
		"login":     {Text: ts + "WEB LOGIN 192.168.1.20 signed in as \"paul\"", File: logstore.SystemExt},
		"warning":   {Text: ts + "WARNING the web page didn't start", File: logstore.SystemExt},
		"settings":  {Text: ts + "SETTINGS targets 8.8.8.8, DNS google.com via system every 60s, TCP 1.1.1.1:443", File: logstore.RawExt},
		"changed":   {Text: ts + "SETTINGS CHANGED since the last start (saved from the command line by root at 2026-12-08 21:20):\n  KEEP_DAYS: 90 → 60", File: logstore.SystemExt},
		"profiles":  {Text: ts + "PROFILES made Home (a copy of default), from the web page by tester from 192.168.1.20", File: logstore.SystemExt},
		"updated":   {Text: ts + "UPDATED DropTrace v0.4.0-beta → v0.4.1-beta", File: logstore.SystemExt},
		"check":     {Text: ts + "UPDATE CHECK (automatic, from the desktop app): up to date (running v0.4.1-beta)", File: logstore.SystemExt},
		"upstart":   {Text: ts + "UPDATE STARTED DropTrace v0.5.0-beta → v0.5.1-beta (from the command line)", File: logstore.SystemExt},
		"upfail":    {Text: ts + "UPDATE FAILED DropTrace v0.5.0-beta → v0.5.1-beta (from the command line): the download failed; nothing was changed", File: logstore.SystemExt},
		"reinst":    {Text: ts + "REINSTALLED DropTrace v0.5.0-beta (from the command line (droptrace update) by paul at 2026-12-08 21:20)", File: logstore.SystemExt},
		"pubip":     {Text: ts + "PUBLIC IP 203.0.113.9", File: logstore.RawExt},
		"ipchange":  {Text: ts + "EVENT medium Public IP changed: 203.0.113.9 → 203.0.113.10", File: logstore.EventsExt},
		"router":    {Text: ts + "ROUTER 192.168.1.1", File: logstore.RawExt},
		"speed":     {Text: ts + "SPEEDTEST down 98.2 Mbps, up 19.1 Mbps", File: logstore.RawExt},
		"speedev":   {Text: ts + "EVENT info Speed test: 98.2 down", File: logstore.EventsExt},
		"adapterev": {Text: ts + "EVENT medium Wi-Fi disconnected: wlp2s0", File: logstore.EventsExt},
		"alert":     {Text: ts + "ALERT sent: Dropout (high)", File: logstore.EventsExt},
	}
	want := map[string][]string{
		"events":     {"dropout", "verdict", "wifi", "warning", "start", "changed", "profiles", "updated", "upstart", "upfail", "reinst", "ipchange", "router", "speed", "speedev", "adapterev", "alert"},
		"hits":       {"missed", "notsent", "dropout", "retrace", "start", "settings"},
		"dropouts":   {"dropout", "verdict"},
		"missed":     {"missed", "notsent"},
		"pings":      {"ping", "missed", "notsent", "hopmiss"},
		"dns":        {"dns"}, // not the SETTINGS line that names the lookups
		"tcp":        {},
		"traceroute": {"trace", "retrace"},
		"adapter":    {"wifi", "signal", "adapterev"},
		"system":     {"login", "warning", "changed", "profiles", "updated", "check", "upstart", "upfail", "reinst"},
		"settings":   {"changed", "profiles"},
		"updates":    {"updated", "check", "upstart", "upfail", "reinst"},
		"signins":    {"login"},
		"network":    {"pubip", "ipchange", "router"},
		"speedtests": {"speed", "speedev"},
		"alerts":     {"alert"},
	}
	for kind, names := range want {
		match := LogMatcher(kind, "")
		in := map[string]bool{}
		for _, n := range names {
			in[n] = true
		}
		for n, e := range entries {
			if match(e) != in[n] {
				t.Errorf("%s: %s should be %v", kind, n, in[n])
			}
		}
	}
	if !LogMatcher("all", "PAUL")(entries["login"]) || LogMatcher("all", "paul")(entries["ping"]) {
		t.Error("the search should match text, ignoring case")
	}
}
