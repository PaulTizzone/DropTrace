// SPDX-License-Identifier: GPL-3.0-or-later

//go:build preview

package main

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

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

func init() {
	previewCommand, web.PreviewService = cmdPreview, "running"
	web.MeasureRunner, engine.SpeedTestRunner = previewMeasure, previewSpeed
	// Ookla's CLI looks installed; the preview's settings turn it on (#54, #60).
	engine.FindOokla = func(context.Context) engine.OoklaInfo {
		return engine.OoklaInfo{Path: "/usr/bin/speedtest", Version: "1.2.0.84"}
	}
}

// previewMeasure pretends to measure for 8 seconds, a little slower than before.
func previewMeasure(ctx context.Context, cfg *config.Config, old *analyser.Baseline, progress func(float64, string)) (*analyser.Baseline, error) {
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
	var bl analyser.Baseline
	json.Unmarshal(b, &bl)
	bl.Measured = time.Now().Unix()
	for k, p := range bl.Probes {
		if p.Kind != "gateway" {
			p.Median, p.P95, p.Jitter = human.Round1(p.Median*1.15), human.Round1(p.P95*1.2), human.Round1(p.Jitter*2.1)
			p.High = human.Round1(math.Max(p.P95*1.5, p.Median+20))
			p.Severe = human.Round1(p.High * 2.5)
		}
		bl.Probes[k] = p
	}
	return &bl, nil
}

// previewSpeed pretends to run a speed test of about 95 down and 38 up.
func previewSpeed(ctx context.Context, o engine.SpeedOptions, progress func(engine.SpeedProgress)) (*logstore.SpeedResult, error) {
	progress(engine.SpeedProgress{Phase: "latency"})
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
			progress(engine.SpeedProgress{Phase: ph.name, Mbps: human.Round1(ph.mbps * (1 - 0.5/float64(i))), Frac: float64(i) / 6})
		}
	}
	mode := "full"
	if o.Quick {
		mode = "quick"
	}
	provider, server := "Cloudflare", "SYD"
	switch o.Provider {
	case "librespeed":
		provider, server = "LibreSpeed", "speed.example.com"
	case "ookla":
		loss := 0.0
		return &logstore.SpeedResult{At: time.Now().Unix(), Mode: engine.OoklaMode, DownMbps: 96.1, UpMbps: 38.9, DownMB: 120, UpMB: 48,
			IdleMs: 10.4, DownLoadMs: 39.2, UpLoadMs: 55.8, JitterMs: 1.3, LossPct: &loss, Connection: "wired", Provider: "Ookla",
			Server: "Example Hosting, Sydney (12345)", ResultURL: "https://www.speedtest.net/result/c/00000000-0000-4000-8000-000000000001"}, nil
	}
	return &logstore.SpeedResult{At: time.Now().Unix(), Mode: mode, DownMbps: 94.8, UpMbps: 38.2, DownMB: 71, UpMB: 29,
		IdleMs: 11, DownLoadMs: 42, UpLoadMs: 61, Connection: "wired", Provider: provider, Server: server, DownCapped: o.Quick}, nil
}

