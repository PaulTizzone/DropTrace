// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"fmt"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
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
func (w *trayWatch) toNotify(s *engine.StatusSnapshot, min config.Severity) (title, body string, ok bool) {
	if s == nil || s.Stale {
		return "", "", false
	}
	var fresh []analyser.Note
	for _, n := range s.Notes {
		if n.Seq <= w.lastSeq {
			continue
		}
		if w.started && n.Alerts(min) {
			fresh = append(fresh, n)
		}
		w.lastSeq = n.Seq
	}
	w.started = true
	switch {
	case len(fresh) == 0:
		return "", "", false
	case len(fresh) == 1:
		return fresh[0].Heading(), fresh[0].Body(), true
	case len(fresh) <= 3:
		var lines []string
		for _, n := range fresh {
			lines = append(lines, n.Heading())
		}
		return fresh[len(fresh)-1].Heading(), strings.Join(lines, "\n"), true
	}
	return fmt.Sprintf("DropTrace: %d new events", len(fresh)), "The latest: " + fresh[len(fresh)-1].Title + ". The dashboard has them all.", true
}

// trayView is the icon and tooltip for the current status.
func trayView(s *engine.StatusSnapshot, svc string) (state IconState, tip string) {
	state, tip = IconUp, "DropTrace: connected"
	switch {
	case svc == "not installed":
		state, tip = IconStopped, "DropTrace: the service isn't installed"
	case s.NoAccess && s.NoAccessWhy == "not-in-group":
		state, tip = IconStopped, "DropTrace: this account isn't in the droptrace-logs group, which reads the logs"
	case s.NoAccess && s.NoAccessWhy == "log-in-again":
		state, tip = IconStopped, "DropTrace: log out and back in to see the logs"
	case s.NoAccess && s.NoAccessWhy == "unreadable":
		state, tip = IconStopped, "DropTrace: this account can't read the logs"
	case s.NoAccess:
		state, tip = IconStopped, "DropTrace: only administrators can read the logs on this machine"
	case svc != "running" && svc != "starting":
		state, tip = IconStopped, "DropTrace: the service is "+svc
	case s.Asleep:
		state, tip = IconStopped, "DropTrace: paused while asleep"
	case s.Stale:
		state, tip = IconStopped, "DropTrace: waiting for the service"
	case s.Internet.Down:
		state = IconDown
		tip = fmt.Sprintf("DropTrace: internet DOWN for %s", human.Dur(time.Since(time.Unix(s.Internet.Since, 0))))
	case s.Waking:
		state, tip = IconStopped, "DropTrace: waiting for the network after waking up"
	default:
		for _, e := range s.Ongoing {
			if e.Type == "degraded" {
				state, tip = IconDegraded, "DropTrace: degraded ("+e.Detail+")"
			}
		}
		if state == IconUp {
			var sum float64
			n := 0
			for _, p := range s.Probes {
				if p.Kind == "target" && p.OK {
					sum += p.RTT
					n++
				}
			}
			if n > 0 {
				tip = fmt.Sprintf("DropTrace: connected, %s ms", human.Ms(sum/float64(n)))
			}
			if s.Wifi != nil && s.Wifi.Connected && s.Wifi.Quality > 0 {
				tip += fmt.Sprintf(" · Wi-Fi %d%%", s.Wifi.Quality)
			}
		}
	}
	// Which network's profile is being monitored, once there's more than one.
	if s.Profile != "" && s.Profile != config.DefaultProfile && !s.Stale && strings.HasPrefix(tip, "DropTrace: ") {
		tip = "DropTrace (" + s.Profile + "): " + strings.TrimPrefix(tip, "DropTrace: ")
	}
	return state, tip
}

// trayProfiles is the tray's Profiles submenu: every profile and the
// monitored one, or nil when there are none to switch (--config, the Viewer).
func trayProfiles(a *web.App) (names []string, active string) {
	if a.Fixed || a.Viewer != nil {
		return nil, ""
	}
	return config.ListProfiles(), config.ActiveProfile()
}

// trayUseProfile switches the monitored profile from the tray, the way the
// dashboard does (through the admin prompt on a system install), and says
// why when it didn't work.
func trayUseProfile(a *web.App, name string, direct bool, asAdmin func(args ...string) (int, error), restart func() error) (problem string) {
	out := web.ProfileNative(a, map[string]any{"action": "use", "name": name}, direct, asAdmin, restart)
	if e, _ := out["error"].(string); e != "" {
		return "Switching to " + name + " didn't work: " + e
	}
	return ""
}

// updatePopup is the app's own notification for a newer release, and whether
// to show it. With UPDATE_CHECK on, a monitor that's running raises
// EVENT_SECURITY_UPDATE for a security update, which is shown like any other
// event: the app doesn't say it a second time (#147).
func updatePopup(info *update.ReleaseInfo, s *engine.StatusSnapshot, cfg *config.Config) (title string, show bool) {
	if len(info.Fixes) == 0 {
		return "DropTrace " + info.Version + " is available", true
	}
	alerted := cfg != nil && cfg.UpdateCheck && s != nil && !s.Stale && !s.NoAccess
	return "Security update: DropTrace " + info.Version, !alerted
}

// updateFixes is what a security update fixes, for the install question.
func updateFixes(info *update.ReleaseInfo) string {
	if len(info.Fixes) == 0 {
		return ""
	}
	return "\n\nIt's a security update. It fixes: " + info.SecurityText()
}
