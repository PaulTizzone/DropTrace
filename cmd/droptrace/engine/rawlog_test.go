package engine

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// The raw log holds only the lines in docs/log-format.md, each of which reads
// back; conclusions go to the events log.
func TestRawLogHoldsOnlyRawLines(t *testing.T) {
	m, gw, hops, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Notify = &analyser.Notifier{}
	m.Eng = analyser.NewRulesEngine(m.Cfg, analyser.RulesOut{Line: m.Store.Events})
	m.Cfg.TCPChecks = nil // no TCP checks every 2s during the dropout: they'd go out on the network
	now := time.Date(2026, 12, 4, 10, 14, 50, 0, time.Local)
	m.Mu.Lock()
	m.Started = now
	m.Store.StartRaw(now, logstore.SettingsLine(m.Cfg, false))
	m.Minute = now.Unix() / 60 * 60
	m.Mu.Unlock()
	for i := 0; i < 40; i++ {
		at := now.Add(time.Duration(i*2) * time.Second)
		a := PingResult{P: tgts[0], OK: true, RTT: 10 + float64(i%3)}
		b := PingResult{P: tgts[1], OK: true, RTT: 20}
		r := PingResult{P: gw, OK: true, RTT: 0.4}
		h := PingResult{P: hops[1], OK: false, Fail: logstore.Unreachable}
		if i == 3 {
			a.OK, a.Fail = false, logstore.NotSent
		}
		if i >= 10 && i < 14 {
			a.OK, b.OK = false, false
		}
		m.Mu.Lock()
		m.ProcessRound(at, []PingResult{h, r, a, b})
		m.Mu.Unlock()
	}
	text, _ := logstore.TraceLine("dropout", "8.8.8.8", 20, []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2}, {TTL: 3, IP: "10.0.0.1", RTTms: 150, Unreach: true}})
	m.Store.Raw(now, text)
	// The other lines the engine writes (the loops that run the checks write
	// those lines themselves).
	at := now.Add(90 * time.Second)
	m.Store.Raw(at, checksLine("DNS", []CheckResult{{Label: "google.com via system", OK: true, Ms: 14.2}, {Label: "google.com via 1.1.1.1", Err: "timed out"}}))
	m.Store.Raw(at, checksLine("TCP", []CheckResult{{Label: "1.1.1.1:443", OK: true, Ms: 11.3}}))
	m.Store.Raw(at, logstore.PublicIPLine("203.0.113.7", ""))
	m.Store.Raw(at, logstore.PublicIPLine("", "timed out"))
	m.Suspend(at)
	m.Resume(at.Add(5 * time.Second))
	m.Link(at.Add(6*time.Second), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Detail: "HomeNet"})
	m.Link(at.Add(7*time.Second), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: true, Detail: "HomeNet"})
	m.Link(at.Add(8*time.Second), LinkEvent{Adapter: "Ethernet", Kind: "adapter", Detail: "disconnected or disabled"})
	m.Link(at.Add(9*time.Second), LinkEvent{Adapter: "Ethernet", Kind: "adapter", Up: true})
	m.stop(now.Add(2 * time.Minute)) // takes the lock itself
	m.Store.Close()

	ts := `\[\d{4}-\d\d-\d\d \d\d:\d\d:\d\d [+-]\d{4}\] `
	ip := `[0-9a-fA-F.:]+`
	ms := `\d+\.\d`
	reply := `(` + ms + `|\*|!unreachable|!expired|!notsent)`
	raw := regexp.MustCompile(`^` + ts + `(` + strings.Join([]string{
		`DROPTRACE log format 3; DropTrace \S+ \(\w+\); host .*; time zone .+`,
		`START DropTrace \S+ \(\w+\), log format 3`,
		`SETTINGS targets .+; ping every [\d.]+s, timeout [\d.]+s; .+; dropout after \d+ rounds?`,
		`STOP \(ran for [\dsmhd ]+\)`,
		`PING ((router|hop\d+) )?` + ip + ` ` + reply + `( \| ((router|hop\d+) )?` + ip + ` ` + reply + `)*`,
		`\*\*\* DROPOUT DETECTED \*\*\* no internet target answered \d+ rounds? in a row \(since \d\d:\d\d:\d\d\)(; .+ started)?`,
		`\*\*\* CONNECTION RESTORED \*\*\* .+ answered again(; .+)?`,
		`TRACEROUTE \([^)]+\) to \S+, \d+ hops max: (reached the target|stopped after hop \d+ \(\S+\)|no hop answered)`,
		`(DNS|TCP|TCP \(dropout\)) [^|]+ (` + ms + `|failed \([^)|]*\))( \| [^|]+ (` + ms + `|failed \([^)|]*\)))*`,
		`PUBLIC IP (` + ip + `|failed \(.*\))`,
		`ROUTER ` + ip + `( \(was ` + ip + `\))?`,
		`CLOCK (synchronised|not synchronised \(.*\))`,
		`SLEEP the computer is going to sleep`,
		`RESUME the computer woke up \(asleep for [\dsmhd ]+\)`,
		`ADAPTER .+ (up|down( \(.*\))?)`,
		`WIFI .+ (connected|disconnected|signal \d+%)`,
		`SPEEDTEST \w+ test: .+`,
	}, "|") + `)$`)
	hop := regexp.MustCompile(`^    [ \d]\d  (\*|\S+ +` + ms + ` ms(  !unreachable)?)$`)
	b, err := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.log")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if !strings.Contains(lines[0], "] DROPTRACE log format 3;") {
		t.Errorf("the file should start with its DROPTRACE line: %s", lines[0])
	}
	counts := map[string]int{}
	for _, l := range lines {
		if !raw.MatchString(l) && !hop.MatchString(l) {
			t.Errorf("the raw log has a line that isn't in docs/log-format.md:\n%s", l)
		}
	}
	logstore.ReadRaw(strings.NewReader(string(b)), func(e logstore.RawEntry) bool {
		counts[e.Kind]++
		switch e.Kind {
		case "":
			t.Errorf("a line of no known kind: %s", e.Text)
		case "PING":
			rs, err := logstore.ParsePing(e.Text)
			if err != nil || len(rs) != 4 || rs[0].IP != "8.8.8.8" || rs[1].IP != "1.1.1.1" || rs[2].Probe != "router" || rs[3].Probe != "hop3" || rs[3].Fail != logstore.Unreachable {
				t.Errorf("PING %s reads back as %+v (%v): targets first, then the router and hops", e.Text, rs, err)
			}
		case "TRACEROUTE":
			if tr, err := logstore.ParseTrace(e); err != nil || len(tr.Hops) != 3 || !tr.Hops[2].Unreach {
				t.Errorf("TRACEROUTE reads back as %+v (%v)", tr, err)
			}
		}
		return true
	})
	if strings.Contains(string(b), "HomeNet") {
		t.Errorf("the Wi-Fi network's name is in the raw log, which is shared as evidence:\n%s", b)
	}
	for _, k := range []string{"DNS", "TCP", "SLEEP", "RESUME", "ADAPTER", "WIFI"} {
		if counts[k] == 0 {
			t.Errorf("no %s line: %v", k, counts)
		}
	}
	if counts["PING"] != 40 || counts["DROPOUT DETECTED"] != 1 || counts["CONNECTION RESTORED"] != 1 || counts["START"] != 1 || counts["SETTINGS"] != 1 || counts["STOP"] != 1 {
		t.Errorf("unexpected line counts: %v", counts)
	}
	if !strings.Contains(string(b), "PING 8.8.8.8 !notsent | 1.1.1.1 20.0 | router 192.168.1.1 0.4 | hop3 203.0.113.1 !unreachable") {
		t.Errorf("the round with a ping that couldn't be sent is missing:\n%s", b)
	}
	if !strings.Contains(string(b), "*** CONNECTION RESTORED *** 8.8.8.8 and 1.1.1.1 answered again") {
		t.Errorf("the restored line should name the targets that answered:\n%s", b)
	}
	ev, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.events.log")
	if !strings.Contains(string(ev), "VERDICT internet dropout from 10:15:10, down for 8s: ") {
		t.Errorf("the events log should have the verdict:\n%s", ev)
	}
	sys, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.system.log")
	if !strings.Contains(string(sys), "MONITOR STOPPED") {
		t.Errorf("the system log should have the stop:\n%s", sys)
	}
	for _, gone := range []string{".hits.log", ".details.log"} {
		if _, err := os.Stat(m.Cfg.LogDir + "/droptrace-2026-12-04" + gone); err == nil {
			t.Errorf("%s is no longer written", gone)
		}
	}
}

// A new day's raw file starts with its DROPTRACE and SETTINGS lines, so each
// day stands alone.
func TestRawLogNewDayStandsAlone(t *testing.T) {
	m, _, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	defer m.Store.Close()
	m.Notify = &analyser.Notifier{}
	m.Eng = analyser.NewRulesEngine(m.Cfg, analyser.RulesOut{Line: m.Store.Events})
	start := time.Date(2026, 12, 4, 23, 59, 58, 0, time.Local)
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Started = start
	m.Store.StartRaw(start, logstore.SettingsLine(m.Cfg, false))
	m.Minute = start.Unix() / 60 * 60
	for i := 0; i < 4; i++ {
		m.ProcessRound(start.Add(time.Duration(i)*time.Second), []PingResult{{P: tgts[0], OK: true, RTT: 9}, {P: tgts[1], OK: true, RTT: 9}})
	}
	b, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-05.log")
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) < 3 || !strings.Contains(lines[0], "] DROPTRACE ") || !strings.Contains(lines[1], "] SETTINGS targets ") || !strings.Contains(lines[2], "] PING ") {
		t.Errorf("the new day should start with DROPTRACE and SETTINGS, then its pings:\n%s", b)
	}
}