func cmdPreview(_ string, opts []string) int {
	dir, _ := os.MkdirTemp("", "nt-preview-")
	// Profiles in user mode, inside the temporary folder: "default" with the
	// simulated data and "Work" with a little history.
	os.Setenv("DT_USER_MODE", "1")
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	os.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	os.Unsetenv("DT_LOG_DIR")
	logDir := config.ProfileLogDir(config.DefaultProfile)
	cfgPath := config.ProfileConfigPath(config.DefaultProfile)
	config.SaveConfigSet(cfgPath, map[string]string{"ALERT_1_TYPE": "ntfy", "ALERT_1_NAME": "Phone", "ALERT_1_URL": "https://ntfy.sh/example-topic",
		"ALERT_2_TYPE": "email", "ALERT_2_NAME": "Email", "ALERT_2_SEVERITY": "medium", "ALERT_2_SEND": "daily 08:00",
		"ALERT_2_SMTP_HOST": "smtp.example.com", "ALERT_2_SMTP_USER": "me@example.com", "ALERT_2_PASSWORD": "example",
		"ALERT_2_FROM": "DropTrace <me@example.com>", "ALERT_2_TO": "me@example.com", "KEEP_DAYS": "60", "SPEEDTEST_OOKLA": "on", "SPEEDTEST_SCHEDULE": "on", "PLAN_DOWN": "100", "PLAN_UP": "40"}, true)
	if _, err := config.CreateProfile("Work", ""); err == nil {
		wdir := config.ProfileLogDir("Work")
		os.MkdirAll(wdir, 0o755)
		ws, _ := logstore.NewStore(wdir)
		at := time.Now().Add(-50 * time.Hour)
		ws.Raw(at, logstore.StartLine())
		ws.Close()
		config.SaveConfigSet(config.ProfileConfigPath("Work"), map[string]string{"ISP_NAME": "Office ISP"}, true)
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	for _, o := range opts {
		if o == "lan" { // `preview lan`: a modem in LAN_ADDRESSES (#91)
			cfg.LanAddrs = []config.Target{{IP: net.ParseIP("192.168.1.2"), Label: "modem"}}
		}
	}
	store, _ := logstore.NewStore(logDir)
	m := engine.NewMonitor(cfg, store, nil)
	gw := &engine.Probe{Key: "g:192.168.1.1", Kind: "gateway", IP: net.ParseIP("192.168.1.1"), Label: "your router"}
	h2 := &engine.Probe{Key: "h2:100.66.0.1", Kind: "hop", TTL: 2, IP: net.ParseIP("100.66.0.1"), Label: "shared range"}
	h3 := &engine.Probe{Key: "h3:203.0.113.9", Kind: "hop", TTL: 3, IP: net.ParseIP("203.0.113.9")}
	m.Probes = append([]*engine.Probe{gw, h2, h3}, m.Probes...)
	m.GwIP = gw.IP
	m.PublicIP = "203.0.113.77"
	m.Wifi = engine.WifiLive{Adapter: "Wi-Fi", SSID: "HomeNet", Quality: 78, Connected: true}
	for _, o := range opts {
		// `preview update-available` or `security-update`: the update banner (#81, #147)
		if o == "update-available" || o == "security-update" {
			about.Version = "v0.5.1-beta"
			info := &update.ReleaseInfo{Version: "v0.6.0-beta", URL: "https://github.com/PaulTizzone/droptrace/releases/tag/v0.6.0-beta"}
			if o == "security-update" {
				info.Fixes = []update.SecurityFix{{Version: "v0.6.0-beta", Text: "An example of what a security update fixes, in one sentence."}}
			}
			update.Remember(info)
		}
	}

	now := time.Now().Truncate(time.Second)
	start := now.Add(-40 * time.Hour)
	m.Started = start
	m.Minute = start.Unix() / 60 * 60
	// The engine writes the raw log, as it would have over these 40 hours.
	store.StartRaw(start, logstore.SettingsLine(cfg, m.IPv6))
	store.Raw(start, logstore.RouterLine(gw.IP.String(), ""))
	store.Raw(start, logstore.ClockLine(true, ""))
	traced := func(t time.Time, reason, dst string, hops []netprobe.Hop) {
		text, _ := logstore.TraceLine(reason, dst, cfg.TraceMaxHops, hops)
		store.Raw(t, text)
	}
	route := []netprobe.Hop{{TTL: 1, IP: "192.168.1.1", RTTms: 1.1}, {TTL: 2, IP: "100.66.0.1", RTTms: 6.3}, {TTL: 3, IP: "203.0.113.9", RTTms: 8.2}, {TTL: 4}, {TTL: 5, IP: "8.8.8.8", RTTms: 14.1, Reached: true}}
	traced(start, "startup", "8.8.8.8", route)
	rnd := rand.New(rand.NewSource(1)) // #nosec G404 -- made-up data for the preview, the same each run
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
			m.Link(t, engine.LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: false})
		}
		if d == wifiDrop.to {
			m.Link(t, engine.LinkEvent{Adapter: "Wi-Fi", Kind: "wifi", Up: true, Detail: "HomeNet"})
		}
		down := in(d, wifiDrop)
		lineDown := false
		for _, s := range drops {
			if in(d, s) {
				lineDown = true
			}
		}
		evening := math.Sin(float64(t.Hour()-6) / 24 * 2 * math.Pi)
		var res []engine.PingResult
		for _, p := range m.Probes {
			ok := !down && !(lineDown && p != gw && p.Kind != "lan")
			if p.Kind == "target" && p.Label == "Quad9" && d > 5*time.Hour && d < 5*time.Hour+90*time.Second {
				ok = false
			}
			base := map[string]float64{"gateway": 1.2, "lan": 1.6, "hop": 6, "target": 14, "target6": 16}[p.Kind] + float64(p.TTL)
			rtt := base + rnd.Float64()*3 + math.Max(0, evening)*8
			if d > 26*time.Hour && d < 27*time.Hour && p.Kind != "gateway" {
				rtt += 140 + rnd.Float64()*60 // a degraded hour
			}
			if rnd.Float64() < 0.002 {
				ok = false
			}
			res = append(res, engine.PingResult{P: p, OK: ok, RTT: rtt})
		}
		m.Mu.Lock()
		m.ProcessRound(t, res)
		if m.Base == nil { // the first minutes make the baseline, as dynamic setup would
			if m.Coll == nil {
				m.Coll = engine.NewCollector(t, analyser.BaselineFor(cfg))
			}
			m.Coll.Round(res)
			if m.Coll.Done(t) {
				if bl, err := m.Coll.Result(t, cfg); err == nil {
					bl.Connection, bl.CGNATCheck, bl.DNSMs, bl.TCPMs = "Wi-Fi (Wi-Fi)", "no", 12, 11.3
					m.Base = bl
					analyser.SaveBaseline(logDir, bl)
				}
				m.Coll = nil
			}
		}
		m.Mu.Unlock()
		if t.Second()%30 == 0 && !down && !lineDown {
			store.Raw(t, logstore.ChecksLine("DNS", []logstore.Check{{Label: "google.com via system", OK: true, Ms: 11 + rnd.Float64()*4}, {Label: "google.com via 1.1.1.1", OK: true, Ms: 10 + rnd.Float64()*3}}))
			store.Raw(t, logstore.ChecksLine("TCP", []logstore.Check{{Label: "1.1.1.1:443", OK: true, Ms: 11 + rnd.Float64()*2}}))
			store.Raw(t, logstore.TLSLine([]logstore.TLSCheck{{Label: "1.1.1.1:443", Connected: true, ConnectMs: 11 + rnd.Float64()*2, OK: true, Ms: 24 + rnd.Float64()*6}}))
		}
		if t.Second() == 20 && t.Minute() == 0 && !down && !lineDown {
			// The path MTU drops for a few hours on one day: an event each way.
			r := netprobe.MTUResult{Dst: "8.8.8.8", Largest: netprobe.MTUMax}
			if back := now.Sub(t); back > 20*time.Hour && back < 24*time.Hour {
				r = netprobe.MTUResult{Dst: "8.8.8.8", Largest: 1492, Next: 1493, By: "100.66.12.1", NextHop: 1492}
			}
			store.Raw(t, logstore.MTULine(r))
		}
		if t.Second() == 0 && t.Minute()%5 == 0 && !down {
			store.Raw(t, logstore.WifiSignalLine("Wi-Fi", 70+rnd.Intn(15)))
		}
		if d > 0 && d%(time.Hour) == 0 {
			traced(t, "scheduled", "8.8.8.8", route)
		}
		if d%(10*time.Minute) == 10*time.Second && !down && !lineDown {
			store.Raw(t, logstore.PublicIPLine(m.PublicIP, ""))
			if d%(24*time.Hour) == 10*time.Second { // first seen, and again after a restart
				traced(t.Add(time.Second), "public IP", m.PublicIP, []netprobe.Hop{{TTL: 1, IP: m.PublicIP, RTTms: 0.9, Reached: true}})
			}
		}
	}
	// The latest checks, one failing, for the Overview, and the clock (the
	// engine logs it at a start and when it changes; this is today's file).
	store.Raw(now, logstore.ClockLine(true, ""))
	store.Raw(now, logstore.ChecksLine("DNS", []logstore.Check{{Label: "google.com via system", OK: true, Ms: 14.2}, {Label: "google.com via 1.1.1.1", OK: true, Ms: 9.8}}))
	store.Raw(now, logstore.ChecksLine("TCP", []logstore.Check{{Label: "1.1.1.1:443", OK: true, Ms: 11.3}, {Label: "8.8.8.8:443", Err: "timed out"}}))
	store.Raw(now, logstore.TLSLine([]logstore.TLSCheck{{Label: "1.1.1.1:443", Connected: true, ConnectMs: 11.3, OK: true, Ms: 26.4},
		{Label: "8.8.8.8:443", Connected: true, ConnectMs: 12.0, Err: "timed out"}}))
	store.Raw(now, logstore.MTULine(netprobe.MTUResult{Dst: "8.8.8.8", Largest: netprobe.MTUMax}))
	// What the monitor's analyser would have concluded from it as it went.
	an := analyser.New(cfg, m.Base, analyser.Out{Line: store.Events})
	for _, d := range logstore.ListDays(logDir) {
		if rc, err := logstore.OpenMaybeGz(filepath.Join(logDir, logstore.FilePrefix+d.Day+logstore.RawExt)); err == nil {
			logstore.ReadRaw(rc, func(e logstore.RawEntry) bool { an.Feed(e); return true })
			rc.Close()
		}
	}
	m.Live = analyser.StartLive(cfg, &analyser.Notifier{}, analyser.LiveOut{Events: store.Events, System: store.System})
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
			var res []engine.PingResult
			for _, p := range m.Probes {
				base := map[string]float64{"gateway": 1.2, "lan": 1.6, "hop": 6, "target": 14, "target6": 16}[p.Kind] + float64(p.TTL)
				res = append(res, engine.PingResult{P: p, OK: rnd.Float64() > 0.01, RTT: base + rnd.Float64()*3})
			}
			m.Mu.Lock()
			m.ProcessRound(t, res)
			m.Mu.Unlock()
			engine.WriteStatus(engine.StatusPath(logDir), m.Snapshot())
		}
	}()
	engine.SaveSpeedTest(logDir, &logstore.SpeedResult{At: now.Add(-26 * time.Hour).Unix(), Mode: "full", DownMbps: 91.3, UpMbps: 36.9, DownMB: 88, UpMB: 32,
		IdleMs: 12, DownLoadMs: 48, UpLoadMs: 66, Connection: "wired", Provider: "Cloudflare", Server: "SYD"})
	// The scheduled tests of the last two days (#162), slower in the evening.
	for d := 2; d >= 0; d-- {
		for _, s := range []struct {
			min      int
			down, up float64
		}{{450, 94.1, 38.4}, {780, 92.7, 37.9}, {1170, 41.3, 33.0}, {1290, 58.8, 35.2}} {
			at := human.StartOfDay(now).AddDate(0, 0, -d).Add(time.Duration(s.min+3) * time.Minute)
			if at.After(now) {
				continue
			}
			if d == 1 && s.min == 1290 {
				m.Store.Raw(at.Add(30*time.Minute), logstore.SpeedMissedLine(logstore.SpeedMissed{Scheduled: config.SpeedTimeText(s.min), Why: "the internet connection was down"}))
				continue
			}
			engine.SaveSpeedTest(logDir, &logstore.SpeedResult{At: at.Unix(), Mode: "quick", Scheduled: config.SpeedTimeText(s.min), DownMbps: s.down - float64(d), UpMbps: s.up,
				DownMB: 30, UpMB: 14, Secs: 14, IdleMs: 12, DownLoadMs: 44, UpLoadMs: 63, Connection: "wired", Provider: "Cloudflare", Server: "SYD"})
		}
	}
	a := web.NewApp(cfgPath)
	a.Fixed = false
	// The speed test goes through a requests folder, as with the service.
	a.RequestsDir = filepath.Join(dir, "requests")
	os.MkdirAll(a.RequestsDir, 0o700)
	go engine.WatchSpeedRequests(context.Background(), m.Speed, a.RequestsDir, logDir, m)
	web.PreviewWebPage = true
	// `preview updates-elsewhere`: automatic updates greyed out (#148).
	web.PreviewAuto = &web.AutoPayload{Available: true, Text: "The update to v0.6.0-beta is installed on Sun 3 Jan 03:00 or soon after. Last check Sat 2 Jan 21:14; the next is after Sun 3 Jan 03:14."}
	for _, o := range opts {
		if o == "updates-elsewhere" {
			web.PreviewAuto = &web.AutoPayload{Why: "Automatic updates aren't available: DropTrace was installed from the bare program or the portable ZIP. Install the Windows installer (the MSI) over it. See docs/automatic-updates.md."}
		}
	}
	a.Native = previewNative(a)
	addr := "127.0.0.1:8765"
	for _, o := range opts {
		if o != "update-available" && o != "security-update" && o != "updates-elsewhere" && o != "lan" {
			addr = o
		}
	}
	fmt.Printf("preview on http://%s/  (data in %s)\n", addr, dir)
	h := a.Routes()
	// #nosec G114 -- the developer preview, on 127.0.0.1 unless the developer gives another address
	http.ListenAndServe(addr, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bundled" { // the single page the app window gets
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			rw.Write([]byte(web.BundledPage()))
			return
		}
		h.ServeHTTP(rw, r)
	}))
	return 0
}

