// SPDX-License-Identifier: GPL-3.0-or-later

package trigger

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC)

func sec(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }

// A dropout starts on the After'th round in a row with no answer, dated from
// the first of them, and ends on the first answer.
func TestStreak(t *testing.T) {
	s := Streak{After: 2}
	if st, _ := s.Round(sec(0), false); st || s.Down() {
		t.Fatal("down after one missed round")
	}
	if st, _ := s.Round(sec(1), false); !st || !s.Down() || !s.Since().Equal(sec(0)) || s.Missed() != 2 {
		t.Fatalf("second missed round: started %v, down %v, since %v, missed %d", st, s.Down(), s.Since(), s.Missed())
	}
	if st, en := s.Round(sec(2), false); st || en || s.Missed() != 3 {
		t.Fatal("a third miss starts nothing new")
	}
	if _, en := s.Round(sec(3), true); !en || s.Down() || !s.Since().Equal(sec(0)) {
		t.Fatalf("the answer should end it, keeping its start: ended %v, down %v, since %v", en, s.Down(), s.Since())
	}
	if _, en := s.Round(sec(4), true); en {
		t.Fatal("ended twice")
	}
	// A miss between answers is not a dropout.
	s.Round(sec(5), false)
	s.Round(sec(6), true)
	if st, _ := s.Round(sec(7), false); st {
		t.Fatal("misses that aren't in a row made a dropout")
	}
}

// Forget drops misses that haven't made a dropout, and keeps one going.
func TestStreakForget(t *testing.T) {
	s := Streak{After: 3}
	s.Round(sec(0), false)
	s.Round(sec(1), false)
	s.Forget()
	if st, _ := s.Round(sec(2), false); st {
		t.Fatal("misses before a pause still counted")
	}
	s.Round(sec(3), false)
	s.Round(sec(4), false)
	if !s.Down() {
		t.Fatal("not down after three misses")
	}
	s.Forget()
	if !s.Down() || !s.Since().Equal(sec(2)) {
		t.Fatal("Forget ended a dropout already going")
	}
	s.Clear()
	if s.Down() || s.Missed() != 0 {
		t.Fatal("Clear left it down")
	}
}

// Rounds while asleep don't count; after waking, misses don't count until a
// target answers or a minute passes.
func TestPauseSleep(t *testing.T) {
	p := Pause{Every: time.Second}
	if o := p.Round(sec(0), true); !o.Counts || o.Gap != 0 {
		t.Fatalf("first round: %+v", o)
	}
	if !p.Sleep(sec(1)) || p.Sleep(sec(2)) {
		t.Fatal("Sleep should report only the first notice")
	}
	if o := p.Round(sec(2), false); o.Counts {
		t.Fatal("a round while asleep counted")
	}
	d, ok := p.Resume(sec(601))
	if !ok || d != 600*time.Second || !p.Waiting() {
		t.Fatalf("resume: %v %v, waiting %v", d, ok, p.Waiting())
	}
	if _, ok := p.Resume(sec(602)); ok {
		t.Fatal("resumed twice")
	}
	for i := 602; i < 620; i++ {
		if o := p.Round(sec(i), false); o.Counts || o.Gap != 0 {
			t.Fatalf("a miss while reconnecting counted: %+v", o)
		}
	}
	if o := p.Round(sec(620), true); !o.Counts || !o.Back || p.Waiting() {
		t.Fatalf("the first answer after waking: %+v", o)
	}
	if o := p.Round(sec(621), false); !o.Counts || o.Back {
		t.Fatalf("misses count again once the network is back: %+v", o)
	}
}

// The wait for the network ends after a minute even if nothing answers.
func TestPauseGraceEnds(t *testing.T) {
	p := Pause{Every: time.Second}
	p.Sleep(sec(0))
	p.Resume(sec(10))
	for i := 10; i < 70; i++ {
		if o := p.Round(sec(i), false); o.Counts {
			t.Fatal("counted inside the minute")
		}
	}
	if o := p.Round(sec(70), false); !o.Counts || o.Back || p.Waiting() {
		t.Fatalf("after the minute: %+v", o)
	}
}

// A gap with no rounds (a sleep the system didn't announce, or the monitor
// held up) is treated like waking up.
func TestPauseGap(t *testing.T) {
	p := Pause{Every: time.Second}
	p.Round(sec(0), true)
	if o := p.Round(sec(30), false); !o.Counts || o.Gap != 0 {
		t.Fatalf("30 seconds is not a gap yet: %+v", o)
	}
	if p.Gap(sec(60)) != 0 || p.Gap(sec(61)) != 31*time.Second || !p.Last().Equal(sec(30)) {
		t.Fatalf("the gap before the round: %s, last %s", p.Gap(sec(61)), p.Last())
	}
	o := p.Round(sec(61), false)
	if o.Counts || o.Gap != 31*time.Second || !p.Waiting() {
		t.Fatalf("a 31-second gap: %+v", o)
	}
	// Slow rounds: the gap is 5 rounds.
	q := Pause{Every: 10 * time.Second}
	q.Round(sec(0), true)
	if o := q.Round(sec(50), true); o.Gap != 0 {
		t.Fatalf("5 rounds of 10 s is not a gap yet: %+v", o)
	}
	if o := q.Round(sec(101), true); o.Gap == 0 || !o.Counts || !o.Back {
		t.Fatalf("51 s with PING_EVERY 10s is a gap, and an answer ends the wait: %+v", o)
	}
}
