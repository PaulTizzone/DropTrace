// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func TestWizardMarker(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("DT_USER_MODE", "")
	t.Setenv("FLATPAK_ID", "")
	defer func(f func() bool) { adminAccount = f }(adminAccount)
	h := NewApp(filepath.Join(t.TempDir(), "droptrace.conf")).Routes()
	get := func() map[string]any {
		_, _, b := ServeInProcess(h, "GET", "/app/wizard", nil)
		var m map[string]any
		json.Unmarshal(b, &m)
		return m
	}
	// A standard account can't save it, so it doesn't open by itself (#88).
	adminAccount = func() bool { return false }
	if get()["show"] != false {
		t.Fatal("the wizard should not open by itself for a standard account")
	}
	adminAccount = func() bool { return true }
	if get()["show"] != true {
		t.Fatal("the wizard should show the first time")
	}
	ServeInProcess(h, "POST", "/app/wizard", []byte(`{"done":true}`))
	if get()["show"] != false {
		t.Fatal("the wizard should not show again once done")
	}
}

func TestRemeasureJobAndSave(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "droptrace.conf")
	config.SaveConfigSet(cfgPath, map[string]string{"LOG_DIR": filepath.Join(dir, "logs")}, true)
	MeasureRunner = func(ctx context.Context, cfg *config.Config, old *analyser.Baseline, progress func(float64, string)) (*analyser.Baseline, error) {
		progress(0.5, "pinging")
		return &analyser.Baseline{Measured: 1, Probes: map[string]analyser.ProbeBase{"internet": {Kind: "internet", Median: 12}}}, nil
	}
	defer func() { MeasureRunner = engine.MeasureBaseline }()
	a := NewApp(cfgPath)
	h := a.Routes()
	ServeInProcess(h, "POST", "/app/remeasure", nil)
	var j map[string]any
	for i := 0; i < 50; i++ {
		_, _, b := ServeInProcess(h, "GET", "/app/remeasure", nil)
		json.Unmarshal(b, &j)
		if j["state"] == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if j["state"] != "done" || j["result"] == nil {
		t.Fatalf("job: %v", j)
	}
	raw, _ := json.Marshal(j["result"])
	if code := CmdSaveRecord(cfgPath, "save-baseline", []string{base64.RawURLEncoding.EncodeToString(raw)}); code != ApplyOK {
		t.Fatalf("save-baseline: code %d", code)
	}
	if bl, err := analyser.LoadBaseline(filepath.Join(dir, "logs")); err != nil || bl.Probes["internet"].Median != 12 {
		t.Fatalf("saved baseline: %+v %v", bl, err)
	}
	// Keeping it, as the note's button does (#152).
	keep := func(json string) int {
		return CmdSaveRecord(cfgPath, "keep-baseline", []string{base64.RawURLEncoding.EncodeToString([]byte(json))})
	}
	bl, _ := analyser.LoadBaseline(filepath.Join(dir, "logs"))
	if code := keep(fmt.Sprintf(`{"measured":%d,"now":{"t:1.1.1.1":31}}`, bl.Measured)); code != ApplyOK {
		t.Errorf("keep-baseline: code %d", code)
	}
	if bl, _ := analyser.LoadBaseline(filepath.Join(dir, "logs")); bl.Kept["t:1.1.1.1"] != 31 {
		t.Errorf("kept: %+v", bl)
	}
	if code := keep(`{"measured":1,"now":{"../x":31}}`); code != ApplyInvalid {
		t.Errorf("a bad keep gave code %d", code)
	}
	if code := CmdSaveRecord(cfgPath, "save-baseline", []string{"not-base64!"}); code != ApplyInvalid {
		t.Errorf("bad input gave code %d", code)
	}
}

