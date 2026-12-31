// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// Every line made in raw.go reads back as what it was made from.
func TestRawLinesReadBack(t *testing.T) {
	at := time.Date(2026, 12, 8, 21, 22, 41, 0, time.FixedZone("AEDT", 11*3600))
	entry := func(text string) RawEntry {
		t.Helper()
		e, ok := ParseRawLine(strings.TrimSuffix(logLine(at, text), "\n"))
		if !ok || !e.T.Equal(at) {
			t.Fatalf("%q doesn't read back as a line", text)
		}
		return e
	}

	pings := []Reply{{IP: "8.8.8.8", RTT: 12.4}, {IP: "1.1.1.1", RTT: 9.8}, {IP: "9.9.9.9", Fail: NoReply}, {IP: "2606:4700:4700::1111", Fail: NotSent},
		{Probe: "router", IP: "192.168.1.1", RTT: 0.5}, {Probe: "lan", IP: "192.168.1.2", RTT: 0.9}, {Probe: "lan", IP: "10.1.1.1", Fail: NoReply}, {Probe: "hop2", IP: "100.66.12.1", RTT: 108.2}, {Probe: "hop3", IP: "203.0.113.1", Fail: Unreachable}, {Probe: "hop4", IP: "203.0.113.9", Fail: Expired}}
	line := PingLine(pings)
	if line != "PING 8.8.8.8 12.4 | 1.1.1.1 9.8 | 9.9.9.9 * | 2606:4700:4700::1111 !notsent | router 192.168.1.1 0.5 | lan 192.168.1.2 0.9 | lan 10.1.1.1 * | hop2 100.66.12.1 108.2 | hop3 203.0.113.1 !unreachable | hop4 203.0.113.9 !expired" {
		t.Errorf("PING line: %s", line)
	}
	e := entry(line)
	if got, err := ParsePing(e.Text); e.Kind != "PING" || err != nil || !reflect.DeepEqual(got, pings) {
		t.Errorf("PING reads back as %s %+v (%v)", e.Kind, got, err)
	}

	checks := []Check{{Label: "google.com via system", OK: true, Ms: 14.2}, {Label: "google.com via 1.1.1.1", Err: "timed out"}, {Label: "cloudflare.com via 8.8.8.8", OK: true, Ms: 0}}
	for _, kind := range []string{"DNS", "TCP", "TCP " + DuringDropout} {
		e := entry(ChecksLine(kind, checks))
		text, dropout := CutDropout(e.Text)
		if got, err := ParseChecks(text); e.Kind != strings.Fields(kind)[0] || dropout != strings.HasSuffix(kind, DuringDropout) || err != nil || !reflect.DeepEqual(got, checks) {
			t.Errorf("%s reads back as %s %v %+v (%v)", kind, e.Kind, dropout, got, err)
		}
	}

	tlsChecks := []TLSCheck{{Label: "1.1.1.1:443", Connected: true, ConnectMs: 9.8, OK: true, Ms: 24.1},
		{Label: "dns.google:443", Connected: true, ConnectMs: 10.2, Err: "certificate not trusted"},
		{Label: "8.8.8.8:443", Err: "connection refused"}, {Label: "[2001:db8::1]:443", Connected: true, ConnectMs: 0, Err: "timed out"}}
	line = TLSLine(tlsChecks)
	if line != "TLS 1.1.1.1:443 connect 9.8, handshake 24.1 | dns.google:443 connect 10.2, handshake failed (certificate not trusted) | 8.8.8.8:443 failed (connection refused) | [2001:db8::1]:443 connect 0.0, handshake failed (timed out)" {
		t.Errorf("TLS line: %s", line)
	}
	if e := entry(line); e.Kind != "TLS" {
		t.Errorf("TLS reads back as kind %q", e.Kind)
	} else if got, err := ParseTLS(e.Text); err != nil || !reflect.DeepEqual(got, tlsChecks) {
		t.Errorf("TLS reads back as %+v (%v)", got, err)
	}

	for want, r := range map[string]netprobe.MTUResult{
		"MTU to 1.1.1.1: 1500 bytes got through (the most tried)":                                         {Dst: "1.1.1.1", Largest: 1500},
		"MTU to 1.1.1.1: 1492 bytes got through; 1493 refused by 100.66.12.1 (next-hop MTU 1492)":         {Dst: "1.1.1.1", Largest: 1492, Next: 1493, By: "100.66.12.1", NextHop: 1492},
		"MTU to 1.1.1.1: 1492 bytes got through; 1493 refused by 100.66.12.1":                             {Dst: "1.1.1.1", Largest: 1492, Next: 1493, By: "100.66.12.1"},
		"MTU to 1.1.1.1: 1400 bytes got through; 1401 refused by this computer (too big for its adapter)": {Dst: "1.1.1.1", Largest: 1400, Next: 1401, By: netprobe.MTUHere},
		"MTU to 1.1.1.1: 1400 bytes got through; 1401 got no reply":                                       {Dst: "1.1.1.1", Largest: 1400, Next: 1401},
		"MTU to 1.1.1.1: failed (no reply at 576 bytes)":                                                  {Dst: "1.1.1.1", Err: "no reply at 576 bytes"},
	} {
		if got := MTULine(r); got != want {
			t.Errorf("MTU line: %s, want %s", got, want)
		}
		e := entry(want)
		if got, err := ParseMTU(e.Text); e.Kind != "MTU" || err != nil || got != r {
			t.Errorf("%q reads back as %s %+v (%v)", want, e.Kind, got, err)
		}
	}

	hops := []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2}, {TTL: 3, IP: "100.64.0.1", RTTms: 8.2}, {TTL: 4, IP: "8.8.8.8", RTTms: 111.9, Reached: true}}
	for _, hs := range [][]netprobe.Hop{hops, {{TTL: 1, IP: "192.168.1.1", RTTms: 0.5}, {TTL: 2, IP: "10.0.0.1", RTTms: 105.6, Unreach: true}}, {{TTL: 1}, {TTL: 2}}, nil} {
		text, _ := TraceLine("public IP", "8.8.8.8", 20, hs)
		var e RawEntry
		ReadRaw(strings.NewReader(logLine(at, text)), func(r RawEntry) bool { e = r; return true })
		tr, err := ParseTrace(e)
		if e.Kind != "TRACEROUTE" || err != nil || tr.Reason != "public IP" || tr.Dst != "8.8.8.8" || tr.MaxHops != 20 || !reflect.DeepEqual(tr.Hops, hs) {
			t.Errorf("TRACEROUTE reads back as %+v (%v):\n%s", tr, err, text)
		}
	}

	h, err := ParseHeader(entry(HeaderLine(at)).Text)
	if err != nil || h.Format != config.LogFormat || h.Version == "" || h.Edition == "" || !strings.Contains(h.Zone, "AEDT") {
		t.Errorf("DROPTRACE reads back as %+v (%v)", h, err)
	}
	if v, ed, f, err := ParseStart(entry(StartLine()).Text); err != nil || v == "" || ed == "" || f != config.LogFormat {
		t.Errorf("START reads back as %q %q %d (%v)", v, ed, f, err)
	}

	cfg := &config.Config{Targets: []config.Target{{IP: []byte{8, 8, 8, 8}, Label: "Google; the | big one"}, {IP: []byte{1, 1, 1, 1}, Label: "Cloud, flare"}},
		PingEvery: 500 * time.Millisecond, PingTimeout: 2 * time.Second, Gateway: "auto", HopCount: 6, HopAuto: true, TraceEvery: 300 * time.Second, TraceMaxHops: 20, DropAfter: 1}
	e = entry(SettingsLine(cfg, false))
	s := ParseSettings(e.Text)
	if e.Kind != "SETTINGS" || !reflect.DeepEqual(s.Targets, []string{"8.8.8.8 (Google, the / big one)", "1.1.1.1 (Cloud, flare)"}) || s.IPv6 != "off" ||
		s.PingEvery != 0.5 || s.PingTimeout != 2 || s.TraceEvery != 300 || s.TraceMaxHops != 20 || s.DropAfter != 1 || s.Hops != "auto" || s.DNS != "off" || s.Interface != "any" {
		t.Errorf("SETTINGS reads back as %+v:\n%s", s, e.Text)
	}
	if s.TLS != "off" || s.MTU != "off" {
		t.Errorf("SETTINGS without TLS checks or the path MTU test: %q %q", s.TLS, s.MTU)
	}
	cfg2 := *cfg
	cfg2.TLSEvery, cfg2.TLSChecks, cfg2.MTUEvery = 30*time.Second, []string{"1.1.1.1:443", "dns.google:443"}, time.Hour
	if s := ParseSettings(entry(SettingsLine(&cfg2, false)).Text); s.TLS != "every 30s: 1.1.1.1:443, dns.google:443" || s.MTU != "every 3600s to 8.8.8.8" {
		t.Errorf("SETTINGS with TLS checks and the path MTU test: %q %q", s.TLS, s.MTU)
	}
	if s.Lan != nil || !strings.Contains(e.Text, "; LAN off;") {
		t.Errorf("SETTINGS without LAN_ADDRESSES: %+v:\n%s", s.Lan, e.Text)
	}
	// A SETTINGS line from before LAN_ADDRESSES (#91) still reads: newer
	// versions read older logs.
	old := ParseSettings("targets 8.8.8.8 (Google); IPv6 off; ping every 1s, timeout 2s; router auto; hops auto; traceroute every 300s, 20 hops max; DNS off; TCP off; public IP off; interface any; dropout after 2 rounds")
	if old.Lan != nil || old.Router != "auto" || old.Hops != "auto" || old.DropAfter != 2 || len(old.Targets) != 1 {
		t.Errorf("a SETTINGS line from before LAN_ADDRESSES reads as %+v", old)
	}
	cfg.LanAddrs = []config.Target{{IP: []byte{192, 168, 1, 2}, Label: "modem"}, {IP: []byte{10, 1, 1, 1}}}
	if s := ParseSettings(entry(SettingsLine(cfg, false)).Text); !reflect.DeepEqual(s.Lan, []string{"192.168.1.2 (modem)", "10.1.1.1"}) || s.Router != "auto" || s.Hops != "auto" {
		t.Errorf("SETTINGS with LAN_ADDRESSES reads back as %+v", s)
	}

	for text, kind := range map[string]string{
		DropoutLine(2, at, []string{"traceroute to 8.8.8.8", "TCP checks every 2s"}):                          "DROPOUT DETECTED",
		RestoredLine([]string{"8.8.8.8"}, []string{"traceroute to 8.8.8.8"}, []string{"TCP checks every 2s"}): "CONNECTION RESTORED",
		StopLine(90 * time.Second): "STOP", PublicIPLine("203.0.113.7", ""): "PUBLIC IP", RouterLine("192.168.1.1", ""): "ROUTER",
		ClockLine(false, "no time server"): "CLOCK", SleepLine(): "SLEEP", ResumeLine(time.Hour): "RESUME", AdapterLine("Ethernet", false, "cable unplugged"): "ADAPTER",
		WifiLine("Wi-Fi", true): "WIFI", WifiSignalLine("Wi-Fi", 78): "WIFI", SpeedTestLine(&SpeedResult{Mode: "quick", DownMbps: 95.2}): "SPEEDTEST",
		TrafficLine(Traffic{Adapter: "eth0"}): "TRAFFIC", AddressLine(Address{Adapter: "eth0"}): "ADDRESS",
		AdapterHealthLine(AdapterHealth{Adapter: "eth0", What: "dropped", Drops: 1}): "ADAPTER",
	} {
		if e := entry(text); e.Kind != kind {
			t.Errorf("%q reads back as kind %q", text, e.Kind)
		}
	}
	if ip, why, err := ParsePublicIP(entry(PublicIPLine("203.0.113.7", "")).Text); ip != "203.0.113.7" || why != "" || err != nil {
		t.Errorf("PUBLIC IP reads back as %q %q %v", ip, why, err)
	}
	if ip, why, err := ParsePublicIP(entry(PublicIPLine("", "timed out (no answer)")).Text); ip != "" || why != "timed out (no answer)" || err != nil {
		t.Errorf("PUBLIC IP failed reads back as %q %q %v", ip, why, err)
	}
	for _, was := range []string{"", "10.0.0.138"} {
		if ip, w, err := ParseRouter(entry(RouterLine("192.168.1.1", was)).Text); ip != "192.168.1.1" || w != was || err != nil {
			t.Errorf("ROUTER reads back as %q %q %v", ip, w, err)
		}
	}
	for _, c := range []struct {
		ok  bool
		why string
	}{{true, ""}, {false, "no time server (NTP off)"}} {
		if ok, why, err := ParseClock(entry(ClockLine(c.ok, c.why)).Text); ok != c.ok || why != c.why || err != nil {
			t.Errorf("CLOCK reads back as %v %q %v", ok, why, err)
		}
	}
	for _, c := range []struct {
		name   string
		up     bool
		detail string
	}{{"Ethernet 2", false, "cable unplugged"}, {"Ethernet 2", false, ""}, {"Ethernet 2", true, ""}} {
		if name, up, detail, err := ParseAdapter(entry(AdapterLine(c.name, c.up, c.detail)).Text); name != c.name || up != c.up || detail != c.detail || err != nil {
			t.Errorf("ADAPTER reads back as %q %v %q %v", name, up, detail, err)
		}
	}
	for _, tr := range []Traffic{{Adapter: "Ethernet 2", In: 1.2, Out: 18.4, PeakIn: 3.1, PeakOut: 41}, {Adapter: "eth0"}} {
		if got, err := ParseTraffic(entry(TrafficLine(tr)).Text); got != tr || err != nil {
			t.Errorf("TRAFFIC reads back as %+v %v", got, err)
		}
	}
	for _, h := range []AdapterHealth{
		{Adapter: "eth0", What: "link", Mbps: 1000, Duplex: "full"},
		{Adapter: "eth0", What: "link", Mbps: 100, Duplex: "half", WasMbps: 1000, WasDuplex: "full"},
		{Adapter: "Ethernet 2", What: "link", Mbps: 2500, WasMbps: 1000},
		{Adapter: "eth0", What: "errors", Secs: 60, Receive: 12, CRC: 3, Send: 0},
		{Adapter: "Ethernet 2", What: "errors", Secs: 61, Receive: 0, CRC: -1, Send: 4},
		{Adapter: "eth0", What: "dropped", Drops: 1},
		{Adapter: "eth0", What: "dropped", Drops: 3},
	} {
		text := entry(AdapterHealthLine(h)).Text
		if got, err := ParseAdapterHealth(text); got != h || err != nil {
			t.Errorf("%q reads back as %+v %v", text, got, err)
		}
		if _, _, _, err := ParseAdapter(text); err == nil {
			t.Errorf("%q reads as an adapter going up or down", text)
		}
	}
	for _, c := range []Address{
		{Adapter: "eth0", Now: []string{"192.168.1.40/24"}},
		{Adapter: "Ethernet 2", Now: []string{"192.168.1.40/24", "10.0.0.2/8"}, Was: []string{"192.168.1.23/24"}, Changed: true},
		{Adapter: "eth0", Changed: true, Was: []string{"192.168.1.40/24"}},
		{Adapter: "eth0", IPv6: true, Now: []string{"2001:db8:1:5600::/64"}, Was: []string{"2001:db8:1:7a00::/64"}, Changed: true},
		{Adapter: "eth0", IPv6: true, Now: []string{"2001:db8:1:5600::/64"}, Changed: true},
	} {
		text := entry(AddressLine(c)).Text
		if got, err := ParseAddress(text); !reflect.DeepEqual(got, c) || err != nil {
			t.Errorf("%q reads back as %+v %v", text, got, err)
		}
	}
	for _, bad := range []string{"eth0 IPv4 2001:db8::/64", "eth0 IPv6 prefix 192.168.1.2/24", "eth0 IPv4 192.168.1.2"} {
		if _, err := ParseAddress(bad); err == nil {
			t.Errorf("ADDRESS %q reads", bad)
		}
	}
	for text, want := range map[string]struct {
		conn bool
		q    int
	}{WifiLine("Wi-Fi 2", true): {true, 0}, WifiLine("Wi-Fi 2", false): {false, 0}, WifiSignalLine("Wi-Fi 2", 78): {true, 78}} {
		if name, conn, q, err := ParseWifi(entry(text).Text); name != "Wi-Fi 2" || conn != want.conn || q != want.q || err != nil {
			t.Errorf("%s reads back as %q %v %d %v", text, name, conn, q, err)
		}
	}
	for _, r := range []*SpeedResult{
		{Mode: "full", DownMbps: 95.2, UpMbps: 38.1, DownCapped: true, IdleMs: 9.5, DownLoadMs: 30.1, UpLoadMs: 51.0, DownMB: 120.4, UpMB: 40.2, Secs: 23, Connection: "Wi-Fi (Wi-Fi 2)", Provider: "Cloudflare", Server: "SYD"},
		// Loaded latency not measured (#75): "?" in the line, 0 read back.
		{Mode: "quick", DownMbps: 940.1, UpMbps: 930.5, IdleMs: 0.4, DownMB: 30, UpMB: 20, Secs: 4, Provider: "LibreSpeed", Server: "speed.example.com"},
		{Mode: "quick", DownMbps: 12, UpMbps: 1.5, UpCapped: true, Provider: "Cloudflare"},
		{Mode: "quick", DownMbps: 12, UpMbps: 1.5},
		// Ookla's (#54): jitter, packet loss and the result's page too.
		{Mode: "standard", DownMbps: 805.5, UpMbps: 61.4, IdleMs: 12, DownLoadMs: 13.1, UpLoadMs: 7.8, DownMB: 1075.9, UpMB: 28.6, JitterMs: 1.3, LossPct: pct(0),
			Connection: "wired", Provider: "Ookla", Server: "Servers Australia, Sydney (39108)", ResultURL: "https://www.speedtest.net/result/c/00000000-0000-4000-8000-000000000001"},
		{Mode: "standard", DownMbps: 48.2, UpMbps: 17.9, JitterMs: 4.2, LossPct: pct(0.4), Provider: "Ookla", Server: "Example ISP, Hobart (1234)"},
		{Mode: "standard", DownMbps: 48.2, UpMbps: 17.9, JitterMs: 4.2, Provider: "Ookla", Server: "Example ISP (1234)"},                // loss not available
		{Mode: "quick", Scheduled: "19:30", DownMbps: 95.2, UpMbps: 38.1, IdleMs: 9.5, Secs: 21, Provider: "Cloudflare", Server: "SYD"}, // #162
	} {
		if got, err := ParseSpeedTest(entry(SpeedTestLine(r)).Text); err != nil || !reflect.DeepEqual(got, r) {
			t.Errorf("SPEEDTEST reads back as %+v (%v)", got, err)
		}
	}
	for _, m := range []SpeedMissed{{Scheduled: "19:30", Why: "the internet connection was down"}, {Scheduled: "07:30", Started: true, Why: "it broke off"}} {
		if got, err := ParseSpeedMissed(entry(SpeedMissedLine(m)).Text); err != nil || got != m {
			t.Errorf("SPEEDTEST scheduled reads back as %+v (%v)", got, err)
		}
		if r, err := ParseSpeedTest(entry(SpeedMissedLine(m)).Text); err == nil {
			t.Errorf("a missed test read as a result: %+v", r)
		}
	}
	if s := SpeedTestLine(&SpeedResult{Mode: "quick", IdleMs: 0.4, Secs: 4}); !strings.Contains(s, "latency 0.4 ms idle, ? ms downloading, ? ms uploading") || !strings.Contains(s, "; took 4s") {
		t.Errorf("SPEEDTEST line with no loaded latency: %s", s)
	}
	// The line names the provider and its server (docs/log-format.md).
	if s := SpeedTestLine(&SpeedResult{Mode: "full", Provider: "Cloudflare", Server: "SYD"}); !strings.HasSuffix(s, "; server Cloudflare SYD") {
		t.Errorf("SPEEDTEST line: %s", s)
	}
	if ran, err := ParseStop(entry(StopLine(3*time.Hour + 5*time.Minute)).Text); ran != "3h 5m" || err != nil {
		t.Errorf("STOP reads back as %q %v", ran, err)
	}
	if !DropoutStarted(entry(DropoutLine(2, at, []string{"traceroute to 8.8.8.8", "TCP checks every 2s"})).Text) || DropoutStarted(entry(DropoutLine(2, at, []string{"TCP checks every 2s"})).Text) {
		t.Error("DropoutStarted misreads what was started")
	}
	if got := DropoutLine(2, at, []string{"traceroute to 8.8.8.8", "TCP checks every 2s"}); got != "*** DROPOUT DETECTED *** no internet target answered 2 rounds in a row (since 21:22:41); traceroute to 8.8.8.8 and TCP checks every 2s started" {
		t.Errorf("dropout: %s", got)
	}
	if got := RestoredLine([]string{"8.8.8.8", "1.1.1.1", "9.9.9.9"}, []string{"traceroute to 8.8.8.8"}, nil); got != "*** CONNECTION RESTORED *** 8.8.8.8, 1.1.1.1 and 9.9.9.9 answered again; traceroute to 8.8.8.8 started" {
		t.Errorf("restored: %s", got)
	}
}

