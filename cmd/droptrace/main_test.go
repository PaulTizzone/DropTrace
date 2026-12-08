package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseSizeOrPct(t *testing.T) {
	cases := map[string]SizeOrPct{
		"10%": {Pct: 10}, "0": {}, "": {}, "500M": {Bytes: 500 << 20}, "2G": {Bytes: 2 << 30},
		"1.5gb": {Bytes: 3 << 29}, "2GiB": {Bytes: 2 << 30}, "4096": {Bytes: 4096},
	}
	for in, want := range cases {
		got, err := parseSizeOrPct(in)
		if err != nil || got != want {
			t.Errorf("parseSizeOrPct(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"lots", "-5%", "G"} {
		if _, err := parseSizeOrPct(bad); err == nil {
			t.Errorf("parseSizeOrPct(%q) should fail", bad)
		}
	}
}

func TestConfigFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nt.conf")
	os.WriteFile(path, []byte(`# comment
TARGETS="1.1.1.1 Cloudflare, 8.8.8.8"
HOP_COUNT=5   # inline comment
TRACE_EVERY='600'
NOT_A_SETTING="x"
`), 0o644)
	t.Setenv("DT_KEEP_DAYS", "30")
	t.Setenv("DT_LOG_DIR", dir)
	c, warn, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(warn) != 1 || !strings.Contains(warn[0], "NOT_A_SETTING") {
		t.Errorf("warnings = %v", warn)
	}
	if len(c.Targets) != 2 || c.Targets[0].Label != "Cloudflare" || c.Targets[1].Label != "" {
		t.Errorf("targets = %+v", c.Targets)
	}
	if c.HopCount != 5 || c.TraceEvery != 10*time.Minute || c.KeepDays != 30 {
		t.Errorf("got hop %d trace %v keep %d", c.HopCount, c.TraceEvery, c.KeepDays)
	}
	if c.Sources["KEEP_DAYS"] != "environment (DT_KEEP_DAYS)" || c.Sources["TRACE_EVERY"] != "config file" || c.Sources["PING_EVERY"] != "default" {
		t.Errorf("sources wrong: %v", c.Sources)
	}
}

func TestConfigErrors(t *testing.T) {
	t.Setenv("DT_TARGETS", "google.com")
	t.Setenv("DT_DISK_MIN_FREE", "150%")
	t.Setenv("DT_EVENT_MY_RULE", "high | router | sometimes")
	_, _, err := LoadConfig("")
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"TARGETS", "DISK_MIN_FREE", "EVENT_MY_RULE"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestDefaultConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nt.conf")
	t.Setenv("DT_LOG_DIR", dir) // the default C:\ path can't be created away from Windows
	text := defaultConfigText(fileCore, map[string]string{"KEEP_DAYS": "30"})
	text = updateConfigText(text, map[string]string{"HOP_COUNT": "4"})
	os.WriteFile(path, []byte(text), 0o644)
	c, warn, err := LoadConfig(path)
	if err != nil || len(warn) > 0 {
		t.Fatalf("default config doesn't load cleanly: %v %v", err, warn)
	}
	if c.KeepDays != 30 || c.HopCount != 4 {
		t.Errorf("overrides lost: keep %d hops %d", c.KeepDays, c.HopCount)
	}
	if runtime.GOOS == "windows" {
		if !strings.Contains(text, "\r\n") || strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
			t.Error("on Windows the default config should use Windows line endings throughout")
		}
	} else if strings.Contains(text, "\r") {
		t.Error("away from Windows the default config should use Unix line endings")
	}
}

// Notepad can save with a BOM, CRLF line endings, or as UTF-16 ("Unicode").
func TestConfigFileEncodings(t *testing.T) {
	dir := t.TempDir()
	body := "# comment\r\nHOP_COUNT=\"6\"\r\nTARGETS=\"1.1.1.1 Cloudflare\"\r\n"
	utf16le := []byte{0xFF, 0xFE}
	for _, r := range body {
		utf16le = append(utf16le, byte(r), byte(r>>8))
	}
	for name, data := range map[string][]byte{
		"bom":   append([]byte{0xEF, 0xBB, 0xBF}, body...),
		"crlf":  []byte(body),
		"utf16": utf16le,
	} {
		path := filepath.Join(dir, name+".conf")
		os.WriteFile(path, data, 0o644)
		t.Setenv("DT_LOG_DIR", dir)
		c, warn, err := LoadConfig(path)
		if err != nil || len(warn) > 0 {
			t.Errorf("%s: %v %v", name, err, warn)
			continue
		}
		if c.HopCount != 6 || len(c.Targets) != 1 || c.Targets[0].Label != "Cloudflare" {
			t.Errorf("%s: read hop %d targets %+v", name, c.HopCount, c.Targets)
		}
	}
}