// The window asks the service for a speed test and shows its progress; it
// never runs the test itself (#36).
func TestSpeedTestAsksTheService(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "droptrace.conf")
	logDir := filepath.Join(dir, "logs")
	config.SaveConfigSet(cfgPath, map[string]string{"LOG_DIR": logDir}, true)
	os.MkdirAll(logDir, 0o750)
	reqs := filepath.Join(dir, "requests")
	os.Mkdir(reqs, 0o700)
	old := engine.SpeedTestRunner
	defer func() { engine.SpeedTestRunner = old }()
	engine.SpeedTestRunner = func(ctx context.Context, o engine.SpeedOptions, progress func(engine.SpeedProgress)) (*logstore.SpeedResult, error) {
		progress(engine.SpeedProgress{Phase: "download", Mbps: 40, Frac: 0.5})
		time.Sleep(300 * time.Millisecond)
		return &logstore.SpeedResult{At: time.Now().Unix(), Mode: "quick", DownMbps: 95}, nil
	}
	a := NewApp(cfgPath)
	a.RequestsDir = reqs
	h := a.Routes()
	post := func(body string) (int, map[string]any) {
		code, _, b := ServeInProcess(h, "POST", "/app/speedtest", []byte(body))
		var m map[string]any
		json.Unmarshal(b, &m)
		return code, m
	}
	get := func() map[string]any {
		_, _, b := ServeInProcess(h, "GET", "/app/speedtest", nil)
		var m map[string]any
		json.Unmarshal(b, &m)
		return m
	}

	// No monitor running: nothing to ask.
	if code, _ := post(`{"mode":"quick"}`); code != 409 {
		t.Errorf("asked a monitor that isn't running: %d", code)
	}
	engine.WriteStatus(engine.StatusPath(logDir), engine.StatusSnapshot{Now: time.Now().Unix()})

	// The service doesn't take it up.
	speedAskWait = 300 * time.Millisecond
	defer func() { speedAskWait = 15 * time.Second }()
	if code, m := post(`{"mode":"quick"}`); code != 200 || m["state"] != "running" {
		t.Fatalf("asking: %d %v", code, m)
	}
	time.Sleep(400 * time.Millisecond)
	if m := get(); m["state"] != "failed" {
		t.Errorf("not taken up: %v", m)
	}
	os.RemoveAll(reqs)
	os.Mkdir(reqs, 0o700)

	// It does. With the usual wait: at 300 ms a busy computer could give up on it
	// first, and then miss the short test.
	speedAskWait = 15 * time.Second
	var saved int
	s := engine.NewSpeedTests(&config.Config{SpeedProvider: "cloudflare"}, func(*logstore.SpeedResult) error { saved++; return nil })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go engine.WatchSpeedRequests(ctx, s, reqs, logDir, nil)
	post(`{"mode":"quick"}`)
	var m map[string]any
	for i := 0; i < 100; i++ {
		if m = get(); m["state"] == "done" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if m["state"] != "done" || m["saved"] != true {
		t.Fatalf("status: %v", m)
	}
	if m := get(); m["state"] != "idle" {
		t.Errorf("an ended test is shown once: %v", m)
	}
}

// The card offers LibreSpeed only with SPEEDTEST_SERVER set, and a request
// names the provider, never the server (#39).
func TestSpeedTestProviders(t *testing.T) {
	stubOokla(t, engine.OoklaInfo{Problem: "Ookla's Speedtest CLI isn't installed", Install: "Install it yourself"})
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "droptrace.conf")
	logDir := filepath.Join(dir, "logs")
	config.SaveConfigSet(cfgPath, map[string]string{"LOG_DIR": logDir}, true)
	os.MkdirAll(logDir, 0o750)
	reqs := filepath.Join(dir, "requests")
	os.Mkdir(reqs, 0o700)
	engine.WriteStatus(engine.StatusPath(logDir), engine.StatusSnapshot{Now: time.Now().Unix()})
	a := NewApp(cfgPath)
	a.RequestsDir = reqs
	h := a.Routes()
	providers := func() speedChoice {
		_, _, b := ServeInProcess(h, "GET", "/app/speedtest/providers", nil)
		var c speedChoice
		json.Unmarshal(b, &c)
		return c
	}
	if c := providers(); len(c.Providers) != 1 || c.Default != "cloudflare" {
		t.Errorf("LibreSpeed off: %+v", c)
	}
	if code, _, b := ServeInProcess(h, "POST", "/app/speedtest", []byte(`{"mode":"quick","provider":"librespeed"}`)); code != 409 || !strings.Contains(string(b), "SPEEDTEST_LIBRESPEED") {
		t.Errorf("LibreSpeed off: %d %s", code, b)
	}
	if code, _, _ := ServeInProcess(h, "POST", "/app/speedtest", []byte(`{"mode":"quick","provider":"speedof"}`)); code != 409 {
		t.Errorf("an unknown provider: %d", code)
	}

	// Its server, kept while it's off, isn't offered until it's on (#60).
	config.SaveConfigSet(cfgPath, map[string]string{"SPEEDTEST_SERVER": "https://speed.example.com/backend/"}, false)
	time.Sleep(10 * time.Millisecond) // a new modification time
	if c := providers(); len(c.Providers) != 1 {
		t.Errorf("a server, LibreSpeed off: %+v", c)
	}
	config.SaveConfigSet(cfgPath, map[string]string{"SPEEDTEST_LIBRESPEED": "on", "SPEEDTEST_SERVER": "https://speed.example.com/backend/", "SPEEDTEST_PROVIDER": "librespeed"}, false)
	time.Sleep(10 * time.Millisecond)
	if c := providers(); len(c.Providers) != 2 || c.Providers[1].Server != "speed.example.com" || c.Default != "librespeed" {
		t.Errorf("LibreSpeed on: %+v", c)
	}
	if code, _, b := ServeInProcess(h, "POST", "/app/speedtest", []byte(`{"mode":"quick","provider":"librespeed"}`)); code != 200 {
		t.Fatalf("asking for LibreSpeed: %d %s", code, b)
	}
	entries, _ := os.ReadDir(reqs)
	if len(entries) != 1 {
		t.Fatalf("requests: %v", entries)
	}
	b, _ := os.ReadFile(filepath.Join(reqs, entries[0].Name()))
	if string(b) != `{"test":"quick","provider":"librespeed"}` {
		t.Errorf("request: %s", b)
	}
}