// What isn't a line of this format is told apart, never misread.
func TestRawLinesRefused(t *testing.T) {
	for _, l := range []string{"", "PING 8.8.8.8 1.0", "[2026-12-08 21:22:41 +1100]PING 8.8.8.8 1.0", "[2026-13-08 21:22:41 +1100] PING 8.8.8.8 1.0"} {
		if _, ok := ParseRawLine(l); ok {
			t.Errorf("%q read as a line", l)
		}
	}
	if e, _ := ParseRawLine("[2026-12-08 21:22:41 +1100] MONITOR STARTED (DropTrace v0.3.0, app, log format 2)"); e.Kind != "" {
		t.Errorf("a format 2 line read as %q", e.Kind)
	}
	for _, l := range []string{"", "1.1.1.1:443", "1.1.1.1:443 12.0", "1.1.1.1:443 connect 9.8", "1.1.1.1:443 connect x, handshake 1.0", "1.1.1.1:443 connect 9.8, handshake 1", "1.1.1.1:443 connect 9.8, handshake failed (x"} {
		if cs, err := ParseTLS(l); err == nil {
			t.Errorf("TLS %q read as %+v", l, cs)
		}
	}
	for _, l := range []string{"", "to 1.1.1.1:", "to 1.1.1.1: 1500 bytes", "to 1.1.1.1: 1492 bytes got through; 1493", "to 1.1.1.1: failed ()", "to 1.1.1.1: 1492 bytes got through; 1493 refused by"} {
		if r, err := ParseMTU(l); err == nil {
			t.Errorf("MTU %q read as %+v", l, r)
		}
	}
	for _, p := range []string{"", "8.8.8.8", "8.8.8.8 12", "8.8.8.8 12.45", "8.8.8.8 -1.0", "nothere 12.0", "hop0 1.2.3.4 1.0", "hop02 1.2.3.4 1.0", "gateway 1.2.3.4 1.0", "8.8.8.8 !lost", "8.8.8.8 1.0 |"} {
		if rs, err := ParsePing(p); err == nil {
			t.Errorf("PING %q read as %+v", p, rs)
		}
	}
	if h, err := ParseHeader("log format 2; something else"); err != nil || h.Format != 2 {
		t.Errorf("another format's header should still give its format: %+v %v", h, err)
	}
}

