package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestWizardMarker(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	h := newApp(filepath.Join(t.TempDir(), "droptrace.conf")).routes()
	get := func() map[string]any {
		_, _, b := serveInProcess(h, "GET", "/app/wizard", nil)
		var m map[string]any
		json.Unmarshal(b, &m)
		return m
	}
	if get()["show"] != true {
		t.Fatal("the wizard should show the first time")
	}
	serveInProcess(h, "POST", "/app/wizard", []byte(`{"done":true}`))
	if get()["show"] != false {
		t.Fatal("the wizard should not show again once done")
	}
}

func TestRemeasureJobAndSave(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "droptrace.conf")
	saveConfigSet(cfgPath, map[string]string{"LOG_DIR": filepath.Join(dir, "logs")}, true)
	measureRunner = func(ctx context.Context, cfg *Config, old *Baseline, progress func(float64, string)) (*Baseline, error) {
		progress(0.5, "pinging")
		return &Baseline{Measured: 1, Probes: map[string]ProbeBase{"internet": {Kind: "internet", Median: 12}}}, nil
	}
	defer func() { measureRunner = measureBaseline }()
	a := newApp(cfgPath)
	h := a.routes()
	serveInProcess(h, "POST", "/app/remeasure", nil)
	var j map[string]any
	for i := 0; i < 50; i++ {
		_, _, b := serveInProcess(h, "GET", "/app/remeasure", nil)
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
	if code := cmdSaveRecord(cfgPath, "save-baseline", []string{base64.RawURLEncoding.EncodeToString(raw)}); code != applyOK {
		t.Fatalf("save-baseline: code %d", code)
	}
	if bl, err := loadBaseline(filepath.Join(dir, "logs")); err != nil || bl.Probes["internet"].Median != 12 {
		t.Fatalf("saved baseline: %+v %v", bl, err)
	}
	if code := cmdSaveRecord(cfgPath, "save-baseline", []string{"not-base64!"}); code != applyInvalid {
		t.Errorf("bad input gave code %d", code)
	}
}
