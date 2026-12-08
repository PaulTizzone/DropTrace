package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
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
