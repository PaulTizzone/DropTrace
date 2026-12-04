//go:build preview

package main

// A test harness, built only with `-tags preview` and never part of a
// release: it makes two days of simulated data and serves the dashboard on
// 127.0.0.1 so the pages can be checked in an ordinary browser. The real
// program has no web server.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func init() { previewCommand = cmdPreview; previewService = "running" }

func cmdPreview(_ string, opts []string) int {
	dir, _ := os.MkdirTemp("", "nt-preview-")
	logDir := filepath.Join(dir, "logs")
	cfgPath := filepath.Join(dir, "droptrace.conf")
	saveConfigSet(cfgPath, map[string]string{"LOG_DIR": logDir, "WEBHOOK_URL": "https://ntfy.sh/example-topic", "KEEP_DAYS": "60"}, true)
	cfg, _, err := LoadConfig(cfgPath)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	store, _ := NewStore(logDir)
	m := NewMonitor(cfg, store, nil, &Notifier{})
	gw := &probe{key: "g:192.168.1.1", kind: "gateway", ip: net.ParseIP("192.168.1.1"), label: "your router"}
	h2 := &probe{key: "h2:100.66.0.1", kind: "hop", ttl: 2, ip: net.ParseIP("100.66.0.1"), label: "CGNAT"}
	h3 := &probe{key: "h3:203.0.113.9", kind: "hop", ttl: 3, ip: net.ParseIP("203.0.113.9")}
	m.probes = append([]*probe{gw, h2, h3}, m.probes...)
	m.gwIP = gw.ip
	m.publicIP, m.cgnat = "203.0.113.77", "hop 2 (100.66.0.1)"
	m.lastDNS = []checkResult{{Label: "google.com via system", OK: true, Ms: 14.2}, {Label: "google.com via 1.1.1.1", OK: true, Ms: 9.8}}
	m.lastTCP = []checkResult{{Label: "1.1.1.1:443", OK: true, Ms: 11.3}, {Label: "8.8.8.8:443", OK: false, Err: "timed out"}}
	m.clockOK = 1
	m.wifi = WifiLive{Adapter: "Wi-Fi", SSID: "HomeNet", Quality: 78, Connected: true}

	now := time.Now().Truncate(time.Second)
	start := now.Add(-40 * time.Hour)
	m.started = start
	m.minute = start.Unix() / 60 * 60
	rnd := rand.New(rand.NewSource(1))
	type span struct{ from, to time.Duration }
	drops := []span{{3 * time.Hour, 3*time.Hour + 42*time.Second}, {15 * time.Hour, 15*time.Hour + 3*time.Minute}, {30 * time.Hour, 30*time.Hour + 18*time.Second}}
	wifiDrop := span{22 * time.Hour, 22*time.Hour + 25*time.Second}
	sleep := span{9 * time.Hour, 11 * time.Hour}
	in := func(d time.Duration, s span) bool { return d >= s.from && d < s.to }
	fmt.Println("simulating 40 hours of data...")
	for t := start; t.Before(now); t = t.Add(time.Second) {
		d := t.Sub(start)
		if d == sleep.from {
			m.Suspend(t)
		}
		if in(d, sleep) {
			continue
		}
		if d == sleep.to {
			m.Resume(t)
		}
		if d == wifiDrop.from {
			m.Link(t, LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: false})
		}
		if d == wifiDrop.to {
			m.Link(t, LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: true, Detail: "HomeNet"})
		}
		down := in(d, wifiDrop)
		lineDown := false
		for _, s := range drops {
			if in(d, s) {
				lineDown = true
			}
		}
		evening := math.Sin(float64(t.Hour()-6) / 24 * 2 * math.Pi)
		var res []pingResult
		for _, p := range m.probes {
			ok := !down && !(lineDown && p != gw)
			if p.kind == "target" && p.label == "Quad9" && d > 5*time.Hour && d < 5*time.Hour+90*time.Second {
				ok = false
			}
			base := map[string]float64{"gateway": 1.2, "hop": 6, "target": 14, "target6": 16}[p.kind] + float64(p.ttl)
			rtt := base + rnd.Float64()*3 + math.Max(0, evening)*8
			if d > 26*time.Hour && d < 27*time.Hour && p.kind != "gateway" {
				rtt += 140 + rnd.Float64()*60 // a degraded hour
			}
			if rnd.Float64() < 0.002 {
				ok = false
			}
			res = append(res, pingResult{p: p, ok: ok, rtt: rtt})
		}
		m.mu.Lock()
		m.processRound(t, res)
		if m.base == nil { // the first minute makes the baseline, as dynamic setup would
			if m.coll == nil {
				m.coll = newCollector(t)
			}
			m.coll.round(res)
			if m.coll.done(t) {
				if bl, err := m.coll.result(t, cfg); err == nil {
					bl.Connection, bl.CGNAT, bl.DNSMs, bl.TCPMs = "Wi-Fi (Wi-Fi)", m.cgnat, 12, 11.3
					m.base, m.eng.base = bl, bl
				}
				m.coll = nil
			}
		}
		if t.Second() == 0 {
			m.dnsAcc = CheckStat{N: 4, OK: 4}
			m.dnsMsSum = 48
			m.tcpAcc = CheckStat{N: 2, OK: 2}
			m.tcpMsSum = 24
			if t.Minute()%5 == 0 {
				m.wifiAcc = wifiAcc{name: "Wi-Fi", sum: 70 + rnd.Intn(15), n: 1, min: 65}
			}
		}
		m.mu.Unlock()
	}
	store.Data(now, Rec{K: "e", U: now.Add(-20 * time.Hour).Unix(), Type: "trace", ID: "trace-x", Reason: "scheduled", Target: "8.8.8.8",
		Hops:  []Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 1.1}, {TTL: 2, IP: "100.66.0.1", RTTms: 6.3}, {TTL: 3, IP: "203.0.113.9", RTTms: 8.2}, {TTL: 4}, {TTL: 5, IP: "8.8.8.8", RTTms: 14.1, Reached: true}},
		Title: "Traceroute (scheduled)", Detail: "reached the target"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { // keep the "live" status moving
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			t := time.Now()
			var res []pingResult
			for _, p := range m.probes {
				base := map[string]float64{"gateway": 1.2, "hop": 6, "target": 14, "target6": 16}[p.kind] + float64(p.ttl)
				res = append(res, pingResult{p: p, ok: rnd.Float64() > 0.01, rtt: base + rnd.Float64()*3})
			}
			m.mu.Lock()
			m.processRound(t, res)
			m.mu.Unlock()
			writeStatus(statusPath(logDir), m.Snapshot())
		}
	}()
	a := newApp(cfgPath)
	a.native = previewNative(cfgPath)
	addr := "127.0.0.1:8765"
	if len(opts) > 0 {
		addr = opts[0]
	}
	fmt.Printf("preview on http://%s/  (data in %s)\n", addr, dir)
	h := a.routes()
	http.ListenAndServe(addr, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bundled" { // the single page the app window gets
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			rw.Write([]byte(bundledPage()))
			return
		}
		h.ServeHTTP(rw, r)
	}))
	return 0
}

// previewNative stands in for the tray app's native actions. Saving settings
// writes the file directly, as the elevated helper would.
func previewNative(cfgPath string) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		what := strings.TrimPrefix(r.URL.Path, "/app/native/")
		switch what {
		case "save-settings":
			var in struct {
				Values map[string]string `json:"values"`
			}
			decodeJSON(r, &in)
			cur, _, _ := fileValues(cfgPath)
			ch := settingsChanges(cur, in.Values)
			if err := applySettings(cfgPath, ch); err != nil {
				writeJSON(rw, map[string]any{"errors": errorsByKey(err)})
				return
			}
			writeJSON(rw, map[string]any{"ok": true, "changed": len(ch)})
		case "test-ping", "test-dns", "test-tcp":
			writeJSON(rw, map[string]any{"ok": true, "ms": 12.3})
		default:
			writeJSON(rw, map[string]any{"ok": true})
		}
	})
}

func decodeJSON(r *http.Request, v any) { json.NewDecoder(r.Body).Decode(v) }