// One config file works in every program edition: settings another edition
// uses (the web page, the GUI's update check) load without a warning, and
// LOG_DIR left empty means this system's standard place. The scripts' keys
// (TARGET, TRACE_PROTOCOL) get a note, not an error.
func TestSharedConfigLoadsEverywhere(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dt.conf")
	os.WriteFile(path, []byte("WEB_PORT=\"8080\"\nMETRICS=\"on\"\nTRACE_PROTOCOL=\"icmp\"\nUPDATE_CHECK=\"on\"\nHOP_COUNT=\"2\"\nLOG_DIR=\"\"\nTARGET=\"1.1.1.1\"\n"), 0o644)
	c, warn, err := LoadConfig(path)
	if err != nil || c.HopCount != 2 || c.WebPort != 8080 || !c.Metrics {
		t.Fatalf("err %v hops %d port %d", err, c.HopCount, c.WebPort)
	}
	if c.LogDir != defaultLogDir() {
		t.Errorf("empty LOG_DIR = %q, want %q", c.LogDir, defaultLogDir())
	}
	if len(warn) != 2 || !strings.Contains(strings.Join(warn, " "), "TARGETS") || !strings.Contains(strings.Join(warn, " "), "droptrace-scripts.conf") {
		t.Errorf("warnings = %v", warn)
	}
}

// The Settings page changes only the lines it needs to, keeping comments,
// order, unknown keys and line endings.
func TestUpdateConfigTextKeepsEverythingElse(t *testing.T) {
	in := "# My notes\r\n# about this box\r\nHOP_COUNT=\"3\"   # was 5\r\nCUSTOM_THING=\"keep\"\r\n\r\n  export KEEP_DAYS=90\r\nHOP_COUNT=\"9\"\r\n"
	out := updateConfigText(in, map[string]string{"HOP_COUNT": "4", "KEEP_DAYS": "30", "TRACE_EVERY": "300", "PING_EVERY": "1"})
	want := "# My notes\r\n# about this box\r\nHOP_COUNT=\"4\"\r\nCUSTOM_THING=\"keep\"\r\n\r\n  export KEEP_DAYS=\"30\"\r\n" +
		"# HOP_COUNT=\"9\"   # (replaced by the line above)\r\n"
	if out != want {
		t.Errorf("got:\n%q\nwant:\n%q", out, want)
	}
	vals, _, _ := readConfigFile(writeTemp(t, out))
	if vals["HOP_COUNT"] != "4" || vals["KEEP_DAYS"] != "30" {
		t.Errorf("re-read: %v", vals)
	}
	// LF files stay LF.
	if out := updateConfigText("A=1\nHOP_COUNT=\"1\"\n", map[string]string{"HOP_COUNT": "2"}); out != "A=1\nHOP_COUNT=\"2\"\n" {
		t.Errorf("LF file: %q", out)
	}
}

func writeTemp(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), "c.conf")
	os.WriteFile(p, []byte(s), 0o644)
	return p
}

func TestSettingsChangesAndApply(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nt.conf")
	t.Setenv("DT_LOG_DIR", dir)
	os.WriteFile(path, []byte(updateConfigText(defaultConfigText(fileCore, nil), map[string]string{"LOG_DIR": dir})), 0o644)
	file, _, _ := fileValues(path)
	vals := map[string]string{}
	for k, v := range file {
		vals[k] = v
	}
	vals["HOP_COUNT"] = "5"
	vals["TARGETS"] = "1.1.1.1 Cloudflare"
	ch := settingsChanges(file, vals, false)
	if len(ch) != 2 || ch["HOP_COUNT"] != "5" {
		t.Fatalf("changes = %v", ch)
	}
	if err := applySettings(path, ch); err != nil {
		t.Fatal(err)
	}
	c, _, err := LoadConfig(path)
	if err != nil || c.HopCount != 5 || len(c.Targets) != 1 {
		t.Fatalf("after apply: %v %+v", err, c)
	}
	// Bad values are refused and the file is left alone.
	before, _ := os.ReadFile(path)
	if err := applySettings(path, map[string]string{"HOP_COUNT": "99"}); err == nil {
		t.Error("an invalid HOP_COUNT was saved")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("a refused change still touched the file")
	}
	if e := errorsByKey(fmt.Errorf("HOP_COUNT: too big\nTARGETS: bad")); e["HOP_COUNT"] != "too big" || e["TARGETS"] != "bad" {
		t.Errorf("errorsByKey = %v", e)
	}
}

