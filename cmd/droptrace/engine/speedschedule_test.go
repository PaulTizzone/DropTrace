// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// schedule drives a speedSchedule from a time of day, looking every 5
// seconds. look says what each look finds; it returns what happened, each
// with its time of day.
func schedule(s *speedSchedule, from string, dur time.Duration, look func(now time.Time) speedNow) []string {
	at, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-08 "+from, time.Local)
	var out []string
	for end := at.Add(dur); at.Before(end); at = at.Add(speedTick) {
		var n speedNow
		if look != nil {
			n = look(at)
		}
		if do, due, why := s.step(at, n); do != "" {
			line := at.Format("15:04") + " " + do + " " + due.at()
			if why != "" {
				line += ": " + why
			}
			out = append(out, line)
		}
	}
	return out
}

func newSchedule(times ...int) *speedSchedule {
	return &speedSchedule{times: times, spread: func() time.Duration { return 4 * time.Minute }}
}

// between says whether now's time of day is from a to b.
func between(now time.Time, a, b string) bool {
	hm := now.Format("15:04")
	return hm >= a && hm < b
}

func TestSpeedSchedule(t *testing.T) {
	down := func(a, b string) func(time.Time) speedNow {
		return func(now time.Time) speedNow { return speedNow{down: between(now, a, b)} }
	}
	busy := func(a, b string) func(time.Time) speedNow {
		return func(now time.Time) speedNow {
			if between(now, a, b) {
				return speedNow{busy: "busy"}
			}
			return speedNow{}
		}
	}
	for _, c := range []struct {
		name string
		s    *speedSchedule
		from string
		dur  time.Duration
		look func(time.Time) speedNow
		want string
	}{
		{"a day", newSchedule(450, 1170), "06:00", 24 * time.Hour, nil, "07:34 start 07:30, 19:34 start 19:30"},
		{"waits for a dropout, and a minute after it", newSchedule(450), "07:00", 2 * time.Hour, down("07:20", "07:50"), "07:50 start 07:30"},
		{"given up on", newSchedule(450), "07:00", 2 * time.Hour, down("07:20", "08:20"), "08:04 skip 07:30: the internet connection was down"},
		{"busy", newSchedule(450), "07:00", 2 * time.Hour, busy("07:20", "07:40"), "07:40 start 07:30"},
		{"busy too long", newSchedule(450), "07:00", 2 * time.Hour, busy("07:20", "08:20"), "08:04 skip 07:30: busy"},
		{"the next one straight after a long wait", newSchedule(450, 480), "07:00", 2 * time.Hour, busy("07:20", "08:04"), "08:04 start 07:30, 08:04 start 08:00"},
		{"started just after a time", newSchedule(450), "07:36", time.Hour, nil, "07:37 start 07:30"},
		{"started well after a time", newSchedule(450), "07:45", time.Hour, nil, ""},
	} {
		if got := strings.Join(schedule(c.s, c.from, c.dur, c.look), ", "); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	// A restart doesn't run a time's test twice.
	s := newSchedule(450)
	s.ran = func(at string, since time.Time) bool { return at == "07:30" && since.Format("15:04") == "07:30" }
	if got := schedule(s, "07:36", time.Hour, nil); len(got) != 0 {
		t.Errorf("after a restart: %v", got)
	}

	// Asleep over one time and into the next: the first is left alone, and the
	// second waits a minute for the network.
	s = newSchedule(450, 780)
	schedule(s, "07:00", 10*time.Minute, nil)
	if got := strings.Join(schedule(s, "13:06", time.Hour, nil), ", "); got != "13:07 start 13:00" {
		t.Errorf("after a sleep: %q", got)
	}
}

// Times are the logs' own, over a clock change too.
func TestNextSpeedDueClockChange(t *testing.T) {
	loc, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Skip(err)
	}
	after := time.Date(2026, 10, 3, 20, 0, 0, 0, loc) // the clocks go forward at 2 am
	if got := nextSpeedDue([]int{450, 1170}, after, 0).slot.Format("2006-01-02 15:04 -0700"); got != "2026-10-04 07:30 +1100" {
		t.Errorf("%s", got)
	}
}