// previewNative stands in for the tray app's native actions. Saving settings
// writes the file directly, as the elevated helper would.
func previewNative(a *web.App) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		what := strings.TrimPrefix(r.URL.Path, "/app/native/")
		cfgPath := a.Path()
		switch what {
		case "profile":
			var in map[string]any
			decodeJSON(r, &in)
			web.WriteJSON(rw, web.ProfileNative(a, in, true, nil, nil))
		case "save-settings":
			var in struct {
				Values map[string]string `json:"values"`
			}
			decodeJSON(r, &in)
			ch, _ := config.PendingSettings(cfgPath, in.Values)
			if err := config.ApplySettings(cfgPath, ch); err != nil {
				web.WriteJSON(rw, map[string]any{"errors": config.ErrorsByKey(err)})
				return
			}
			web.WriteJSON(rw, map[string]any{"ok": true, "changed": len(ch)})
		case "save-baseline", "keep-baseline":
			var in map[string]any
			decodeJSON(r, &in)
			web.WriteJSON(rw, web.SaveRecordNative(what, in, cfgPath, true, false, nil))
		case "test-ping", "test-dns", "test-tcp", "test-tls":
			web.WriteJSON(rw, map[string]any{"ok": true, "ms": 12.3})
		default:
			web.WriteJSON(rw, map[string]any{"ok": true})
		}
	})
}

func decodeJSON(r *http.Request, v any) { json.NewDecoder(r.Body).Decode(v) }
