// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func TestParseSpeedRequest(t *testing.T) {
	for in, want := range map[string]SpeedRequest{
		`{"test":"quick"}`:                        {Test: "quick"}, // SPEEDTEST_PROVIDER's
		`{"test":"Full","provider":"Cloudflare"}`: {Test: "full", Provider: "cloudflare"},
		`{"test":"stop"}`:                         {Test: "stop"},
		// A server address, or anything else, is never taken from a request.
		`{"test":"full","server":"https://example.net","url":"x"}`: {Test: "full"},
		`{"test":"full","provider":"librespeed"}`:                  {Test: "full", Provider: "librespeed"},
	} {
		if got, err := ParseSpeedRequest([]byte(in)); err != nil || got != want {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, in := range []string{``, `{`, `{"test":"huge"}`, `{"test":"full","provider":"example"}`, `"full"`} {
		if _, err := ParseSpeedRequest([]byte(in)); err == nil {
			t.Errorf("%s was accepted", in)
		}
	}
}

// fakeSpeed stands in for the network test until release is closed.
func fakeSpeed(t *testing.T) (release chan struct{}) {
	release = make(chan struct{})
	old := SpeedTestRunner
	SpeedTestRunner = func(ctx context.Context, o SpeedOptions, progress func(SpeedProgress)) (*logstore.SpeedResult, error) {
		progress(SpeedProgress{Phase: "download", Mbps: 50, Frac: 0.5})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
		}
		mode := "full"
		if o.Quick {
			mode = "quick"
		}
		return &logstore.SpeedResult{At: time.Now().Unix(), Mode: mode, DownMbps: 95, UpMbps: 38, Server: "SYD"}, nil
	}
	t.Cleanup(func() { SpeedTestRunner = old })
	return release
}

