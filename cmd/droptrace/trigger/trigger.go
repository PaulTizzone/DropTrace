// SPDX-License-Identifier: GPL-3.0-or-later

// Package trigger is the dropout rule the engine and the analyser share
// (docs/log-format.md): which ping rounds count, and when rounds in a row
// with no answer make a dropout. The engine uses it to decide when to measure
// more (the traceroute and the TCP checks every 2 s); the analyser runs the
// same code over the raw log's PING lines, so its dropouts are the ones the
// engine's trigger lines record.
package trigger

import "time"

// GraceAfterPause is how long misses aren't counted after the computer wakes
// up, or after no rounds ran for a while, unless a target answers sooner:
// Wi-Fi often needs a few seconds to reconnect.
const GraceAfterPause = 60 * time.Second

// GapAfter is how long with no rounds counts as a pause (the computer slept
// without saying so, or the monitor was held up): 30 seconds, or 5 rounds
// when PING_EVERY is longer than 6 seconds.
func GapAfter(every time.Duration) time.Duration { return max(30*time.Second, 5*every) }

// Pause decides which rounds count: none while the computer sleeps, and after
// it wakes or after a gap, none that miss until a target answers, for up to
// GraceAfterPause. The zero value is ready to use (with Every 0, a gap is 30
// seconds).
type Pause struct {
	Every   time.Duration // PING_EVERY
	sleptAt time.Time     // when the computer went to sleep (zero while awake)
	last    time.Time     // the last round, while awake
	grace   time.Time     // waiting for the network until this time (zero when not)
}

// Outcome is what a round means.
type Outcome struct {
	Counts bool          // the round counts towards dropouts and the time down
	Gap    time.Duration // no rounds ran for this long before it (see Pause.Gap)
	Back   bool          // a target answered while waiting for the network after a pause
}

// Asleep says whether the computer is asleep.
func (p *Pause) Asleep() bool { return !p.sleptAt.IsZero() }

// Waiting says whether misses aren't being counted yet after a pause.
func (p *Pause) Waiting() bool { return !p.grace.IsZero() }

// Last is the last round before now, while awake: what was still down then is
// counted up to it when there's a pause (#125).
func (p *Pause) Last() time.Time { return p.last }

// Gap is how long no rounds had run at t, when that's long enough to be a
// pause, or 0. Like Sleep, it ends a dropout already going: nothing was
// measured in it.
func (p *Pause) Gap(t time.Time) time.Duration {
	if p.Asleep() || p.last.IsZero() || t.Sub(p.last) <= GapAfter(p.Every) {
		return 0
	}
	return t.Sub(p.last)
}

// Sleep is the computer going to sleep. It's false when it was already asleep.
func (p *Pause) Sleep(t time.Time) bool {
	if p.Asleep() {
		return false
	}
	p.sleptAt = t
	return true
}

// Resume is the computer waking up: how long it slept, and false when it
// wasn't asleep.
func (p *Pause) Resume(t time.Time) (time.Duration, bool) {
	if !p.Asleep() {
		return 0, false
	}
	d := t.Sub(p.sleptAt)
	p.sleptAt = time.Time{}
	p.grace, p.last = t.Add(GraceAfterPause), t
	return d, true
}

// Round is a round of pings at t: anyTarget is whether any internet target
// (IPv4 or IPv6) answered in it.
func (p *Pause) Round(t time.Time, anyTarget bool) Outcome {
	var o Outcome
	if p.Asleep() {
		return o // rounds that slip through while the computer goes to sleep
	}
	if o.Gap = p.Gap(t); o.Gap > 0 {
		p.grace = t.Add(GraceAfterPause)
	}
	p.last = t
	if p.Waiting() {
		if !anyTarget && t.Before(p.grace) {
			return o
		}
		o.Back = anyTarget
		p.grace = time.Time{}
	}
	o.Counts = true
	return o
}

// Streak follows something that should answer each round: the internet (any
// of its targets), IPv6, or one probe. After After counted rounds in a row
// with no answer it's down, from the first of them, until a round with an
// answer. EVENT_DROPOUT (DropAfter) is After for all of them.
type Streak struct {
	After int
	n     int       // rounds in a row with no answer
	first time.Time // the first of them
	down  bool
}

// Round is a counted round: ok is whether it answered. started is true on
// the round that makes it down, ended on the first answer after that.
func (s *Streak) Round(t time.Time, ok bool) (started, ended bool) {
	if ok {
		ended = s.down
		s.n, s.down = 0, false
		return false, ended
	}
	if s.n == 0 {
		s.first = t
	}
	s.n++
	if !s.down && s.n >= max(1, s.After) {
		s.down = true
		return true, false
	}
	return false, false
}

// Down says whether it's down.
func (s *Streak) Down() bool { return s.down }

// Since is when the first round with no answer was: the start of the
// dropout while it's down.
func (s *Streak) Since() time.Time { return s.first }

// Missed is how many rounds in a row had no answer.
func (s *Streak) Missed() int { return s.n }

// Forget drops the misses that haven't made it down yet. A dropout already
// going carries on.
func (s *Streak) Forget() {
	if !s.down {
		s.n = 0
	}
}

// Clear ends it without an answer: when the monitor stops or pauses (the
// computer sleeps, or no rounds run), or when a target that was down on its
// own is taken into a dropout of every target.
func (s *Streak) Clear() { s.n, s.down = 0, false }