func TestPathsAndEnv(t *testing.T) {
	for p, want := range map[string]bool{`C:\x`: true, `d:/logs`: true, `\\nas\share`: true, `logs`: false, `C:`: false} {
		if isAbsPath(p) != want {
			t.Errorf("isAbsPath(%q) = %v", p, !want)
		}
	}
	t.Setenv("DT_TEST_DIR", `C:\Data`)
	if got := expandEnv(`%DT_TEST_DIR%\logs\%NOPE%`); got != `C:\Data\logs\%NOPE%` {
		t.Errorf("expandEnv = %q", got)
	}
}

// fakeMonitor builds a monitor with a gateway, two ISP hops and two targets,
// with hand-written ping history, to test the verdicts.
func fakeMonitor(t *testing.T) (*Monitor, *probe, []*probe, []*probe) {
	t.Setenv("DT_LOG_DIR", t.TempDir())
	cfg, _, err := LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	m := &Monitor{cfg: cfg, clockOK: -1, linkDown: map[string]*linkSpan{}}
	m.inet = group{name: "internet", evType: "dropout"}
	m.inet6 = group{name: "IPv6", evType: "ipv6"}
	gw := &probe{key: "g:192.168.1.1", kind: "gateway", ip: net.ParseIP("192.168.1.1")}
	h2 := &probe{key: "h2:100.64.1.1", kind: "hop", ttl: 2, ip: net.ParseIP("100.64.1.1")}
	h3 := &probe{key: "h3:203.0.113.1", kind: "hop", ttl: 3, ip: net.ParseIP("203.0.113.1")}
	t1 := &probe{key: "t:8.8.8.8", kind: "target", ip: net.ParseIP("8.8.8.8")}
	t2 := &probe{key: "t:1.1.1.1", kind: "target", ip: net.ParseIP("1.1.1.1")}
	m.probes = []*probe{gw, h2, h3, t1, t2}
	m.gwIP = gw.ip
	return m, gw, []*probe{h2, h3}, []*probe{t1, t2}
}

func fill(p *probe, from, to int64, ok bool) {
	for s := from; s < to; s++ {
		p.record(s, ok, 5)
	}
}

