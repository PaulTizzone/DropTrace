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
	"strconv"
	"strings"
	"time"
)

func init() {
	previewCommand, previewService = cmdPreview, "running"
	measureRunner, speedRunner = previewMeasure, previewSpeed
}

// previewMeasure pretends to measure for 8 seconds, a little slower than before.
func previewMeasure(ctx context.Context, cfg *Config, old *Baseline, progress func(float64, string)) (*Baseline, error) {
	for i := 1; i <= 16; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		progress(float64(i)/16, "pinging 3 targets, your router and 2 hops")
	}
	if old == nil {
		return nil, fmt.Errorf("connection unstable: Quad9 lost 3.3%% of pings")
	}
	b, _ := json.Marshal(old)
	var bl Baseline
	json.Unmarshal(b, &bl)
	bl.Measured = time.Now().Unix()
	for k, p := range bl.Probes {
		if p.Kind != "gateway" {
			p.Median, p.P95, p.Jitter = round1(p.Median*1.15), round1(p.P95*1.2), round1(p.Jitter*2.1)
			p.High = round1(math.Max(p.P95*1.5, p.Median+20))
			p.Severe = round1(p.High * 2.5)
		}
		bl.Probes[k] = p
	}
	return &bl, nil
}

// previewSpeed pretends to run a speed test of about 95 down and 38 up.
func previewSpeed(ctx context.Context, quick bool, _ string, progress func(SpeedProgress)) (*SpeedResult, error) {
	progress(SpeedProgress{Phase: "latency"})
	time.Sleep(600 * time.Millisecond)
	for _, ph := range []struct {
		name string
		mbps float64
	}{{"download", 95}, {"upload", 38}} {
		for i := 1; i <= 6; i++ {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(700 * time.Millisecond):
			}
			progress(SpeedProgress{Phase: ph.name, Mbps: round1(ph.mbps * (1 - 0.5/float64(i))), Frac: float64(i) / 6})
		}
	}
	mode := "full"
	if quick {
		mode = "quick"
	}
	return &SpeedResult{At: time.Now().Unix(), Mode: mode, DownMbps: 94.8, UpMbps: 38.2, DownMB: 71, UpMB: 29,
		IdleMs: 11, DownLoadMs: 42, UpLoadMs: 61, Connection: "wired", Server: "SYD", DownCapped: quick}, nil
}

func cmdPreview(_ string, opts []string) int {
	dir, _ := os.MkdirTemp("", "nt-preview-")
	// Profiles in user mode, inside the temporary folder: "default" with the
	// simulated data and "Work" with a little history.
	os.Setenv("DT_USER_MODE", "1")
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	os.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	os.Unsetenv("DT_CONFIG")
	os.Unsetenv("DT_LOG_DIR")
	logDir := profileLogDir(defaultProfile)
	cfgPath := profileConfigPath(defaultProfile)
	saveConfigSet(cfgPath, map[string]string{"WEBHOOK_URL": "https://ntfy.sh/example-topic", "KEEP_DAYS": "60"}, true)
	if _, err := createProfile("Work", ""); err == nil {
		wdir := profileLogDir("Work")
		os.MkdirAll(wdir, 0o755)
		ws, _ := NewStore(wdir)
		at := time.Now().Add(-50 * time.Hour)
		ws.Log(at, "MONITOR STARTED (DropTrace "+version+", app, log format "+strconv.Itoa(logFormat)+"; preview)")
		ws.Close()
		saveConfigSet(profileConfigPath("Work"), map[string]string{"ISP_NAME": "Office ISP"}, true)
	}
	cfg, _, err := LoadConfig(cfgPath)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	store, _ := NewStore(logDir)
	m := NewMonitor(cfg, store, nil, &Notifier{})
	gw := &probe{key: "g:192.168.1.1", kind: "gateway", ip: net.ParseIP("192.168.1.1"), label: "your router"}
	h2 := &probe{key: "h2:100.66.0.1", kind: "hop", ttl: 2, ip: net.ParseIP("100.66.0.1"), label: "shared range"}
	h3 := &probe{key: "h3:203.0.113.9", kind: "hop", ttl: 3, ip: net.ParseIP("203.0.113.9")}
	m.probes = append([]*probe{gw, h2, h3}, m.probes...)
	m.gwIP = gw.ip
	m.publicIP, m.cgnat = "203.0.113.77", "no"
	m.cgnatDetail = "your public IP (203.0.113.77) answered at hop 1, before any ISP address, so it's on your own equipment: no carrier-grade NAT"
	m.lastDNS = []checkResult{{Label: "google.com via system", OK: true, Ms: 14.2}, {Label: "google.com via 1.1.1.1", OK: true, Ms: 9.8}}
	m.lastTCP = []checkResult{{Label: "1.1.1.1:443", OK: true, Ms: 11.3}, {Label: "8.8.8.8:443", OK: false, Err: "timed out"}}
	m.clockOK = 1
	m.wifi = WifiLive{Adapter: "Wi-Fi", SSID: "HomeNet", Quality: 78, Connected: true}
	for _, o := range opts {
		if o == "wrong-network" { // `preview wrong-network`: the wrong-network banner (#15)
			m.network = &NetworkLive{Router: "192.168.1.1", MAC: "aa:bb:cc:00:11:22", Wifi: "HomeNet", Wrong: true, Match: "Work", Count: 1}
		}
	}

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
		if m.base == nil { // the first minutes make the baseline, as dynamic setup would
			if m.coll == nil {
				m.coll = newCollector(t, baselineFor(cfg))
			}
			m.coll.round(res)
			if m.coll.done(t) {
				if bl, err := m.coll.result(t, cfg); err == nil {
					bl.Connection, bl.CGNATCheck, bl.DNSMs, bl.TCPMs = "Wi-Fi (Wi-Fi)", m.cgnat, 12, 11.3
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
	saveSpeedTest(logDir, &SpeedResult{At: now.Add(-26 * time.Hour).Unix(), Mode: "full", DownMbps: 91.3, UpMbps: 36.9, DownMB: 88, UpMB: 32,
		IdleMs: 12, DownLoadMs: 48, UpLoadMs: 66, Connection: "wired", Server: "SYD"})
	a := newApp(cfgPath)
	a.fixed = false
	previewWebPage = true
	a.native = previewNative(a)
	addr := "127.0.0.1:8765"
	for _, o := range opts {
		if o != "wrong-network" {
			addr = o
		}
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
func previewNative(a *app) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		what := strings.TrimPrefix(r.URL.Path, "/app/native/")
		cfgPath := a.path()
		switch what {
		case "profile":
			var in map[string]any
			decodeJSON(r, &in)
			writeJSON(rw, profileNative(a, in, true, nil, nil))
		case "save-settings":
			var in struct {
				Values map[string]string `json:"values"`
			}
			decodeJSON(r, &in)
			ch, _ := pendingSettings(cfgPath, in.Values)
			if err := applySettings(cfgPath, ch); err != nil {
				writeJSON(rw, map[string]any{"errors": errorsByKey(err)})
				return
			}
			writeJSON(rw, map[string]any{"ok": true, "changed": len(ch)})
		case "save-baseline", "save-speedtest":
			var in map[string]any
			decodeJSON(r, &in)
			writeJSON(rw, saveRecordNative(what, in, cfgPath, true, false, nil))
		case "test-ping", "test-dns", "test-tcp":
			writeJSON(rw, map[string]any{"ok": true, "ms": 12.3})
		default:
			writeJSON(rw, map[string]any{"ok": true})
		}
	})
}

func decodeJSON(r *http.Request, v any) { json.NewDecoder(r.Body).Decode(v) }
