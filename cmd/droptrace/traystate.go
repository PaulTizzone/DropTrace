package main

import (
	"fmt"
	"strings"
	"time"
)

// What the desktop app's tray icon shows, worked out the same way on Windows
// and Linux: the icon, its tooltip, and when to say the internet is back.

// trayWatch remembers which alert notes have been shown.
type trayWatch struct {
	lastSeq int64
	started bool
}

// toNotify picks the alert notes to show as desktop notifications: new since
// the last refresh, and alerting at NOTIFY_SEVERITY (or set to
// alert=always). Notes from before the app started aren't shown. More than
// three at once become one summary, so a burst doesn't bury the screen.
func (w *trayWatch) toNotify(s *StatusSnapshot, min Severity) (title, body string, ok bool) {
	if s == nil || s.Stale {
		return "", "", false
	}
	var fresh []Note
	for _, n := range s.Notes {
		if n.Seq <= w.lastSeq {
			continue
		}
		if w.started && n.alerts(min) {
			fresh = append(fresh, n)
		}
		w.lastSeq = n.Seq
	}
	w.started = true
	switch {
	case len(fresh) == 0:
		return "", "", false
	case len(fresh) == 1:
		return fresh[0].heading(), fresh[0].body(), true
	case len(fresh) <= 3:
		var lines []string
		for _, n := range fresh {
			lines = append(lines, n.heading())
		}
		return fresh[len(fresh)-1].heading(), strings.Join(lines, "\n"), true
	}
	return fmt.Sprintf("DropTrace: %d new events", len(fresh)), "The latest: " + fresh[len(fresh)-1].Title + ". The dashboard has them all.", true
}

// trayView is the icon and tooltip for the current status.
func trayView(s *StatusSnapshot, svc string) (state iconState, tip string) {
	state, tip = iconUp, "DropTrace: connected"
	switch {
	case svc == "not installed":
		state, tip = iconStopped, "DropTrace: the service isn't installed"
	case s.NoAccess:
		state, tip = iconStopped, "DropTrace: only administrators can read the logs on this machine"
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
	// Which network's profile is being monitored, once there's more than one.
	if s.Profile != "" && s.Profile != defaultProfile && !s.Stale && strings.HasPrefix(tip, "DropTrace: ") {
		tip = "DropTrace (" + s.Profile + "): " + strings.TrimPrefix(tip, "DropTrace: ")
	}
	return state, tip
}

// trayProfiles is the tray's Profiles submenu: every profile and the
// monitored one, or nil when there are none to switch (--config, the Viewer).
func trayProfiles(a *app) (names []string, active string) {
	if a.fixed || a.viewer != nil {
		return nil, ""
	}
	return listProfiles(), activeProfile()
}

// trayUseProfile switches the monitored profile from the tray, the way the
// dashboard does (through the admin prompt on a system install), and says
// why when it didn't work.
func trayUseProfile(a *app, name string, direct bool, asAdmin func(args ...string) (int, error), restart func() error) (problem string) {
	out := profileNative(a, map[string]any{"action": "use", "name": name}, direct, asAdmin, restart)
	if e, _ := out["error"].(string); e != "" {
		return "Switching to " + name + " didn't work: " + e
	}
	return ""
}