// The raw log's lines never make the reader panic, and a PING line that
// reads back is written again the same way.
func FuzzRawLine(f *testing.F) {
	for _, s := range []string{
		"[2026-12-08 21:22:41 +1100] PING 8.8.8.8 12.4 | 1.1.1.1 9.8 | 9.9.9.9 * | router 192.168.1.1 0.5 | lan 192.168.1.2 0.8 | hop2 100.66.12.1 8.2 | hop3 203.0.113.1 !unreachable",
		"[2026-12-08 21:22:41 +1100] *** DROPOUT DETECTED *** no internet target answered 2 rounds in a row (since 21:22:41); traceroute to 8.8.8.8 and TCP checks every 2s started",
		"[2026-12-08 21:22:41 +1100] DNS google.com via system 14.2 | google.com via 1.1.1.1 failed (timed out)",
		"[2026-12-08 21:22:41 +1100] TCP (dropout) 1.1.1.1:443 failed (timed out) | 8.8.8.8:443 11.3",
		"[2026-12-08 21:22:41 +1100] TLS 1.1.1.1:443 connect 9.8, handshake 24.1 | dns.google:443 connect 10.2, handshake failed (certificate not trusted) | 8.8.8.8:443 failed (connection refused)",
		"[2026-12-08 21:22:41 +1100] MTU to 1.1.1.1: 1492 bytes got through; 1493 refused by 100.66.12.1 (next-hop MTU 1492)",
		"[2026-12-08 21:22:41 +1100] MTU to 1.1.1.1: 1400 bytes got through; 1401 refused by this computer (too big for its adapter)",
		"[2026-12-08 21:22:41 +1100] MTU to 1.1.1.1: failed (no reply at 576 bytes)",
		"[2026-12-08 21:22:41 +1100] MTU to 1.1.1.1: 100 bytes got through; 001 refused by 0", // no size is written with a 0 in front
		"[2026-12-08 21:22:41 +1100] SETTINGS targets 8.8.8.8 (Google); IPv6 off; ping every 1s, timeout 2s; router auto; LAN off; hops auto; traceroute every 300s, 20 hops max; DNS off; TCP off; TLS every 30s: 1.1.1.1:443; path MTU every 3600s to 8.8.8.8; public IP off; interface any; dropout after 2 rounds",
		"[2026-12-08 21:22:41 +1100] TRACEROUTE (dropout) to 8.8.8.8, 20 hops max: stopped after hop 3 (10.0.0.1)\n     1  192.168.1.1      0.4 ms\n     2  *\n     3  10.0.0.1         150.0 ms  !unreachable",
		"[2026-12-08 21:22:41 +1100] SETTINGS targets 8.8.8.8 (Google), 1.1.1.1 (Cloud, flare); IPv6 off; ping every 1s, timeout 2s; router auto; hops auto; traceroute every 300s, 20 hops max; DNS off; TCP off; public IP off; interface any; dropout after 2 rounds",
		"[2026-12-08 21:22:41 +1100] SETTINGS targets 8.8.8.8 (Google); IPv6 off; ping every 1s, timeout 2s; router auto; LAN 192.168.1.2 (modem), 10.0.0.138; hops auto; traceroute every 300s, 20 hops max; DNS off; TCP off; public IP off; interface any; dropout after 2 rounds",
		"[2026-12-08 21:22:41 +1100] DROPTRACE log format 3; DropTrace v0.4.0-beta (cli); host pc; time zone Australia/Sydney (AEDT)",
		"[2026-12-08 21:22:41 +1100] START DropTrace v0.4.0-beta (cli), log format 3",
		"[2026-12-08 21:22:41 +1100] SPEEDTEST full test: 95.2 Mbps down (capped), 38.1 Mbps up; latency 9.5 ms idle, 30.1 ms downloading, 51.0 ms uploading; used 120.4 MB down, 40.2 MB up; connection wired; server Cloudflare SYD",
		"[2026-12-08 21:22:41 +1100] SPEEDTEST quick test (scheduled 19:30): 95.2 Mbps down, 38.1 Mbps up; latency 9.5 ms idle, 30.1 ms downloading, 51.0 ms uploading; used 30.0 MB down, 20.0 MB up; took 21s; server Cloudflare SYD",
		"[2026-12-08 21:22:41 +1100] SPEEDTEST scheduled 19:30 not run: the internet connection was down",
		"[2026-12-08 21:22:41 +1100] SPEEDTEST scheduled 19:30 not finished: it broke off",
		"[2026-12-08 21:22:41 +1100] SPEEDTEST quick test: 12.0 Mbps down, 1.5 Mbps up (capped); latency 0.0 ms idle, 0.0 ms downloading, 0.0 ms uploading; used 0.0 MB down, 0.0 MB up; server Cloudflare",
		"[2026-12-08 21:22:41 +1100] SPEEDTEST quick test: 940.1 Mbps down, 930.5 Mbps up; latency 0.4 ms idle, ? ms downloading, ? ms uploading; used 30.0 MB down, 20.0 MB up; took 4s; server LibreSpeed speed.example.com",
		"[2026-12-08 21:22:41 +1100] SPEEDTEST standard test: 805.5 Mbps down, 61.4 Mbps up; latency 12.0 ms idle, 13.1 ms downloading, 7.8 ms uploading; used 1075.9 MB down, 28.6 MB up; jitter 1.3 ms; loss 0.0%; connection wired; server Ookla Servers Australia, Sydney (39108); result https://www.speedtest.net/result/c/00000000-0000-4000-8000-000000000001",
		"[2026-12-08 21:22:41 +1100] ADAPTER Ethernet 2 down (cable unplugged)",
		"[2026-12-08 21:22:41 +1100] WIFI Wi-Fi signal 78%",
		"[2026-12-08 21:22:41 +1100] TRAFFIC eth0 in 1.20 out 18.40 Mbps, busiest second in 3.10 out 41.00",
		"[2026-12-08 21:22:41 +1100] ADAPTER eth0 link 100 Mbps half duplex (was 1000 Mbps full duplex)",
		"[2026-12-08 21:22:41 +1100] ADAPTER Ethernet 2 errors in 60s: 12 receive (3 CRC), 0 send",
		"[2026-12-08 21:22:41 +1100] ADAPTER eth0 link dropped 2 times between checks",
		"[2026-12-08 21:22:41 +1100] ADDRESS eth0 IPv4 192.168.1.40/24 (was 192.168.1.23/24)",
		"[2026-12-08 21:22:41 +1100] ADDRESS eth0 IPv6 prefix 2001:db8:1:5600::/64 (was none)",
		"[2026-12-08 21:22:41 +1100] ROUTER 192.168.1.1 (was 10.0.0.138)",
		"[0000-01-01 00:00:00 +0000] ADDRESS   IPv4 0.0.0.0/0", // no adapter name: refused, not written again differently
		"[0000-01-01 00:00:00 +0000] ADAPTER   link dropped 0 time between checks",
		"[0000-01-01 00:00:00 +0000] ADDRESS \v IPv4 0.0.0.0/0", // nor a name that's only another kind of blank
		"[0000-01-01 00:00:00 +0000] ADAPTER \u00a0 link dropped 0 time between checks",
		"[0000-01-01 00:00:00 +0000] MTU to 0: 100 bytes got through; 100 refused by \v",
		"[2026-12-08 21:22:41 +1100] DIAGNOSTICS added entry 3 (from the desktop app)",
		"[2026-12-08 21:22:41 +1100] DIAGNOSTICS deleted entry 12 (from the web page)",
		"[2026-12-08 21:22:41 +1100] DIAGNOSTICS upgraded entry 7 (from the web page)",
		"[2026-12-08 21:22:41 +1100] DIAGNOSTICS edited entry 4 (from the command line); photos sha256 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08, 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		ReadRaw(strings.NewReader(s), func(e RawEntry) bool {
			switch e.Kind {
			case "PING":
				if rs, err := ParsePing(e.Text); err == nil {
					if again, err := ParsePing(strings.TrimPrefix(PingLine(rs), "PING ")); err != nil || !reflect.DeepEqual(again, rs) {
						t.Errorf("PING %q is written again as %q", e.Text, PingLine(rs))
					}
				}
			case "DNS", "TCP":
				text, _ := CutDropout(e.Text)
				ParseChecks(text)
			// A TLS or MTU line that reads back is written again as a line
			// that reads back the same (the writer tidies what it writes).
			case "TLS":
				if cs, err := ParseTLS(e.Text); err == nil {
					line := TLSLine(cs)
					if again, err := ParseTLS(strings.TrimPrefix(line, "TLS ")); err != nil || TLSLine(again) != line {
						t.Errorf("TLS %q is written again as %q", e.Text, line)
					}
				}
			case "MTU":
				if r, err := ParseMTU(e.Text); err == nil {
					line := MTULine(r)
					if again, err := ParseMTU(strings.TrimPrefix(line, "MTU ")); err != nil || MTULine(again) != line {
						t.Errorf("MTU %q is written again as %q", e.Text, line)
					}
				}
			case "TRACEROUTE":
				ParseTrace(e)
			case "SETTINGS":
				ParseSettings(e.Text)
			case "DROPTRACE":
				ParseHeader(e.Text)
			case "START":
				ParseStart(e.Text)
			case "STOP":
				ParseStop(e.Text)
			case "PUBLIC IP":
				ParsePublicIP(e.Text)
			case "ROUTER":
				ParseRouter(e.Text)
			case "CLOCK":
				ParseClock(e.Text)
			case "ADAPTER":
				ParseAdapter(e.Text)
				if h, err := ParseAdapterHealth(e.Text); err == nil {
					if again, err := ParseAdapterHealth(strings.TrimPrefix(AdapterHealthLine(h), "ADAPTER ")); err != nil || again.What != h.What {
						t.Errorf("ADAPTER %q is written again as %q", e.Text, AdapterHealthLine(h))
					}
				}
			case "TRAFFIC":
				ParseTraffic(e.Text)
			case "ADDRESS":
				if a, err := ParseAddress(e.Text); err == nil {
					if again, err := ParseAddress(strings.TrimPrefix(AddressLine(a), "ADDRESS ")); err != nil || again.IPv6 != a.IPv6 || len(again.Now) != len(a.Now) {
						t.Errorf("ADDRESS %q is written again as %q", e.Text, AddressLine(a))
					}
				}
			case "WIFI":
				ParseWifi(e.Text)
			case "SPEEDTEST":
				ParseSpeedTest(e.Text)
				ParseSpeedMissed(e.Text)
			case "DIAGNOSTICS":
				if d, err := ParseDiagnostics(e.Text); err == nil {
					if again := DiagnosticsLine(d); again != "DIAGNOSTICS "+e.Text {
						t.Errorf("DIAGNOSTICS %q is written again as %q", e.Text, again)
					}
				}
			case "DROPOUT DETECTED":
				DropoutStarted(e.Text)
			}
			return true
		})
	})
}

