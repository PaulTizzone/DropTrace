package analyser

import (
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The log view's filters pick the right lines from the three logs.
func TestLogMatcherKinds(t *testing.T) {
	ts := "[2026-12-08 21:22:41 +1100] "
	entries := map[string]logstore.LogEntry{
		"ping":     {Text: ts + "PING 8.8.8.8 12.4 | 1.1.1.1 9.8", File: logstore.RawExt},
		"missed":   {Text: ts + "PING 8.8.8.8 * | 1.1.1.1 9.8", File: logstore.RawExt},
		"hopmiss":  {Text: ts + "PING 8.8.8.8 12.4 | 1.1.1.1 9.8 | router 192.168.1.1 0.4 | hop3 203.0.113.1 *", File: logstore.RawExt},
		"retrace":  {Text: ts + "TRACEROUTE (restored) to 8.8.8.8, 20 hops max: reached the target", File: logstore.RawExt},
		"start":    {Text: ts + "START DropTrace v0.4.0-beta (cli), log format 3", File: logstore.RawExt},
		"notsent":  {Text: ts + "PING 8.8.8.8 !notsent | 1.1.1.1 9.8", File: logstore.RawExt},
		"dropout":  {Text: ts + "*** DROPOUT DETECTED *** no internet target answered 2 rounds in a row (since 21:22:41)", File: logstore.RawExt},
		"verdict":  {Text: ts + "VERDICT internet dropout from 21:22:41, down for 8s: ...", File: logstore.EventsExt},
		"dns":      {Text: ts + "DNS google.com via system 14.2", File: logstore.RawExt},
		"trace":    {Text: ts + "TRACEROUTE (scheduled) to 8.8.8.8, 20 hops max: reached the target", File: logstore.RawExt},
		"wifi":     {Text: ts + "WIFI Wi-Fi disconnected", File: logstore.RawExt},
		"signal":   {Text: ts + "WIFI Wi-Fi signal 78%", File: logstore.RawExt},
		"login":    {Text: ts + "WEB LOGIN 192.168.1.20 signed in as \"paul\"", File: logstore.SystemExt},
		"warning":  {Text: ts + "WARNING the web page didn't start", File: logstore.SystemExt},
		"settings": {Text: ts + "SETTINGS targets 8.8.8.8", File: logstore.RawExt},
	}
	want := map[string][]string{
		"events":     {"dropout", "verdict", "wifi", "warning", "start"},
		"hits":       {"missed", "notsent", "dropout", "retrace", "start", "settings"},
		"dropouts":   {"dropout", "verdict"},
		"missed":     {"missed", "notsent"},
		"pings":      {"ping", "missed", "notsent", "hopmiss"},
		"dns":        {"dns"},
		"traceroute": {"trace", "retrace"},
		"adapter":    {"wifi", "signal"},
		"system":     {"login", "warning"},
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
