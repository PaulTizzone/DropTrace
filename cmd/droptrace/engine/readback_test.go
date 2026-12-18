// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

var update = flag.Bool("update", false, "rewrite the read-back test's files in testdata")

// The engine writes a scenario's raw log, and the analyser reads it back.
// What the analyser concludes was checked against the engine when the engine
// still concluded (#31 step 3): it's kept in testdata/readback-*.txt, so any
// change to it shows as a difference. After a change that's meant, run
//
//	go test ./cmd/droptrace/engine -run TestReadBack -update
//
// and check the changes to those files before committing them.
func TestReadBack(t *testing.T) {
	// Times are written and read in one time zone, wherever the test runs.
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.FixedZone("AEDT", 11*3600)
	// And the clock is synchronised, whatever this machine's is.
	defer func(f func() (int, string)) { clockStatus = f }(clockStatus)
	clockStatus = func() (int, string) { return 1, "" }
	m, gw, _, tgts := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Pinger = nil
	m.Cfg.TCPChecks = nil // no TCP checks every 2s: the test writes them
	// Labels as NewMonitor and updateHops give them.
	for _, p := range tgts {
		for _, c := range m.Cfg.Targets {
			if c.IP.Equal(p.IP) {
				p.Label = c.Label
			}
		}
	}
	gw.Label = "your router"
	m.Probes[1].Label = "shared range"
	// The public IP check the engine runs when the connection is back (#92):
	// the test runs it in the same second.
	m.publicIPNow = make(chan struct{}, 1)

	t0 := time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	m.Mu.Lock()
	m.Started = t0
	m.Store.StartRaw(t0, logstore.SettingsLine(m.Cfg, false))
	m.Minute = t0.Unix() / 60 * 60
	m.Mu.Unlock()

	// state says how each probe answers at second s.
	type reply struct {
		ok  bool
		rtt float64
	}
	var state func(s int, p *Probe) reply
	round := func(s int) {
		m.Mu.Lock()
		var res []PingResult
		for _, p := range m.Probes {
			if p.IP == nil {
				continue
			}
			r := state(s, p)
			fail := ""
			if !r.ok {
				fail = logstore.NoReply
			}
			res = append(res, PingResult{P: p, IP: p.IP, OK: r.ok, RTT: r.rtt, Fail: fail})
		}
		m.ProcessRound(at(s), res)
		m.Mu.Unlock()
	}
	locked := func(fn func()) {
		m.Mu.Lock()
		defer m.Mu.Unlock()
		fn()
	}
	dns := func(s int, ok bool) {
		res := []CheckResult{{Label: "google.com via 1.1.1.1", Server: "1.1.1.1", OK: ok, Ms: 14.2}, {Label: "google.com via system", Server: "system", OK: ok, Ms: 9.1}}
		for i := range res {
			if !ok {
				res[i].Ms, res[i].Err = 0, "timed out"
			}
		}
		locked(func() { m.Store.Raw(at(s), checksLine("DNS", res)); m.processDNS(res) })
	}
	tcp := func(s int, ok, dropout bool) {
		res := []CheckResult{{Label: "1.1.1.1:443", OK: ok, Ms: 11.3}}
		if !ok {
			res[0].Ms, res[0].Err = 0, "timed out"
		}
		locked(func() {
			if dropout {
				m.Store.Raw(at(s), checksLine("TCP "+logstore.DuringDropout, res))
				return
			}
			m.Store.Raw(at(s), checksLine("TCP", res))
			m.processTCP(res)
		})
	}
	publicIP := func(s int, ip string) {
		locked(func() { m.Store.Raw(at(s), logstore.PublicIPLine(ip, "")); m.processPublicIP(at(s), ip, nil) })
	}
	trace := func(s int, reason string, hops []netprobe.Hop) {
		locked(func() { m.traceDone(reason, net.ParseIP("8.8.8.8"), at(s), at(s), hops) })
	}
	cgnat := func(s int, pub string, hops []netprobe.Hop) {
		text, _ := logstore.TraceLine("public IP", pub, 8, hops)
		m.Store.Raw(at(s), text)
	}
	route := func(h2 string) []netprobe.Hop {
		return []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2, IP: h2, RTTms: 5.2}, {TTL: 3, IP: "203.0.113.1", RTTms: 8.1}, {TTL: 4, IP: "8.8.8.8", RTTms: 12.3, Reached: true}}
	}

	normal := func(s int, p *Probe) reply {
		switch p.Kind {
		case "gateway":
			return reply{true, 0.4}
		case "hop":
			return reply{true, 5.2 + float64(p.TTL)}
		}
		return reply{true, 12.3 + float64(s%3)/10}
	}
	state = normal
	trace(0, "startup", route("100.64.1.1"))
	for s := 0; s < 3400; s++ {
		switch {
		case s >= 700 && s < 730: // one target on its own
			state = func(s int, p *Probe) reply {
				if p.IP.Equal(tgts[0].IP) {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 800 && s < 860: // past hop 2: inside the ISP
			state = func(s int, p *Probe) reply {
				if p.Kind == "target" || (p.Kind == "hop" && p.TTL == 3) {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 900 && s < 1000: // the router on its own
			state = func(s int, p *Probe) reply {
				if p.Kind == "gateway" {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 1100 && s < 1130, s >= 2000 && s < 2010, s >= 2150 && s < 2160, s >= 3300:
			state = func(int, *Probe) reply { return reply{} }
		case s >= 3200 && s < 3230: // only pings lost: TCP works
			state = func(s int, p *Probe) reply {
				if p.Kind == "target" {
					return reply{}
				}
				return normal(s, p)
			}
		case s >= 2400 && s < 2700: // slow
			state = func(s int, p *Probe) reply {
				if p.Kind == "target" {
					return reply{true, 900.5}
				}
				return normal(s, p)
			}
		case s >= 2800 && s < 2815: // the adapter goes down
			state = func(int, *Probe) reply { return reply{} }
		default:
			state = normal
		}
		switch s {
		case 30, 3290:
			dns(s, true)
		case 60, 3290 + 1:
			tcp(s, true, false)
		case 90:
			publicIP(s, "203.0.113.7")
		case 100:
			cgnat(s, "203.0.113.7", []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 0.4}, {TTL: 2, IP: "100.64.1.1", RTTms: 5.2}, {TTL: 3, IP: "203.0.113.7", RTTms: 7.0, Reached: true}})
		case 805, 830:
			dns(s, false)
			tcp(s, false, false)
		case 802, 804, 806:
			tcp(s, false, true)
		case 3202, 3204, 3206:
			tcp(s, true, true)
		case 870:
			dns(s, true)
			tcp(s, true, false)
		case 1200:
			m.Suspend(at(s))
		case 1800:
			m.Resume(at(s))
		case 2200:
			publicIP(s, "203.0.113.9")
		case 2300:
			trace(s, "scheduled", route("100.64.1.2"))
		case 2801:
			m.Link(at(s), LinkEvent{Adapter: "Ethernet", Kind: "adapter", Detail: "cable unplugged"})
		case 2810:
			m.Link(at(s), LinkEvent{Adapter: "Ethernet", Kind: "adapter", Up: true})
		case 2900:
			m.Link(at(s), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi"})
		case 2905:
			m.Link(at(s), LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: true})
		case 3000, 3030, 3060:
			dns(s, false) // pings fine: a DNS outage of its own
		case 3090:
			dns(s, true)
		case 3100, 3130:
			tcp(s, false, false)
		case 3160:
			tcp(s, true, false)
		}
		if (s >= 1200 && s < 1800) || (s >= 2010 && s < 2150) {
			continue // asleep; then no rounds at all (a gap)
		}
		if s >= 1800 && s < 1820 {
			state = func(int, *Probe) reply { return reply{} } // Wi-Fi reconnecting after the sleep
		}
		round(s)
		select {
		case <-m.publicIPNow:
			ip := "203.0.113.7"
			if s >= 2150 {
				ip = "203.0.113.9" // a new address across the dropout at 2150
			}
			publicIP(s, ip)
		default:
		}
	}
	m.stop(at(3400))
	m.Store.Close()
	if raw, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.log"); !strings.Contains(string(raw), "DNS lookups and public IP check started") {
		t.Error("CONNECTION RESTORED should say it started the public IP check (#92)")
	}
	if dump := os.Getenv("DT_READBACK_DUMP"); dump != "" {
		b, _ := os.ReadFile(m.Cfg.LogDir + "/droptrace-2026-12-04.log")
		os.WriteFile(dump, b, 0o644)
	}

	// The analyser, over the raw log the engine wrote.
	var lines, notes []string
	var recs []logstore.Rec
	a := analyser.New(m.Cfg, nil, analyser.Out{
		Line: func(t time.Time, text string) {
			lines = append(lines, "["+t.Format("2006-01-02 15:04:05 -0700")+"] "+text)
		},
		Rec: func(r logstore.Rec) { recs = append(recs, r) },
		Note: func(n analyser.Note) {
			n.Seq = 0
			notes = append(notes, fmt.Sprintf("%+v", n))
		},
	})
	f, err := os.Open(m.Cfg.LogDir + "/droptrace-2026-12-04.log")
	if err != nil {
		t.Fatal(err)
	}
	logstore.ReadRaw(f, func(e logstore.RawEntry) bool { a.Feed(e); return true })
	f.Close()
	for _, ext := range []string{logstore.EventsExt, ".jsonl"} {
		if _, err := os.Stat(m.Cfg.LogDir + "/droptrace-2026-12-04" + ext); err == nil {
			t.Errorf("the engine wrote %s: it concludes nothing", ext)
		}
	}
	var rs []string
	for _, r := range recs {
		b, _ := json.Marshal(r)
		rs = append(rs, string(b))
	}
	golden(t, "readback-events.txt", lines)
	golden(t, "readback-records.txt", rs)
	golden(t, "readback-alerts.txt", notes)
	kinds := map[string]int{}
	for _, r := range recs {
		kinds[r.Type+"/"+r.Layer]++
	}
	t.Logf("%d events log lines, %d records, %d alerts: %v", len(lines), len(recs), len(notes), kinds)
}

// golden compares lines with a file in testdata, or rewrites it with -update.
func golden(t *testing.T, name string, lines []string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	got := strings.Join(lines, "\n") + "\n"
	if *update {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run the test with -update to write it)", err)
	}
	if want := strings.Split(strings.TrimRight(string(b), "\n"), "\n"); string(b) != got {
		t.Errorf("%s differs (after a change that's meant, run with -update):\n%s", name, diff(want, lines))
	}
}

func diff(want, got []string) string {
	var b strings.Builder
	n := 0
	for i := 0; i < max(len(want), len(got)) && n < 12; i++ {
		var w, g string
		if i < len(want) {
			w = want[i]
		}
		if i < len(got) {
			g = got[i]
		}
		if w != g {
			fmt.Fprintf(&b, "line %d\nwant: %s\ngot:  %s\n", i+1, w, g)
			n++
		}
	}
	fmt.Fprintf(&b, "(%d and %d lines in all)", len(want), len(got))
	return b.String()
}