func TestVerdicts(t *testing.T) {
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	setup := func(gwOK, h2OK, h3OK bool) verdict {
		m, gw, hops, tgts := fakeMonitor(t)
		for _, p := range m.probes {
			fill(p, base, start, true)
		}
		fill(gw, start, end, gwOK)
		fill(hops[0], start, end, h2OK)
		fill(hops[1], start, end, h3OK)
		for _, p := range tgts {
			fill(p, start, end, false)
		}
		return m.verdict(&m.inet, time.Unix(start, 0), time.Unix(end, 0))
	}
	if v := setup(false, false, false); v.Layer != "lan" {
		t.Errorf("router down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(true, false, false); v.Layer != "line" {
		t.Errorf("first ISP hop down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(true, true, false); v.Layer != "isp" || !strings.Contains(v.Text, "hop 3") {
		t.Errorf("hop 3 down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(true, true, true); v.Layer != "isp" {
		t.Errorf("all hops up: got %s (%s)", v.Layer, v.Text)
	}
}

func TestVerdictIgnoresHopsThatNeverAnswer(t *testing.T) {
	m, gw, hops, tgts := fakeMonitor(t)
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	fill(gw, base, end, true)
	fill(hops[0], base, end, false) // an ISP router that ignores pings
	fill(hops[1], base, end, true)
	for _, p := range tgts {
		fill(p, base, start, true)
		fill(p, start, end, false)
	}
	if v := m.verdict(&m.inet, time.Unix(start, 0), time.Unix(end, 0)); v.Layer != "isp" {
		t.Errorf("silent hop should be ignored: got %s (%s)", v.Layer, v.Text)
	}
}

// A Wi-Fi drop during a dropout is a local fault, whatever the router did.
func TestVerdictWifiDrop(t *testing.T) {
	m, gw, _, tgts := fakeMonitor(t)
	m.store, _ = NewStore(m.cfg.LogDir)
	defer m.store.Close()
	m.notify = &Notifier{}
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	fill(gw, base, end, true)
	for _, p := range tgts {
		fill(p, base, start, true)
	}
	m.Link(time.Unix(start+2, 0), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: false, Detail: "HomeNet"})
	m.Link(time.Unix(end-5, 0), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: true, Detail: "HomeNet"})
	if v := m.verdict(&m.inet, time.Unix(start, 0), time.Unix(end, 0)); v.Layer != "lan" || !strings.Contains(v.Text, "Wi-Fi") {
		t.Errorf("got %s (%s)", v.Layer, v.Text)
	}
	if v := m.verdict(&m.inet, time.Unix(end+3600, 0), time.Unix(end+3660, 0)); strings.Contains(v.Text, "Wi-Fi") {
		t.Errorf("an old Wi-Fi drop shouldn't explain a later dropout: %s", v.Text)
	}
}

// After waking from sleep, misses aren't counted until the network is back,
// and the sleep shows as its own gap reason rather than downtime.
func TestSleepIsNotADropout(t *testing.T) {
	m, _, _, tgts := fakeMonitor(t)
	m.store, _ = NewStore(m.cfg.LogDir)
	m.notify = &Notifier{}
	now := time.Now().Truncate(time.Minute).Add(-30 * time.Minute)
	round := func(at time.Time, ok bool) {
		m.mu.Lock()
		m.processRound(at, []pingResult{{tgts[0], ok, 5}, {tgts[1], ok, 5}})
		m.mu.Unlock()
	}
	for i := 0; i < 70; i++ {
		round(now.Add(time.Duration(i)*time.Second), true)
	}
	m.Suspend(now.Add(70 * time.Second))
	wake := now.Add(20 * time.Minute)
	m.Resume(wake)
	for i := 0; i < 20; i++ { // Wi-Fi takes 20 seconds to reconnect
		round(wake.Add(time.Duration(i)*time.Second), false)
	}
	for i := 20; i < 200; i++ {
		round(wake.Add(time.Duration(i)*time.Second), true)
	}
	if m.dropoutsTotal != 0 || m.inet.down {
		t.Fatal("waking up was counted as a dropout")
	}
	m.store.Close()
	rep := buildReport(m.cfg, m.store, now.Add(-time.Minute), wake.Add(5*time.Minute), nil)
	if len(rep.Gaps) != 1 || rep.Gaps[0].Why != "asleep" {
		t.Errorf("gaps = %+v", rep.Gaps)
	}
	// And a frozen process (no sleep notice) gets the same grace.
	m2, _, _, t2 := fakeMonitor(t)
	m2.store, _ = NewStore(m2.cfg.LogDir)
	defer m2.store.Close()
	m2.notify = &Notifier{}
	m2.mu.Lock()
	m2.processRound(now, []pingResult{{t2[0], true, 5}, {t2[1], true, 5}})
	for i := 0; i < 5; i++ {
		m2.processRound(now.Add(time.Duration(300+i)*time.Second), []pingResult{{t2[0], false, 0}, {t2[1], false, 0}})
	}
	m2.mu.Unlock()
	if m2.inet.down {
		t.Error("a pause between rounds was counted as a dropout")
	}
}

func TestStatusFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := StatusSnapshot{Version: "test", Now: time.Now().Unix(), Internet: GroupLive{Down: true, Since: time.Now().Unix() - 30},
		Ongoing: []Rec{{K: "e", Type: "dropout", ID: "d1", Start: time.Now().Unix() - 30}}}
	if err := writeStatus(statusPath(dir), s); err != nil {
		t.Fatal(err)
	}
	got, fresh := readStatus(dir)
	if got == nil || !fresh || !got.Internet.Down {
		t.Fatalf("read back %+v fresh %v", got, fresh)
	}
	if ev := (statusLive{got}).OpenEvents(time.Now()); len(ev) != 1 || ev[0].Dur < 29 {
		t.Errorf("open events = %+v", ev)
	}
	s.Now -= 60
	writeStatus(statusPath(dir), s)
	if _, fresh := readStatus(dir); fresh {
		t.Error("a minute-old status file should count as stale")
	}
	s.Now, s.Stopped = time.Now().Unix(), true
	writeStatus(statusPath(dir), s)
	if _, fresh := readStatus(dir); fresh {
		t.Error("a stopped monitor's status should not count as running")
	}
}