func TestSpeedBusy(t *testing.T) {
	now := time.Now()
	tests := []*logstore.SpeedResult{{DownMbps: 95, UpMbps: 18}, {DownMbps: 40, UpMbps: 19}}
	for _, c := range []struct {
		in, out float64
		age     time.Duration
		tests   []*logstore.SpeedResult
		busy    bool
	}{
		{9.4, 1.8, 0, tests, false},
		{9.6, 0, 0, tests, true},
		{0, 2, 0, tests, true},
		{1.9, 1.9, 0, nil, false},
		{0.9, 0.9, 0, []*logstore.SpeedResult{{DownMbps: 4, UpMbps: 1}}, false}, // never under 1 Mbps
		{2.1, 0, 0, nil, true},
		{50, 50, time.Minute, nil, false}, // too old to say
	} {
		if got := speedBusy(Traffic{now.Add(-c.age), c.in, c.out}, now, c.tests); (got != "") != c.busy {
			t.Errorf("%+v: %q", c, got)
		}
	}
	if speedBusy(Traffic{}, now, nil) != "" {
		t.Error("busy with no traffic known")
	}
}

// The monitor's side: a scheduled test is recorded as one, a failed one is
// written in both logs with a fixed reason in the raw log, and Ookla's is
// never used.
func TestScheduledSpeedTest(t *testing.T) {
	m, _, _, _ := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	m.Cfg.SpeedProvider, m.Cfg.SpeedOokla = "ookla", true
	m.Speed = NewSpeedTests(m.Cfg, func(r *logstore.SpeedResult) error { return RecordSpeedTest(m.Store, m.Cfg.LogDir, r) })
	var fail error
	var provider string
	old := SpeedTestRunner
	SpeedTestRunner = func(_ context.Context, o SpeedOptions, _ func(SpeedProgress)) (*logstore.SpeedResult, error) {
		provider = o.Provider
		if fail != nil {
			return nil, fail
		}
		return &logstore.SpeedResult{At: time.Now().Unix(), Mode: "quick", DownMbps: 95, UpMbps: 38}, nil
	}
	t.Cleanup(func() { SpeedTestRunner = old })
	run := func() SpeedStatus {
		m.startScheduled(nextSpeedDue([]int{1170}, time.Now(), 0))
		<-m.Speed.done
		return m.Speed.Status()
	}
	if st := run(); st.State != "done" || st.Scheduled != "19:30" || st.Result.Scheduled != "19:30" || provider != "cloudflare" {
		t.Errorf("status %+v, provider %s", st, provider)
	}
	for _, fail = range []error{
		context.Canceled,
		&reachError{"the speed test server", errors.New("no route to host 192.0.2.1")},
		&refusedError{"Cloudflare", 1, &speedStatusError{429, "429 Too Many Requests"}},
		errors.New("something else"),
	} {
		run()
	}
	m.Store.Close()
	day := filepath.Join(m.Cfg.LogDir, logstore.FilePrefix+time.Now().Format(human.DayFormat))
	raw, _ := os.ReadFile(day + ".log")
	for _, want := range []string{"SPEEDTEST quick test (scheduled 19:30): 95.0 Mbps down", "SPEEDTEST scheduled 19:30 not finished: it was stopped\n",
		"not finished: the speed test server couldn't be reached\n", "not finished: the speed test server refused to send or take more data\n", "not finished: it broke off\n"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the raw log doesn't say %q:\n%s", want, raw)
		}
	}
	sys, _ := filepath.Glob(filepath.Join(m.Cfg.LogDir, "*system*"))
	if len(sys) == 0 {
		t.Fatal("no system log")
	}
	b, _ := os.ReadFile(sys[0])
	if !strings.Contains(string(b), "NOTE the speed test scheduled for 19:30 didn't finish: the speed test server couldn't be reached: couldn't reach the speed test server: no route to host 192.0.2.1") {
		t.Errorf("system log:\n%s", b)
	}
}

// The loop ends with its context, stopping a scheduled test on the way.
func TestSpeedLoopStops(t *testing.T) {
	m, _, _, _ := FakeMonitor(t)
	m.Store, _ = logstore.NewStore(m.Cfg.LogDir)
	defer m.Store.Close()
	m.Cfg.SpeedTimes = []int{0}
	m.Speed = NewSpeedTests(&config.Config{SpeedProvider: "cloudflare"}, func(*logstore.SpeedResult) error { return nil })
	fakeSpeed(t)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go m.speedLoop(ctx, ended)
	m.startScheduled(nextSpeedDue(m.Cfg.SpeedTimes, time.Now(), 0))
	cancel()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("still going")
	}
	if st := m.Speed.Status(); st.State != "stopped" {
		t.Errorf("%+v", st)
	}
}
