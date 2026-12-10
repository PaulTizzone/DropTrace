package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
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
	h := NewApp(filepath.Join(t.TempDir(), "droptrace.conf")).Routes()
	get := func() map[string]any {
		_, _, b := ServeInProcess(h, "GET", "/app/wizard", nil)
		var m map[string]any
		json.Unmarshal(b, &m)
		return m
	}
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
	engine.SpeedTestRunner = func(ctx context.Context, quick bool, _ string, progress func(engine.SpeedProgress)) (*logstore.SpeedResult, error) {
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

	// It does.
	var saved int
	s := engine.NewSpeedTests("", func(*logstore.SpeedResult) error { saved++; return nil })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go engine.WatchSpeedRequests(ctx, s, reqs, logDir)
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
