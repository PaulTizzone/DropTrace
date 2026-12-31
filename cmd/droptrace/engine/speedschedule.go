// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// Scheduled speed tests (#162): with SPEEDTEST_SCHEDULE on, the monitor runs
// a speed test by itself at each of SPEEDTEST_TIMES. Each starts at a random
// point in the 10 minutes after its time, so computers with the same times
// don't all test at once. One due during a dropout, or while this computer
// is using the connection, would measure that instead of the line, so it
// waits, up to 30 minutes, and is then given up on, with a line in the
// system log and the raw log saying why.
//
// A time that passes while the monitor isn't running, or the computer is
// asleep, has no line: nothing was there to run it.

const (
	speedSpread  = 10 * time.Minute // a test starts within this of its time
	speedPatient = 30 * time.Minute // and waits this long after that
	speedSettle  = time.Minute      // after a dropout, a start or a sleep
	speedTick    = 5 * time.Second
	speedAsleep  = 30 * time.Second // a gap this long between looks: the computer slept
	trafficStale = 30 * time.Second // traffic older than this says nothing about now
)

// speedDue is one scheduled test: its time of day, and when it starts.
type speedDue struct {
	slot  time.Time // 19:30 today
	start time.Time // the random point after it
}

func (d speedDue) at() string { return d.slot.Format("15:04") }

// nextSpeedDue is the first of the times (minutes after midnight) after
// after. spread is how long after its time it starts.
func nextSpeedDue(times []int, after time.Time, spread time.Duration) speedDue {
	for day := range 2 {
		for _, min := range times {
			slot := time.Date(after.Year(), after.Month(), after.Day()+day, 0, min, 0, 0, after.Location())
			if slot.After(after) {
				return speedDue{slot, slot.Add(spread)}
			}
		}
	}
	return speedDue{}
}

// speedSchedule decides when to start the next test. step runs every few
// seconds; everything it needs to know comes in, so tests can drive it.
type speedSchedule struct {
	times  []int
	spread func() time.Duration
	ran    func(at string, since time.Time) bool // a test for this time is saved already

	due      speedDue
	last     time.Time // the last look
	trouble  time.Time // the last thing that upsets a measurement
	troubled string    // and what it was
	waiting  string    // why the test that's due hasn't started
}

// speedNow is what a look at the monitor found.
type speedNow struct {
	down    bool   // the connection is down
	flapped bool   // or went down since the last look
	busy    string // another reason not to test now, or ""
}

// step says to start the test for due ("start"), that it's given up on
// ("skip", with why), or nothing.
func (s *speedSchedule) step(now time.Time, n speedNow) (do string, due speedDue, why string) {
	switch {
	case s.last.IsZero():
		s.trouble, s.troubled = now, "the monitor had only just started"
		// A time from just before the start still counts, unless its test ran
		// before a restart.
		s.due = nextSpeedDue(s.times, now.Add(-speedSpread), s.spread())
		if !s.due.slot.After(now) && s.ran != nil && s.ran(s.due.at(), s.due.slot) {
			s.due = nextSpeedDue(s.times, now, s.spread())
		}
	case now.Sub(s.last) > speedAsleep || now.Before(s.last.Add(-speedAsleep)):
		s.trouble, s.troubled = now, "the computer had only just woken up, or its clock changed"
		if s.due.start.Add(speedPatient).Before(now) || s.due.slot.Sub(now) > 25*time.Hour {
			s.due = nextSpeedDue(s.times, now.Add(-speedSpread), s.spread())
			s.waiting = ""
		}
	}
	s.last = now
	if n.down || n.flapped {
		s.trouble, s.troubled = now, "the internet connection had only just come back"
	}
	if s.due.slot.IsZero() || now.Before(s.due.start) {
		return "", speedDue{}, ""
	}
	switch {
	case n.down:
		s.waiting = "the internet connection was down"
	case now.Sub(s.trouble) < speedSettle:
		s.waiting = s.troubled
	default:
		s.waiting = n.busy
	}
	due = s.due
	switch {
	case s.waiting == "":
		do = "start"
	case now.Sub(due.start) >= speedPatient:
		do, why = "skip", s.waiting
	default:
		return "", speedDue{}, ""
	}
	s.next()
	return do, due, why
}

// next moves on to the time after this one. A test that waited can run past
// the next time's start: that one then starts straight after it.
func (s *speedSchedule) next() {
	s.due, s.waiting = nextSpeedDue(s.times, s.due.slot, s.spread()), ""
}

// speedBusy says the adapter's traffic is too much to test beside, or "".
// Heavy is a tenth of the fastest speed measured each way, and never under 1
// Mbps; before anything's been measured, 2 Mbps.
func speedBusy(t Traffic, now time.Time, tests []*logstore.SpeedResult) string {
	if t.At.IsZero() || now.Sub(t.At) > trafficStale || t.At.After(now.Add(trafficStale)) {
		return ""
	}
	in, out := 2.0, 2.0
	if len(tests) > 0 {
		in, out = 1, 1
		for _, r := range tests {
			in, out = max(in, r.DownMbps/10), max(out, r.UpMbps/10)
		}
	}
	if t.In < in && t.Out < out {
		return ""
	}
	return fmt.Sprintf("this computer was using the network (%s in, %s out)", human.Mbps(t.In, false), human.Mbps(t.Out, false))
}

