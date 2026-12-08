package analyser

import (
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The floors keep a quiet, fast connection's limits sensible, and slow
// pinging measures for longer (enough pings per target), up to 30 minutes.
func TestBaselineLimitsAndLength(t *testing.T) {
	if h, s, _ := Limits(4, 5, 0.5); h != 40 || s != 100 {
		t.Errorf("fast line: high %v severe %v, want 40 and 100", h, s)
	}
	if h, s, _ := Limits(30, 60, 2); h != 90 || s != 225 {
		t.Errorf("busy line: high %v severe %v, want 90 and 225", h, s)
	}
	cfg, _ := config.BuildConfig(nil, false)
	for every, want := range map[time.Duration]time.Duration{time.Second: 5 * time.Minute, 2 * time.Second: 500 * time.Second, 10 * time.Second: 30 * time.Minute} {
		cfg.PingEvery = every
		if got := BaselineFor(cfg); got != want {
			t.Errorf("pinging every %v: measures %v, want %v", every, got, want)
		}
	}
}

func TestBaselineFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadBaseline(dir); err == nil {
		t.Error("no file yet")
	}
	bl := &Baseline{Measured: 5, Probes: map[string]ProbeBase{"internet": {Name: "internet", Kind: "internet", Median: 9, High: 29, Severe: 72.5}}}
	if err := SaveBaseline(dir, bl); err != nil {
		t.Fatal(err)
	}
	got, err := LoadBaseline(dir)
	if err != nil || got.Probes["internet"].High != 29 || !strings.Contains(got.Describe(), "internet") {
		t.Errorf("%+v %v", got, err)
	}
}
