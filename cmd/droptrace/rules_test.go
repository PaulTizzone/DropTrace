package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Every shipped rule parses, and writes back exactly as shipped.
func TestDefaultRulesParse(t *testing.T) {
	for _, d := range defaultRuleDefs {
		r, err := parseRule(d.Key, d.Default)
		if err != nil {
			t.Errorf("%s: %v", d.Key, err)
			continue
		}
		again, err := parseRule(d.Key, r.String())
		if err != nil || !reflect.DeepEqual(again, r) {
			t.Errorf("%s round trip: %q (%v), shipped %q", d.Key, r.String(), err, d.Default)
		}
	}
}

func TestParseRule(t *testing.T) {
	cases := []struct {
		in   string
		want Rule
	}{
		{"medium | any target | 4 lost in a row", Rule{Severity: sevMedium, Watch: Watch{Kind: watchAnyTarget}, Cond: Condition{Kind: condLost, Count: 4, InARow: true}}},
		{"low|target 1.1.1.1|2 lost within 30s", Rule{Severity: sevLow, Watch: Watch{Kind: watchTarget}, Cond: Condition{Kind: condLost, Count: 2, Window: 30 * time.Second}}},
		{"HIGH | Hop 2 | 3 replies over 80ms in a row | alert=always cooldown=10m",
			Rule{Severity: sevHigh, Watch: Watch{Kind: watchHop, Hop: 2}, Cond: Condition{Kind: condSlow, Count: 3, InARow: true, Value: 80}, Alert: "always", Cooldown: 10 * time.Minute}},
		{"info | internet | latency over latency_severe for 90s", Rule{Severity: sevInfo, Watch: Watch{Kind: watchInternet}, Cond: Condition{Kind: condLatency, Limit: limitSevere, For: 90 * time.Second}}},
		{"low | internet | jitter over jitter_high for 1m", Rule{Severity: sevLow, Watch: Watch{Kind: watchInternet}, Cond: Condition{Kind: condJitter, Limit: limitJitter, For: time.Minute}}},
		{"low | any target | jitter over high for 2m", Rule{Severity: sevLow, Watch: Watch{Kind: watchAnyTarget}, Cond: Condition{Kind: condJitter, Limit: limitJitter, For: 2 * time.Minute}}},
		{"off | internet | loss over 2.5% for 1m", Rule{Severity: sevOff, Watch: Watch{Kind: watchInternet}, Cond: Condition{Kind: condLoss, Value: 2.5, For: time.Minute}}},
		{"critical | ipv6 | down for 1h30m | alert=never", Rule{Severity: sevCritical, Watch: Watch{Kind: watchIPv6}, Cond: Condition{Kind: condDown, For: 90 * time.Minute}, Alert: "never"}},
		{"medium | public_ip | changes", Rule{Severity: sevMedium, Watch: Watch{Kind: watchPublicIP}, Cond: Condition{Kind: condChanges}}},
		{"low | system | Disk below disk_min_free", Rule{Severity: sevLow, Watch: Watch{Kind: watchSystem}, Cond: Condition{Kind: condDisk}}},
	}
	for _, c := range cases {
		r, err := parseRule("EVENT_X", c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		r.Key, r.Title, r.Watch.IP = "", "", nil
		if !reflect.DeepEqual(r, c.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", c.in, r, c.want)
		}
	}
	bad := map[string]string{
		"medium | any target":                              "severity | watch | condition",
		"urgent | any target | 1 lost":                     "severity",
		"low | the moon | 1 lost":                          "can't watch",
		"low | target example.com | 1 lost":                "IP address",
		"low | hop 0 | 1 lost":                             "hop number",
		"low | any target | 4 lost":                        "in a row",
		"low | any target | some lost":                     "don't understand",
		"low | router | changes":                           "doesn't apply",
		"low | dns | 3 lost in a row":                      "doesn't apply",
		"low | internet | jitter over LATENCY_HIGH for 1m": "only latency",
		"low | internet | latency over JITTER_HIGH for 1m": "only jitter",
		"low | any target | 1 reply over JITTER_HIGH":      "JITTER_HIGH is for jitter",
		"low | internet | loss over 120% for 1m":           "under 100%",
		"low | internet | down for 5":                      "30s",
		"low | internet | down for 9d":                     "7d",
		"low | any target | 1 lost | alert=sometimes":      "always or never",
		"low | any target | 1 lost | loud":                 "name=value",
		"low | any target | 1 lost | colour=red":           "unknown option",
	}
	for in, want := range bad {
		if _, err := parseRule("EVENT_X", in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v should mention %q", in, err, want)
		}
	}
}

func TestRuleTitle(t *testing.T) {
	for key, want := range map[string]string{
		"EVENT_CONSECUTIVE_LOSS": "Consecutive loss", "EVENT_IPV6_DOWN": "IPv6 down",
		"EVENT_DNS_SERVER_FAILING": "DNS server failing", "EVENT_PUBLIC_IP_CHANGED": "Public IP changed",
		"EVENT_WIFI__FLAKY": "Wi-Fi flaky",
	} {
		if got := ruleTitle(key); got != want {
			t.Errorf("ruleTitle(%s) = %q, want %q", key, got, want)
		}
	}
}

// The config files: rules come from events.conf, custom rules and removed
// keys are handled, and the monitor's interim settings follow the rules.
func TestConfigSetAndRules(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DT_LOG_DIR", dir)
	main := filepath.Join(dir, fileCore)
	os.WriteFile(main, []byte("HOP_COUNT=\"2\"\nDROP_AFTER=\"5\"\nPING_EVERY=\"1.5\"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, fileEvents), []byte(
		"EVENT_DROPOUT=\"high | all targets | 5 lost in a row\"\n"+
			"EVENT_MY_ROUTER=\"low | router | 2 lost within 1m\"\n"+
			"WEBHOOK_SEVERITY=\"medium\"\n"+
			"EVENT_HEAVY_PACKET_LOSS=\"off | internet | loss over 10% for 5m\"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, fileReport), []byte("ISP_NAME=\"Example Broadband\"\n"), 0o644)
	c, warn, err := LoadConfig(main)
	if err != nil {
		t.Fatal(err)
	}
	if len(warn) != 1 || !strings.Contains(warn[0], "DROP_AFTER was removed") || !strings.Contains(warn[0], "EVENT_DROPOUT") {
		t.Errorf("warnings = %v", warn)
	}
	if c.PingEvery != 1500*time.Millisecond || c.PingTimeout != 2*time.Second || c.HopCount != 2 || c.Service.ISP != "Example Broadband" {
		t.Errorf("ping %v timeout %v hops %d service %+v", c.PingEvery, c.PingTimeout, c.HopCount, c.Service)
	}
	if len(c.Files) != 3 {
		t.Errorf("files = %v", c.Files)
	}
	if len(c.Rules) != len(defaultRuleDefs)+1 || c.Rules[len(c.Rules)-1].Key != "EVENT_MY_ROUTER" || c.Rules[len(c.Rules)-1].Title != "My router" {
		t.Errorf("rules: %d, last %+v", len(c.Rules), c.Rules[len(c.Rules)-1])
	}
	if _, on := c.Rule("EVENT_HEAVY_PACKET_LOSS"); on {
		t.Error("a rule set to off counts as on")
	}
	// Interim: the dropout count comes from the rule, degraded loss is off
	// with its rule, and webhook kinds follow WEBHOOK_SEVERITY.
	if c.DropAfter != 5 || c.DegLoss != 0 || c.DegJitter != 30 || c.DegLatency != fallbackLatencyHigh {
		t.Errorf("interim: drop %d loss %v jitter %v latency %v", c.DropAfter, c.DegLoss, c.DegJitter, c.DegLatency)
	}

	// The dropout rule can't be turned off.
	t.Setenv("DT_EVENT_DROPOUT", "off | all targets | 3 lost in a row")
	if _, _, err := LoadConfig(main); err == nil || !strings.Contains(err.Error(), "EVENT_DROPOUT") {
		t.Errorf("turning off EVENT_DROPOUT should be an error: %v", err)
	}
	t.Setenv("DT_EVENT_DROPOUT", "high | router | 3 lost in a row")
	if _, _, err := LoadConfig(main); err == nil || !strings.Contains(err.Error(), "all targets") {
		t.Errorf("EVENT_DROPOUT must watch all targets: %v", err)
	}
	t.Setenv("DT_EVENT_DROPOUT", "high | all targets | 3 lost in a row")
	t.Setenv("DT_PING_TIMEOUT", "3")
	if _, _, err := LoadConfig(main); err != nil {
		t.Errorf("a timeout longer than the interval is allowed (rounds overlap): %v", err)
	}
	t.Setenv("DT_PING_TIMEOUT", "11")
	if _, _, err := LoadConfig(main); err == nil || !strings.Contains(err.Error(), "PING_TIMEOUT") {
		t.Errorf("a timeout over 10 s should be an error: %v", err)
	}
	t.Setenv("DT_PING_TIMEOUT", "1")
	t.Setenv("DT_LATENCY_HIGH", "200")
	t.Setenv("DT_LATENCY_SEVERE", "100")
	if _, _, err := LoadConfig(main); err == nil || !strings.Contains(err.Error(), "LATENCY_SEVERE") {
		t.Errorf("severe below high should be an error: %v", err)
	}
}

// Saving puts each key in its own file, changes keys where they already are,
// creates files only when needed, removes custom rules set to "", and writes
// nothing at all if the result has problems.
func TestSaveConfigSet(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DT_LOG_DIR", dir)
	main := filepath.Join(dir, "conf", fileCore)
	if err := saveConfigSet(main, map[string]string{"KEEP_DAYS": "30", "WEBHOOK_SEVERITY": "medium", "EVENT_MINE": "low | router | 1 lost"}, true); err != nil {
		t.Fatal(err)
	}
	read := func(f string) string { b, _ := os.ReadFile(filepath.Join(dir, "conf", f)); return string(b) }
	if !strings.Contains(read(fileCore), "KEEP_DAYS=\"30\"") || strings.Contains(read(fileCore), "WEBHOOK") {
		t.Errorf("droptrace.conf:\n%s", read(fileCore))
	}
	ev := read(fileEvents)
	if !strings.Contains(ev, "WEBHOOK_SEVERITY=\"medium\"") || !strings.Contains(ev, "EVENT_MINE=\"low | router | 1 lost\"") || !strings.Contains(ev, "EVENT_DROPOUT=") {
		t.Errorf("events.conf:\n%s", ev)
	}
	if !strings.Contains(read(fileReport), "ISP_NAME=\"\"") {
		t.Errorf("report.conf:\n%s", read(fileReport))
	}
	c, warn, err := LoadConfig(main)
	if err != nil || len(warn) > 0 || c.KeepDays != 30 || c.WebhookSeverity != sevMedium {
		t.Fatalf("reload: %v %v", err, warn)
	}

	// A key in the "wrong" file is changed where it is.
	os.WriteFile(main, []byte(read(fileCore)+"NOTIFY_SEVERITY=\"low\"\n"), 0o644)
	if err := applySettings(main, map[string]string{"NOTIFY_SEVERITY": "high", "EVENT_MINE": ""}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := LoadConfig(main); !strings.Contains(read(fileCore), "NOTIFY_SEVERITY=\"high\"") || c.NotifySeverity != sevHigh {
		t.Error("NOTIFY_SEVERITY should have been changed in droptrace.conf too, where it also was")
	}
	if strings.Contains(read(fileEvents), "EVENT_MINE") {
		t.Error("a custom rule set to empty should be removed")
	}

	// Problems: nothing is written.
	before := read(fileEvents)
	err = applySettings(main, map[string]string{"WEBHOOK_SEVERITY": "loud"})
	if err == nil || !strings.Contains(err.Error(), "WEBHOOK_SEVERITY") || read(fileEvents) != before {
		t.Errorf("a bad value should be refused and change nothing: %v", err)
	}

	// Without create, a change to a missing file creates just that file.
	dir2 := t.TempDir()
	main2 := filepath.Join(dir2, fileCore)
	if err := applySettings(main2, map[string]string{"ISP_NAME": "Example"}); err != nil {
		t.Fatal(err)
	}
	if fileExists(main2) || fileExists(filepath.Join(dir2, fileEvents)) || !fileExists(filepath.Join(dir2, fileReport)) {
		t.Error("only report.conf should have been created")
	}
}

// Default rules can be turned off but not removed; a built-in key set to ""
// stays in the file (and is then an error), only custom ones go.
func TestRemovable(t *testing.T) {
	if !removable("EVENT_MINE", " ") || removable("EVENT_DROPOUT", "") || removable("HOP_COUNT", "") || removable("EVENT_MINE", "x") {
		t.Error("removable is wrong")
	}
}

func TestRuleSentences(t *testing.T) {
	for in, want := range map[string]string{
		"medium | any target | 4 lost in a row":                           "Medium when any internet target loses 4 pings in a row.",
		"low | any target | 1 reply over LATENCY_HIGH":                    "Low when any internet target has 1 reply slower than the high latency limit.",
		"critical | internet | 3 dropouts within 1h | alert=always":       "Critical when the internet as a whole drops out 3 times within 1h. Always alerts.",
		"off | hop 2 | loss over 5% for 10m":                              "Off. When on: hop 2 loses more than 5% of pings for 10m.",
		"high | target 1.1.1.1 | latency over 200ms for 2m | cooldown=1h": "High when target 1.1.1.1 averages slower than 200 ms for 2m. Shown again after 1h.",
	} {
		r, err := parseRule("EVENT_X", in)
		if err != nil || r.sentence() != want {
			t.Errorf("%q:\n got %q (%v)\nwant %q", in, r.sentence(), err, want)
		}
	}
	if i := ruleInfo("EVENT_DROPOUT", "off | all targets | 3 lost in a row"); i.Error == "" {
		t.Error("the dropout rule can't be off")
	}
	if i := ruleInfo("EVENT_X", "low | hop 3 | 2 replies over LATENCY_SEVERE within 30s"); i.Watch != "hop" || i.Hop != 3 || i.Count != 2 || i.Window != "30s" || i.Limit != limitSevere || i.Canonical == "" {
		t.Errorf("%+v", i)
	}
}
