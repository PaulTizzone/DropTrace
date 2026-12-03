package main

import (
	"fmt"
	"time"
)

// What the desktop app's tray icon shows, worked out the same way on Windows
// and Linux: the icon, its tooltip, and when to say the internet is back.

// trayWatch remembers enough between refreshes to notice a dropout ending.
type trayWatch struct {
	lastDown  bool
	lastSince int64
}

// trayView is the icon and tooltip for the current status. back is set (to
// the dropout's length) when a dropout of 10 seconds or more has just ended.
func (w *trayWatch) trayView(s *StatusSnapshot, svc string) (state iconState, tip string, back time.Duration) {
	state, tip = iconUp, "DropTrace: connected"
	switch {
	case svc == "not installed":
		state, tip = iconStopped, "DropTrace: the service isn't installed"
	case svc != "running" && svc != "starting":
		state, tip = iconStopped, "DropTrace: the service is "+svc
	case s.Asleep:
		state, tip = iconStopped, "DropTrace: paused while asleep"
	case s.Stale:
		state, tip = iconStopped, "DropTrace: waiting for the service"
	case s.Internet.Down:
		state = iconDown
		tip = fmt.Sprintf("DropTrace: internet DOWN for %s", fmtDur(time.Since(time.Unix(s.Internet.Since, 0))))
	case s.Waking:
		state, tip = iconStopped, "DropTrace: waiting for the network after waking up"
	default:
		for _, e := range s.Ongoing {
			if e.Type == "degraded" {
				state, tip = iconDegraded, "DropTrace: degraded ("+e.Detail+")"
			}
		}
		if state == iconUp {
			var sum float64
			n := 0
			for _, p := range s.Probes {
				if p.Kind == "target" && p.OK {
					sum += p.RTT
					n++
				}
			}
			if n > 0 {
				tip = fmt.Sprintf("DropTrace: connected, %s ms", fmtMs(sum/float64(n)))
			}
			if s.Wifi != nil && s.Wifi.Connected && s.Wifi.Quality > 0 {
				tip += fmt.Sprintf(" · Wi-Fi %d%%", s.Wifi.Quality)
			}
		}
	}
	// Let people know when a dropout ends (it's on record either way).
	if !s.Stale {
		if s.Internet.Down && !w.lastDown {
			w.lastSince = s.Internet.Since
		}
		if !s.Internet.Down && w.lastDown && w.lastSince > 0 {
			if d := time.Since(time.Unix(w.lastSince, 0)); d >= 10*time.Second {
				back = d
			}
		}
		w.lastDown = s.Internet.Down
	}
	return state, tip, back
}