// stubOokla makes the CLI look found, or not, for one test.
func stubOokla(t *testing.T, info engine.OoklaInfo) {
	was := engine.FindOokla
	engine.FindOokla = func(context.Context) engine.OoklaInfo { return info }
	ooklaCache.at = time.Time{}
	t.Cleanup(func() { engine.FindOokla, ooklaCache.at = was, time.Time{} })
}

// Ookla is offered while SPEEDTEST_OOKLA is on, installed or not (to say why
// it can't run), and not while it's off, installed or not (#60); it has no
// Quick test (#54).
func TestSpeedTestOokla(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "droptrace.conf")
	logDir := filepath.Join(dir, "logs")
	config.SaveConfigSet(cfgPath, map[string]string{"LOG_DIR": logDir}, true)
	os.MkdirAll(logDir, 0o750)
	reqs := filepath.Join(dir, "requests")
	os.Mkdir(reqs, 0o700)
	engine.WriteStatus(engine.StatusPath(logDir), engine.StatusSnapshot{Now: time.Now().Unix()})
	a := NewApp(cfgPath)
	a.RequestsDir = reqs
	h := a.Routes()
	providers := func() speedChoice {
		_, _, b := ServeInProcess(h, "GET", "/app/speedtest/providers", nil)
		var c speedChoice
		json.Unmarshal(b, &c)
		return c
	}
	missing := engine.OoklaInfo{Problem: "Ookla's Speedtest CLI isn't installed", Install: "Install it yourself"}
	stubOokla(t, missing)
	if c := providers(); len(c.Providers) != 1 {
		t.Errorf("not installed, off: %+v", c)
	}
	config.SaveConfigSet(cfgPath, map[string]string{"SPEEDTEST_OOKLA": "on", "SPEEDTEST_PROVIDER": "ookla"}, false)
	time.Sleep(10 * time.Millisecond)
	if c := providers(); len(c.Providers) != 2 || c.Default != "ookla" || c.Providers[1].Ookla == nil || c.Providers[1].Ookla.Install == "" {
		t.Errorf("not installed, on: %+v", c)
	}

	stubOokla(t, engine.OoklaInfo{Path: "/usr/bin/speedtest", Version: "1.2.0.84"})
	config.SaveConfigSet(cfgPath, map[string]string{"SPEEDTEST_OOKLA": "off", "SPEEDTEST_PROVIDER": "cloudflare", "SPEEDTEST_OOKLA_ACCEPT": "on"}, false)
	time.Sleep(10 * time.Millisecond)
	if c := providers(); len(c.Providers) != 1 {
		t.Errorf("installed, off: %+v", c)
	}
	if code, _, b := ServeInProcess(h, "POST", "/app/speedtest", []byte(`{"mode":"full","provider":"ookla"}`)); code != 409 || !strings.Contains(string(b), "SPEEDTEST_OOKLA") {
		t.Errorf("Ookla off: %d %s", code, b)
	}
	config.SaveConfigSet(cfgPath, map[string]string{"SPEEDTEST_OOKLA": "on", "SPEEDTEST_PROVIDER": "cloudflare", "SPEEDTEST_OOKLA_ACCEPT": "on", "SPEEDTEST_OOKLA_SERVER": "12345"}, false)
	time.Sleep(10 * time.Millisecond)
	c := providers()
	if len(c.Providers) != 2 || c.Default != "cloudflare" {
		t.Fatalf("installed: %+v", c)
	}
	if o := c.Providers[1]; o.ID != "ookla" || o.Ookla.Version != "1.2.0.84" || !o.Accept || o.Server != "12345" {
		t.Errorf("installed: %+v %+v", o, o.Ookla)
	}
	if code, _, b := ServeInProcess(h, "POST", "/app/speedtest", []byte(`{"mode":"quick","provider":"ookla"}`)); code != 409 || !strings.Contains(string(b), "no Quick") {
		t.Errorf("a Quick Ookla test: %d %s", code, b)
	}
	if code, _, b := ServeInProcess(h, "POST", "/app/speedtest", []byte(`{"mode":"full","provider":"ookla"}`)); code != 200 {
		t.Fatalf("asking for Ookla: %d %s", code, b)
	}
	entries, _ := os.ReadDir(reqs)
	if len(entries) != 1 {
		t.Fatalf("requests: %v", entries)
	}
	if b, _ := os.ReadFile(filepath.Join(reqs, entries[0].Name())); string(b) != `{"test":"full","provider":"ookla"}` {
		t.Errorf("request: %s", b)
	}
}