func TestVerdictPingsOnly(t *testing.T) {
	m, _, _, _ := fakeMonitor(t)
	base := int64(1_800_000_000)
	m.tcpHist = []tcpSample{{t: base + 610, ok: true}, {t: base + 612, ok: true}, {t: base + 614, ok: false}}
	v := m.verdict(&m.inet, time.Unix(base+600, 0), time.Unix(base+660, 0))
	if v.Layer != "icmp" {
		t.Errorf("most TCP checks working during the dropout should give icmp, got %s", v.Layer)
	}
	if !strings.Contains(v.Evidence, "TCP 2/3 worked") {
		t.Errorf("evidence = %q", v.Evidence)
	}
	// One success isn't enough, nor is a minority.
	m.tcpHist = []tcpSample{{t: base + 610, ok: true}}
	if v := m.verdict(&m.inet, time.Unix(base+600, 0), time.Unix(base+660, 0)); v.Layer == "icmp" {
		t.Error("a single TCP success shouldn't give icmp")
	}
	m.tcpHist = []tcpSample{{t: base + 610, ok: true}, {t: base + 612, ok: false}, {t: base + 614, ok: false}}
	if v := m.verdict(&m.inet, time.Unix(base+600, 0), time.Unix(base+660, 0)); v.Layer == "icmp" {
		t.Error("TCP mostly failing shouldn't give icmp")
	}
}

// Double NAT: the ISP's modem (a private address past your router) keeps
// answering when the line drops. That's the line, not inside the ISP.
func TestVerdictDoubleNAT(t *testing.T) {
	base := int64(1_800_000_000)
	start, end := base+600, base+660
	setup := func(modemOK, ispOK bool) verdict {
		m, gw, _, tgts := fakeMonitor(t)
		modem := &probe{key: "h2:192.168.0.1", kind: "hop", ttl: 2, ip: net.ParseIP("192.168.0.1")}
		isp := &probe{key: "h3:100.64.1.1", kind: "hop", ttl: 3, ip: net.ParseIP("100.64.1.1")}
		m.probes = []*probe{gw, modem, isp, tgts[0], tgts[1]}
		for _, p := range m.probes {
			fill(p, base, start, true)
		}
		fill(gw, start, end, true)
		fill(modem, start, end, modemOK)
		fill(isp, start, end, ispOK)
		for _, p := range tgts {
			fill(p, start, end, false)
		}
		return m.verdict(&m.inet, time.Unix(start, 0), time.Unix(end, 0))
	}
	if v := setup(true, false); v.Layer != "line" || !strings.Contains(v.Text, "192.168.0.1") {
		t.Errorf("modem up, ISP hop down: got %s (%s)", v.Layer, v.Text)
	}
	if v := setup(false, false); v.Layer != "lan" {
		t.Errorf("modem down: got %s (%s)", v.Layer, v.Text)
	}
	v := setup(true, false)
	if !strings.Contains(v.Evidence, "router 192.168.1.1 60/60") || !strings.Contains(v.Evidence, "hop 3 100.64.1.1 0/60") {
		t.Errorf("evidence = %q", v.Evidence)
	}
}

// HOP_COUNT=auto watches up to the first ISP hop and one more.
func TestHopLimitAuto(t *testing.T) {
	m, _, _, _ := fakeMonitor(t)
	m.cfg.HopAuto, m.cfg.HopCount = true, maxAutoHops
	route := func(ips ...string) []Hop {
		var hs []Hop
		for i, ip := range ips {
			hs = append(hs, Hop{TTL: i + 1, IP: ip})
		}
		return hs
	}
	if n := m.hopLimit(route("192.168.1.1", "100.64.0.1", "203.0.113.1", "203.0.113.2")); n != 3 {
		t.Errorf("single NAT: %d, want 3", n)
	}
	if n := m.hopLimit(route("192.168.1.1", "192.168.0.1", "", "203.0.113.1", "203.0.113.2")); n != 5 {
		t.Errorf("double NAT with a silent hop: %d, want 5", n)
	}
	if n := m.hopLimit(route("192.168.1.1", "10.0.0.1", "10.1.0.1", "10.2.0.1", "10.3.0.1", "10.4.0.1", "8.8.8.8")); n != maxAutoHops {
		t.Errorf("all private: %d, want %d", n, maxAutoHops)
	}
	m.cfg.HopAuto, m.cfg.HopCount = false, 2
	if n := m.hopLimit(route("192.168.1.1", "100.64.0.1", "203.0.113.1")); n != 2 {
		t.Errorf("a set number: %d, want 2", n)
	}
}

// A hop whose address changes (load-balanced routers) keeps its history.
func TestHopKeepsHistoryWhenAddressChanges(t *testing.T) {
	m, _, _, _ := fakeMonitor(t)
	m.probes = nil
	m.cfg.HopAuto, m.cfg.HopCount = false, 3
	t0 := time.Unix(1_800_000_000, 0)
	m.updateHops(t0, []Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "203.0.113.1"}, {TTL: 3, IP: "203.0.113.9"}})
	var h2 *probe
	for _, p := range m.probes {
		if p.kind == "hop" && p.ttl == 2 {
			h2 = p
		}
	}
	fill(h2, t0.Unix()-100, t0.Unix(), true)
	m.updateHops(t0, []Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2, IP: "203.0.113.5"}, {TTL: 3, IP: "203.0.113.9"}})
	if _, n := h2.tally(t0.Unix()-100, t0.Unix()); n != 100 || h2.ip.String() != "203.0.113.5" || h2.key != "h2:203.0.113.5" {
		t.Errorf("after the change: %d samples, ip %s, key %s", n, h2.ip, h2.key)
	}
}