// Traffic is the busiest adapter's traffic over the last 10 seconds, in
// Mbps, for the scheduled speed tests.
type Traffic struct {
	At      time.Time
	In, Out float64
}

// noteTraffic keeps the latest traffic.
func (m *Monitor) noteTraffic(now time.Time, list []logstore.Traffic) {
	if len(list) == 0 {
		return
	}
	t := Traffic{At: now}
	for _, a := range list {
		t.In, t.Out = max(t.In, a.In), max(t.Out, a.Out)
	}
	m.Mu.Lock()
	m.traffic = t
	m.Mu.Unlock()
}

// speedLoop runs the scheduled speed tests until ctx ends, and stops one
// that's running then. It closes ended last, so the monitor's own last lines
// come after it.
func (m *Monitor) speedLoop(ctx context.Context, ended chan<- struct{}) {
	defer close(ended)
	s := &speedSchedule{
		times:  m.Cfg.SpeedTimes,
		spread: func() time.Duration { return rand.N(speedSpread) }, // #nosec G404 -- only spreads the load
		ran: func(at string, since time.Time) bool {
			for _, r := range analyser.LoadSpeedTests(m.Cfg.LogDir) {
				if r.Scheduled == at && r.At >= since.Unix() {
					return true
				}
			}
			return false
		},
	}
	m.Mu.RLock()
	dropN := m.dropN
	m.Mu.RUnlock()
	tk := time.NewTicker(speedTick)
	defer tk.Stop()
	for {
		now := time.Now()
		var n speedNow
		m.Mu.RLock()
		n.down, n.flapped, dropN = m.Inet.Down(), m.dropN != dropN, m.dropN
		traffic, measuring := m.traffic, m.Coll != nil
		m.Mu.RUnlock()
		if !now.Before(s.due.start) { // only worth working out when a test is due
			switch {
			case m.Speed.Status().State == "running":
				n.busy = "another speed test was running"
			case measuring:
				n.busy = "the connection's normal was being measured"
			default:
				n.busy = speedBusy(traffic, now, analyser.LoadSpeedTests(m.Cfg.LogDir))
			}
		}
		switch do, due, why := s.step(now, n); do {
		case "start":
			m.startScheduled(due)
		case "skip":
			m.speedMissed(now, logstore.SpeedMissed{Scheduled: due.at(), Why: why}, nil)
		}
		select {
		case <-ctx.Done():
			if st := m.Speed.Status(); st.Scheduled != "" && st.State == "running" {
				m.Speed.Stop()
			}
			return
		case <-tk.C:
		}
	}
}

// startScheduled starts the test for due.
func (m *Monitor) startScheduled(due speedDue) {
	test, provider := "quick", m.Cfg.SpeedProvider
	if m.Cfg.SpeedFull {
		test = "full"
	}
	if provider == "ookla" {
		provider = "cloudflare" // Ookla's has no data limit
	}
	ok := m.Speed.start(strconv.FormatInt(time.Now().UnixNano(), 16), test, provider, due.at(), func(err error) {
		if err != nil {
			m.speedMissed(time.Now(), logstore.SpeedMissed{Scheduled: due.at(), Started: true, Why: speedFailWhy(err)}, err)
		}
	})
	if !ok {
		m.speedMissed(time.Now(), logstore.SpeedMissed{Scheduled: due.at(), Why: "another speed test was running"}, nil)
	}
}

// speedMissed writes that a scheduled test gave no result: in the raw log,
// which the report counts them from, and in the system log, with the whole
// error when there is one.
func (m *Monitor) speedMissed(t time.Time, miss logstore.SpeedMissed, err error) {
	what := "wasn't run"
	if miss.Started {
		what = "didn't finish"
	}
	why := miss.Why
	if err != nil && !errors.Is(err, context.Canceled) {
		why += ": " + err.Error()
	}
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Store.Raw(t, logstore.SpeedMissedLine(miss))
	m.Systemf(t, "NOTE the speed test scheduled for %s %s: %s", miss.Scheduled, what, why)
}

// speedFailWhy is a failed test's reason for the raw log, in fixed words.
func speedFailWhy(err error) string {
	var re *refusedError
	var se *speedStatusError
	switch {
	case errors.Is(err, context.Canceled):
		return "it was stopped"
	case errors.As(err, &re), refused(err):
		return "the speed test server refused to send or take more data"
	case errors.As(err, &se):
		return "the speed test server answered with an error"
	case errors.Is(err, errSpeedReach):
		return "the speed test server couldn't be reached"
	}
	return "it broke off"
}