// A Diagnostics change reads back as it was written, and holds no text of
// the entry's own (#100), only its photos' hashes (#106).
func TestDiagnosticsLine(t *testing.T) {
	h1, h2 := strings.Repeat("ab", 32), strings.Repeat("0f", 32)
	for _, d := range []DiagLine{
		{Op: DiagAdded, ID: 1, From: DiagFromApp},
		{Op: DiagEdited, ID: 42, From: DiagFromWeb, Photos: []string{h1}},
		{Op: DiagAdded, ID: 9, From: DiagFromCommand, Photos: []string{h1, h2, h1, h2}},
		{Op: DiagDeleted, ID: 7, From: DiagFromCommand},
	} {
		line := DiagnosticsLine(d)
		e, ok := ParseRawLine("[2026-12-14 10:00:00 +1100] " + line)
		if !ok || e.Kind != "DIAGNOSTICS" {
			t.Fatalf("%q isn't read as a DIAGNOSTICS line: %+v", line, e)
		}
		got, err := ParseDiagnostics(e.Text)
		if err != nil || !reflect.DeepEqual(got, d) {
			t.Errorf("%q read back as %+v %v", line, got, err)
		}
	}
	for _, bad := range []string{"added entry 0 (from the web page)", "added entry 3", "renamed entry 3 (from the web page)", "added entry 3 (from somewhere)", "added entry 3 (from the web page) raining",
		"added entry 3 (from the web page); photos sha256 ", "added entry 3 (from the web page); photos sha256 " + h1[:63],
		"added entry 3 (from the web page); photos sha256 " + strings.Repeat(h1+", ", 4) + h1, "added entry 3 (from the web page); photos sha256 " + strings.ToUpper(h1)} {
		if _, err := ParseDiagnostics(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func pct(v float64) *float64 { return &v }