func TestDropoutNeedsAllTargets(t *testing.T) {
	round := func(m *Monitor, at time.Time, r []pingResult) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.processRound(at, r)
	}
	m, _, _, tgts := fakeMonitor(t)
	m.store, _ = NewStore(m.cfg.LogDir)
	m.notify = &Notifier{}
	m.pinger = nil
	now := time.Unix(1_800_000_000, 0)
	// One target failing for 10 seconds: no dropout, but that target goes down.
	for i := 0; i < 10; i++ {
		round(m, now.Add(time.Duration(i)*time.Second), []pingResult{{tgts[0], false, 0}, {tgts[1], true, 5}})
	}
	if m.inet.down || m.dropoutsTotal != 0 {
		t.Fatal("a dropout was declared while one target still answered")
	}
	if !tgts[0].down {
		t.Error("the failing target should be marked down")
	}
	// Both failing: a dropout after DROP_AFTER seconds.
	for i := 10; i < 13; i++ {
		round(m, now.Add(time.Duration(i)*time.Second), []pingResult{{tgts[0], false, 0}, {tgts[1], false, 0}})
	}
	if !m.inet.down {
		t.Fatal("no dropout after every target failed")
	}
	time.Sleep(50 * time.Millisecond) // let the (stubbed) dropout traceroute finish
	round(m, now.Add(13*time.Second), []pingResult{{tgts[0], true, 5}, {tgts[1], true, 5}})
	if m.inet.down || m.dropoutsTotal != 1 {
		t.Fatal("the dropout didn't end")
	}
	m.store.Close()
	mins, evs := m.store.ReadRecs(now.Add(-time.Hour), now.Add(time.Hour), false)
	_ = mins
	found := false
	for _, e := range evs {
		if e.Type == "dropout" && e.Dur == 3 {
			found = true
		}
	}
	if !found {
		t.Errorf("dropout event not stored correctly: %+v", evs)
	}
}

func TestCleanupKeepsToday(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for d := 0; d < 5; d++ {
		day := now.AddDate(0, 0, -d).Format(dayFormat)
		os.WriteFile(filepath.Join(dir, filePrefix+day+".log"), bytes.Repeat([]byte("x"), 1000), 0o644)
		os.WriteFile(filepath.Join(dir, filePrefix+day+".jsonl"), bytes.Repeat([]byte("y"), 1000), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("keep me"), 0o644)
	store, _ := NewStore(dir)
	cfg := &Config{LogDir: dir, KeepDays: 2, MaxLogSize: 2500}
	r := runCleanupPass(cfg, store, now)
	left := store.Days()
	if len(left) != 1 || left[0].Day != now.Format(dayFormat) {
		t.Errorf("expected only today left, got %+v (log: %v)", left, r.Log)
	}
	if _, err := os.Stat(filepath.Join(dir, "unrelated.txt")); err != nil {
		t.Error("cleanup deleted a file that isn't a log")
	}
	// Disk threshold impossible to meet: deletes nothing more and warns.
	cfg = &Config{LogDir: dir, DiskMinFree: SizeOrPct{Pct: 99.99}}
	r = runCleanupPass(cfg, store, now)
	if len(store.Days()) != 1 || r.Warn == "" {
		t.Errorf("today must survive and a warning be given: %+v", r)
	}
}

func TestPDFIsValid(t *testing.T) {
	t.Setenv("DT_LOG_DIR", t.TempDir())
	cfg, _, _ := LoadConfig("")
	store, _ := NewStore(cfg.LogDir)
	now := time.Now()
	store.Data(now, Rec{K: "m", U: now.Unix() / 60 * 60, I: &Stat{Sent: 60, Recv: 59, Avg: 12}})
	store.Data(now, Rec{K: "e", U: now.Unix(), Type: "dropout", ID: "x", Start: now.Unix() - 30, End: now.Unix(), Dur: 30,
		Layer: "line", Verdict: "Test (with brackets) and a \\ backslash → arrow", Hops: []Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2}}})
	store.Close()
	rep := buildReport(cfg, store, now.Add(-time.Hour), now.Add(time.Minute), nil)
	if rep.Totals.Dropouts != 1 {
		t.Fatalf("dropouts = %d", rep.Totals.Dropouts)
	}
	b := renderPDF(rep)
	if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("not a PDF")
	}
	for _, want := range []string{`Test \(with brackets\)`, `a \\ backslash`, `->`} { // the verdict wraps in its column
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("text wasn't escaped properly: no %s", want)
		}
	}
	var zb bytes.Buffer
	if err := writeZip(&zb, cfg, store, rep); err != nil || zb.Len() < 100 {
		t.Errorf("zip failed: %v", err)
	}
	// A dropout with no incident record (older data) still shows as one.
	var cb bytes.Buffer
	if err := writeCSV(&cb, "incidents", rep, store); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(cb.Bytes(), []byte("high,Dropout")) || !bytes.Contains(cb.Bytes(), []byte("Router to ISP")) {
		t.Errorf("incidents.csv:\n%s", cb.String())
	}
}