// Settings links to the same terms the CLI's messages name.
func TestOoklaTermsLinks(t *testing.T) {
	b, err := webFiles.ReadFile("settings.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{engine.OoklaEULAURL, engine.OoklaTermsURL, engine.OoklaPrivacyURL} {
		if !strings.Contains(string(b), `"`+u+`"`) {
			t.Errorf("settings.js doesn't link to %s", u)
		}
	}
}

// Settings' Check again finds a CLI installed since the last look, without
// waiting for the minute's cache (#78).
func TestOoklaRecheck(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "droptrace.conf")
	config.SaveConfigSet(cfgPath, map[string]string{"LOG_DIR": filepath.Join(dir, "logs"), "SPEEDTEST_OOKLA": "on"}, true)
	h := NewApp(cfgPath).Routes()
	stubOokla(t, engine.OoklaInfo{Problem: "Ookla's Speedtest CLI isn't installed"})
	ooklaInfo() // cached: not installed
	engine.FindOokla = func(context.Context) engine.OoklaInfo {
		return engine.OoklaInfo{Path: "/usr/bin/speedtest", Version: "1.2.0.84"}
	}
	if ooklaInfo().Version != "" {
		t.Fatal("the cache should still say not installed")
	}
	if code, _, _ := ServeInProcess(h, "GET", "/app/settings/ookla", nil); code != 405 {
		t.Errorf("GET: %d", code)
	}
	code, _, b := ServeInProcess(h, "POST", "/app/settings/ookla", nil)
	var got engine.OoklaInfo
	json.Unmarshal(b, &got)
	if code != 200 || got.Version != "1.2.0.84" || ooklaInfo().Version != "1.2.0.84" {
		t.Errorf("Check again: %d %s", code, b)
	}
}

// A speed test while Re-measure measures skews it, so it measures again, as
// the monitor's own baseline does (#75).
func TestRemeasureAgainAfterSpeedTest(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	cfgPath := filepath.Join(dir, "droptrace.conf")
	config.SaveConfigSet(cfgPath, map[string]string{"LOG_DIR": logs}, true)
	runs := 0
	MeasureRunner = func(ctx context.Context, cfg *config.Config, old *analyser.Baseline, progress func(float64, string)) (*analyser.Baseline, error) {
		runs++
		progress(0.5, "pinging")
		switch runs {
		case 1: // a test from the terminal, ending as the first try starts
			os.MkdirAll(logs, 0o755)
			analyser.AppendSpeedTest(logs, &logstore.SpeedResult{At: time.Now().Unix() - 1, Secs: 1, Mode: "quick"})
			time.Sleep(1100 * time.Millisecond) // the second try starts after it
		case 5:
			return nil, context.Canceled
		}
		return &analyser.Baseline{Measured: int64(runs)}, nil
	}
	defer func() { MeasureRunner = engine.MeasureBaseline }()
	h := NewApp(cfgPath).Routes()
	ServeInProcess(h, "POST", "/app/remeasure", nil)
	var j map[string]any
	for i := 0; i < 150 && j["state"] != "done"; i++ {
		time.Sleep(20 * time.Millisecond)
		_, _, b := ServeInProcess(h, "GET", "/app/remeasure", nil)
		json.Unmarshal(b, &j)
	}
	if j["state"] != "done" || runs != 2 {
		t.Fatalf("measured %d times, want 2 (again after the speed test): %v", runs, j)
	}
	if note, _ := j["note"].(string); !strings.HasPrefix(note, "measuring again") {
		t.Errorf("note %q doesn't say it measured again", note)
	}
}
