// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"os"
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

// A baseline saved by an administrator (save-baseline, as root) never writes
// through a link the service's user planted in its logs folder (#30).
func TestSaveBaselineRefusesLinks(t *testing.T) {
	dir := t.TempDir()
	victim := dir + "/victim"
	os.WriteFile(victim, []byte("keep"), 0o600)
	logs := dir + "/logs"
	os.Mkdir(logs, 0o750)
	if err := os.Symlink(victim, BaselinePath(logs)+".tmp"); err != nil {
		t.Skip("no symlinks here")
	}
	os.Symlink(victim, BaselinePath(logs))
	if err := SaveBaseline(logs, &Baseline{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("a link was followed: %q", b)
	}
	if bl, err := LoadBaseline(logs); err != nil || bl == nil {
		t.Fatalf("baseline not written: %v", err)
	}
	os.Mkdir(dir+"/real", 0o750)
	os.Symlink(dir+"/real", dir+"/linked")
	if err := SaveBaseline(dir+"/linked", &Baseline{}); os.Geteuid() != 0 && err == nil {
		t.Error("saved into a linked logs folder")
	}
}