func TestWebhookFormatDetection(t *testing.T) {
	cases := map[string]string{
		"https://discord.com/api/webhooks/1/abc":        "discord",
		"https://hooks.slack.com/services/x":            "slack",
		"https://ntfy.sh/my-topic":                      "ntfy",
		"http://gotify.lan/message?token=abc":           "gotify",
		"http://homeassistant.local:8123/api/webhook/x": "json",
	}
	for u, want := range cases {
		if got := detectWebhookFormat(u); got != want {
			t.Errorf("%s: got %s want %s", u, got, want)
		}
	}
}

// Webhooks follow WEBHOOK_SEVERITY and alert=, skip side effects, and an
// event whose end is queued before it went out becomes one "over" alert.
func TestWebhookAlerts(t *testing.T) {
	n := &Notifier{url: "http://127.0.0.1:1/never", format: "json", min: sevHigh, wake: make(chan struct{}, 1)}
	n.Alert(Note{Key: "d1", Rule: "EVENT_DROPOUT", Sev: "high", Title: "Dropout"})
	n.Alert(Note{Key: "d1", Rule: "EVENT_DROPOUT", Sev: "high", Title: "Dropout", End: true, Detail: "down for 30s"})
	n.Alert(Note{Key: "x", Sev: "medium", Title: "Consecutive loss"})        // below WEBHOOK_SEVERITY
	n.Alert(Note{Key: "y", Sev: "low", Title: "Mine", Alert: "always"})      // forced on
	n.Alert(Note{Key: "z", Sev: "critical", Title: "Quiet", Alert: "never"}) // forced off
	n.Alert(Note{Key: "w", Sev: "high", Title: "DNS outage", Side: true})    // during a dropout
	if len(n.queue) != 2 || !n.queue[0].note.End || n.queue[0].title != "✅ Dropout over" || n.queue[1].note.Title != "Mine" {
		for _, a := range n.queue {
			t.Logf("%+v", a.note)
		}
		t.Error("wrong queue")
	}
}

// The desktop apps show new notes at NOTIFY_SEVERITY, not ones from before
// they started, and summarise bursts.
func TestTrayNotes(t *testing.T) {
	var w trayWatch
	s := &StatusSnapshot{Notes: []Note{{Seq: 1, Sev: "critical", Title: "Old"}}}
	if _, _, ok := w.toNotify(s, sevMedium); ok {
		t.Error("notes from before the app started shouldn't show")
	}
	s.Notes = append(s.Notes, Note{Seq: 2, Sev: "low", Title: "Packet lost"}, Note{Seq: 3, Sev: "high", Title: "Dropout", T: 0})
	title, _, ok := w.toNotify(s, sevMedium)
	if !ok || title != "🟠 Dropout" {
		t.Errorf("got %q %v", title, ok)
	}
	if _, _, ok := w.toNotify(s, sevMedium); ok {
		t.Error("a note shouldn't show twice")
	}
	for i := int64(4); i < 9; i++ {
		s.Notes = append(s.Notes, Note{Seq: i, Sev: "medium", Title: "Consecutive loss"})
	}
	if title, _, _ := w.toNotify(s, sevMedium); title != "DropTrace: 5 new events" {
		t.Errorf("burst title %q", title)
	}
}

