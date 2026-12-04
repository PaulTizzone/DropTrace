package main

import (
	"testing"
	"time"
)

// With PING_EVERY under a second, a second only counts as answered if every
// ping in it was; over a second, empty seconds don't count either way.
func TestRecordSubSecond(t *testing.T) {
	p := &probe{}
	p.record(100, true, 10)
	p.record(100, false, 0)
	p.record(101, false, 0)
	p.record(101, true, 10)
	p.record(102, true, 10)
	p.record(102, true, 10)
	if r, n := p.rate(100, 103); n != 3 || r < 0.33 || r > 0.34 {
		t.Errorf("rate = %v over %d seconds, want 1/3 over 3", r, n)
	}
	q := &probe{}
	q.record(200, true, 10)
	q.record(202, false, 0)
	if r, n := q.rate(200, 204); n != 2 || r != 0.5 {
		t.Errorf("rate = %v over %d, want 0.5 over 2 (gaps between pings don't count)", r, n)
	}
}

func TestMinSent(t *testing.T) {
	for every, want := range map[time.Duration]int{500 * time.Millisecond: 60, time.Second: 30, 2 * time.Second: 15, 60 * time.Second: 3} {
		m := &Monitor{cfg: &Config{PingEvery: every}}
		if got := m.minSent(); got != want {
			t.Errorf("PING_EVERY %v: minSent %d, want %d", every, got, want)
		}
	}
}