func waitStatus(t *testing.T, logDir string, ok func(*SpeedStatus) bool) *SpeedStatus {
	t.Helper()
	var st *SpeedStatus
	for i := 0; i < 100; i++ {
		if s, err := ReadSpeedStatus(logDir); err == nil {
			st = s
			if ok(s) {
				return s
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("status: %+v", st)
	return nil
}

// The service takes a request, runs the test, records it and says so in the
// status file; a second request while one runs is ignored, and stop stops it.
func TestSpeedRequests(t *testing.T) {
	reqs, logDir := t.TempDir(), t.TempDir()
	release := fakeSpeed(t)
	var mu sync.Mutex
	var saved []*logstore.SpeedResult
	s := NewSpeedTests(&config.Config{SpeedProvider: "cloudflare"}, func(r *logstore.SpeedResult) error {
		mu.Lock()
		saved = append(saved, r)
		mu.Unlock()
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchSpeedRequests(ctx, s, reqs, logDir, nil)

	id, err := RequestSpeedTest(reqs, "quick", "cloudflare")
	if err != nil {
		t.Fatal(err)
	}
	st := waitStatus(t, logDir, func(s *SpeedStatus) bool { return s.ID == id && s.State == "running" && s.Phase == "download" })
	if st.Test != "quick" || st.Mbps != 50 {
		t.Errorf("running: %+v", st)
	}
	RequestSpeedTest(reqs, "full", "cloudflare") // ignored while the first runs
	time.Sleep(700 * time.Millisecond)
	if st, _ := ReadSpeedStatus(logDir); st.ID != id {
		t.Errorf("a second request took over: %+v", st)
	}
	close(release)
	st = waitStatus(t, logDir, func(s *SpeedStatus) bool { return s.State == "done" })
	if st.ID != id || !st.Saved || st.Result == nil || st.Result.Provider != "Cloudflare" {
		t.Errorf("done: %+v", st)
	}
	mu.Lock()
	if len(saved) != 1 || saved[0].Mode != "quick" || saved[0].Provider != "Cloudflare" {
		t.Errorf("saved: %+v", saved)
	}
	mu.Unlock()
	if left, _ := os.ReadDir(reqs); len(left) != 0 {
		t.Errorf("requests left: %v", left)
	}

	// Stop.
	fakeSpeed(t)
	id, _ = RequestSpeedTest(reqs, "full", "cloudflare")
	waitStatus(t, logDir, func(s *SpeedStatus) bool { return s.ID == id && s.State == "running" })
	RequestSpeedTest(reqs, "stop", "cloudflare")
	waitStatus(t, logDir, func(s *SpeedStatus) bool { return s.ID == id && s.State == "stopped" })
	mu.Lock()
	if len(saved) != 1 {
		t.Errorf("a stopped test was saved: %+v", saved)
	}
	mu.Unlock()
}

// A request for a provider that's turned off fails, naming the setting, and
// runs nothing (#60): what Settings hides can't be run.
func TestSpeedRequestProviderOff(t *testing.T) {
	reqs, logDir := t.TempDir(), t.TempDir()
	ran := false
	old := SpeedTestRunner
	SpeedTestRunner = func(context.Context, SpeedOptions, func(SpeedProgress)) (*logstore.SpeedResult, error) {
		ran = true
		return &logstore.SpeedResult{}, nil
	}
	t.Cleanup(func() { SpeedTestRunner = old })
	s := NewSpeedTests(&config.Config{SpeedProvider: "cloudflare", SpeedServer: "https://speed.example.com/"}, func(*logstore.SpeedResult) error { return nil })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchSpeedRequests(ctx, s, reqs, logDir, nil)
	for _, c := range [][2]string{{"librespeed", "SPEEDTEST_LIBRESPEED"}, {"ookla", "SPEEDTEST_OOKLA"}} {
		id, _ := RequestSpeedTest(reqs, "full", c[0])
		st := waitStatus(t, logDir, func(s *SpeedStatus) bool { return s.ID == id && s.State == "failed" })
		if !strings.Contains(st.Error, c[1]) {
			t.Errorf("%s: %+v", c[0], st)
		}
	}
	if ran {
		t.Error("a test ran")
	}
}

// Requests that aren't plain, recent, short files are deleted unread.
func TestSpeedRequestsRefused(t *testing.T) {
	reqs := t.TempDir()
	good := func(name string) string { return filepath.Join(reqs, name) }
	body := []byte(`{"test":"full"}`)
	name := func(c byte) string { return strings.Repeat(string(c), 32) + ".json" }

	victim := filepath.Join(t.TempDir(), "victim.json")
	os.WriteFile(victim, body, 0o644)
	linked := os.Symlink(victim, good(name('a'))) == nil
	os.WriteFile(good(name('b')), body, 0o644)
	old := time.Now().Add(-2 * time.Minute)
	os.Chtimes(good(name('b')), old, old)
	os.WriteFile(good(name('c')), append([]byte(`{"test":"full","x":"`+strings.Repeat("x", 300)), `"}`...), 0o644)
	os.WriteFile(good("not-a-request.json"), body, 0o644)
	os.Mkdir(good(name('d')), 0o755)
	os.WriteFile(good(name('e')), []byte(`{"test":"quick","provider":"cloudflare"}`), 0o644)

	got := takeRequests(reqs, time.Now(), map[string]bool{})
	if len(got) != 1 || got[0].ID != strings.Repeat("e", 32) || got[0].Test != "quick" {
		t.Errorf("taken: %+v", got)
	}
	if left, _ := os.ReadDir(reqs); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != string(body) {
		t.Errorf("the link's target was touched: %q %v", b, err)
	}
	if !linked {
		t.Log("no symlinks here: the link case wasn't tried")
	}
}

// A status file that says running but stopped being written is a test that
// ended with the service.
func TestSpeedStatusStale(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(SpeedStatus{ID: "x", State: "running", Now: time.Now().Add(-time.Minute).Unix()})
	os.WriteFile(filepath.Join(dir, config.SpeedStatus), b, 0o640)
	if st, err := ReadSpeedStatus(dir); err != nil || st.State != "failed" || st.Error == "" {
		t.Errorf("%+v %v", st, err)
	}
}

// The monitor records a result in its own logs: the raw log, the events log
// and speedtests.json.
func TestMonitorRecordsSpeedTest(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.BuildConfig(map[string]string{"LOG_DIR": dir}, true)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := logstore.NewStore(dir)
	defer store.Close()
	m := NewMonitor(cfg, store, nil)
	release := fakeSpeed(t)
	close(release)
	m.Speed.Start("abc", "full", "cloudflare")
	var st SpeedStatus
	for i := 0; i < 100 && st.State != "done"; i++ {
		time.Sleep(20 * time.Millisecond)
		st = m.Speed.Status()
	}
	if !st.Saved {
		t.Fatalf("%+v", st)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, logstore.FilePrefix+time.Now().Format("2006-01-02")+logstore.RawExt))
	if !strings.Contains(string(raw), "SPEEDTEST full test: 95.0 Mbps down") || !strings.Contains(string(raw), "; server Cloudflare SYD") {
		t.Errorf("raw log: %s", raw)
	}
}