// The example config at the top of the repo must match what the program
// writes (with Unix line endings; Git may check it out with either).
func TestExampleConfigUpToDate(t *testing.T) {
	for _, f := range configFileNames {
		b, err := os.ReadFile("../../" + f)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.ReplaceAll(defaultConfigText(f, nil), "\r\n", "\n")
		if strings.ReplaceAll(string(b), "\r\n", "\n") != want {
			arg := strings.TrimSuffix(f, ".conf") + " "
			if f == fileCore {
				arg = ""
			}
			t.Errorf("%s is out of date: run  go run ./cmd/droptrace default-config %s--out %s", f, arg, f)
		}
	}
}

// The scripts have their own config, scripts/droptrace-scripts.conf: both engines
// carry it word for word as their default, and read every key in it.
func TestScriptsConfig(t *testing.T) {
	raw, err := os.ReadFile("../../scripts/droptrace-scripts.conf")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	block := func(path, open, close string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.ReplaceAll(string(b), "\r\n", "\n")
		i := strings.Index(s, open)
		if i < 0 {
			t.Fatalf("%s: no default config block", path)
		}
		s = s[i+len(open):]
		j := strings.Index(s, close)
		if j < 0 {
			t.Fatalf("%s: no default config block", path)
		}
		return s[:j]
	}
	// bash: a heredoc.
	if got := block("../../scripts/engine/droptrace.sh", "  cat <<'EOF'\n", "\nEOF\n") + "\n"; got != want {
		t.Error("droptrace.sh: the default config differs from droptrace-scripts.conf: run scripts/tools/build-scripts.sh")
	}
	// PowerShell: a list of '...' lines, with ' doubled.
	var lines []string
	for _, l := range strings.Split(block("../../scripts/engine/DropTrace.ps1", "    @(\n", "\n    ) -join"), "\n") {
		l = strings.TrimSpace(l)
		if len(l) < 2 || l[0] != '\'' || l[len(l)-1] != '\'' {
			t.Fatalf("DropTrace.ps1: config line isn't quoted: %q", l)
		}
		lines = append(lines, strings.ReplaceAll(l[1:len(l)-1], "''", "'"))
	}
	if got := strings.Join(lines, "\n") + "\n"; got != want {
		t.Error("DropTrace.ps1: the default config differs from droptrace-scripts.conf: run scripts/tools/build-scripts.sh")
	}
	// Every key in the file is one both engines read.
	sh, _ := os.ReadFile("../../scripts/engine/droptrace.sh")
	ps, _ := os.ReadFile("../../scripts/engine/DropTrace.ps1")
	m := regexp.MustCompile(`(?m)^SETTING_KEYS="([A-Z_ ]+)"`).FindSubmatch(sh)
	if m == nil {
		t.Fatal("SETTING_KEYS not found in droptrace.sh")
	}
	keys := regexp.MustCompile(`(?m)^([A-Z_]+)=`).FindAllStringSubmatch(want, -1)
	if len(keys) == 0 {
		t.Fatal("no settings in droptrace-scripts.conf")
	}
	for _, k := range keys {
		if k[1] == versionKey {
			continue // the file's format, read by the engines' upgrade_config / Update-ConfigFormat
		}
		if !strings.Contains(" "+string(m[1])+" ", " "+k[1]+" ") {
			t.Errorf("droptrace.sh doesn't read %s", k[1])
		}
		if !regexp.MustCompile(`(?m)^    ` + k[1] + ` +=`).Match(ps) {
			t.Errorf("DropTrace.ps1 doesn't read %s", k[1])
		}
	}
}

// Through pkexec, only the desktop app's admin commands run, and only on a
// profile's config in the system config folder.
func TestPkexecAllowed(t *testing.T) {
	good := profileConfigPath("default")
	for _, c := range []struct {
		cfg  string
		args []string
		ok   bool
	}{
		{good, []string{"apply-config", "e30"}, true},
		{good, []string{"service-control", "restart"}, true},
		{good, []string{"cleanup"}, true},
		{good, []string{"profile", "use", "Work"}, true},
		{good, []string{"profile", "list"}, false},
		{good, []string{"profile", "network", "add", "Work"}, true},
		{good, []string{"profile", "network", "forget", "Work"}, false},
		{good, []string{"profile", "network"}, false},
		{good, []string{"export", "txt", "--out", "/etc/cron.d/x"}, false},
		{good, []string{"set", "LOG_DIR=/etc"}, false},
		{good, nil, false},
		{"/tmp/evil/droptrace.conf", []string{"apply-config", "e30"}, false},
		{filepath.Join(filepath.Dir(good), "events.conf"), []string{"apply-config", "e30"}, false},
	} {
		if err := pkexecAllowed(c.cfg, c.args); (err == nil) != c.ok {
			t.Errorf("%s %v: got %v, want ok=%v", c.cfg, c.args, err, c.ok)
		}
	}
}
