// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Analysed is what the analyser has worked out from the raw log so far
// (nothing when it isn't running, as in tests).
func (m *Monitor) Analysed(now time.Time) analyser.LiveState {
	if m.Live == nil {
		return analyser.LiveState{}
	}
	return m.Live.State(now)
}

// OpenEvents is what's still going on, as the analyser sees it.
func (m *Monitor) OpenEvents(now time.Time) []logstore.Rec {
	return m.Analysed(now).Open
}

// The service and the tray app are separate processes and nothing listens on
// the network, so the service shares its live state by rewriting a small
// status file every couple of seconds. History comes from the day files,
// which the tray app reads directly.

type DaySoFar struct {
	Dropouts  int     `json:"dropouts"`
	DownSec   float64 `json:"down_sec"`
	UptimePct float64 `json:"uptime_pct"`
}

type StatusSnapshot struct {
	Version string `json:"version"`
	Host    string `json:"host"`
	Profile string `json:"profile,omitempty"` // the profile it belongs to (see config/profile.go)
	// Filled in by the desktop apps' page only:
	ActiveProfile string                `json:"active_profile,omitempty"` // the one being monitored
	Profiles      []string              `json:"profiles,omitempty"`       // every profile, to pick from
	Zones         [][2]int64            `json:"zones,omitempty"`          // the logs' time zone: its offsets from UTC, [from, seconds], oldest first
	Now           int64                 `json:"now"`
	Started       int64                 `json:"started"`
	UptimeSec     int64                 `json:"uptime_sec"`
	Internet      analyser.GroupLive    `json:"internet"`
	IPv6On        bool                  `json:"ipv6_on"`
	IPv6          analyser.GroupLive    `json:"ipv6"`
	Probes        []analyser.ProbeLive  `json:"probes"`
	Ongoing       []logstore.Rec        `json:"ongoing"`
	Incidents     []logstore.Rec        `json:"incidents"` // incidents still going
	Notes         []analyser.Note       `json:"notes"`     // the latest alert notes, for desktop notifications
	Baseline      *analyser.Baseline    `json:"baseline,omitempty"`
	Remeasure     *analyser.Remeasure   `json:"remeasure,omitempty"`      // measuring again looks worthwhile
	BaseState     string                `json:"baseline_state,omitempty"` // measuring, postponed, off
	BaseAt        int64                 `json:"baseline_at,omitempty"`    // measuring: when it finishes; postponed: when it tries again
	BaseSecs      int64                 `json:"baseline_secs,omitempty"`  // measuring: how long it takes in all
	Recent        []logstore.Rec        `json:"recent"`
	LastTrace     *logstore.Rec         `json:"last_trace,omitempty"`
	DNS           []logstore.Check      `json:"dns"`
	TCP           []logstore.Check      `json:"tcp"`
	TLS           []logstore.TLSCheck   `json:"tls"`
	MTU           *analyser.MTULive     `json:"mtu,omitempty"`
	PublicIP      string                `json:"public_ip,omitempty"`
	PublicIPAt    int64                 `json:"public_ip_at,omitempty"`
	CGNAT         string                `json:"cgnat,omitempty"`        // "yes" or "no"; empty when not known
	CGNATDetail   string                `json:"cgnat_detail,omitempty"` // what the check found
	Clock         int                   `json:"clock"`
	ClockWhy      string                `json:"clock_why,omitempty"`
	Today         DaySoFar              `json:"today"`
	Cleanup       CleanupResult         `json:"cleanup"`
	Alerts        analyser.NotifyStatus `json:"alerts"`
	Analyser      string                `json:"analyser,omitempty"`      // the analyser stopped after errors: why
	SpeedRunning  bool                  `json:"speed_running,omitempty"` // a speed test is running
	SpeedEnded    int64                 `json:"speed_ended,omitempty"`   // when the last one since the start ended: the page loads the results again
	Settings      map[string]string     `json:"settings"`
	TZ            string                `json:"tz"`
	Day           string                `json:"day,omitempty"` // today in the logs' time zone (the Viewer: the logs' last day), for the page's date pickers
	Wifi          *WifiLive             `json:"wifi,omitempty"`
	Asleep        bool                  `json:"asleep,omitempty"`
	Waking        bool                  `json:"waking,omitempty"`          // waiting for the network after a sleep
	Stopped       bool                  `json:"stopped,omitempty"`         // the monitor's last word before stopping
	Edition       string                `json:"edition"`                   // cli or gui: which build is reporting
	WebPage       bool                  `json:"web_page,omitempty"`        // served by the service's read-only web page
	WebLogin      bool                  `json:"web_login,omitempty"`       // that page asks for a login
	WebSettings   bool                  `json:"web_settings,omitempty"`    // that page may save settings and profiles (#80)
	WebSettingsNo string                `json:"web_settings_no,omitempty"` // why it can't, though WEB_SETTINGS is on
	WebPrint      bool                  `json:"web_print,omitempty"`       // in Docker: its Settings print lines to copy instead of saving (#176)
	Secrets       map[string]bool       `json:"secrets,omitempty"`         // which of secrets.conf's settings are set (never their values)
	OS            string                `json:"os"`                        // linux, windows, darwin
	Metrics       bool                  `json:"metrics,omitempty"`         // the server is serving /metrics
	Viewer        *analyser.ViewerInfo  `json:"viewer,omitempty"`          // the Viewer: the file being shown

	// Filled in by the tray app, not the service.
	Service  string `json:"service,omitempty"`   // running, stopped, not installed, ...
	Stale    bool   `json:"stale,omitempty"`     // the status file stopped being updated
	NoAccess bool   `json:"no_access,omitempty"` // this user can't read the logs
	// Why not (#77): admins (LOGS_READABLE_BY=admins), not-in-group (Linux:
	// this account isn't in droptrace-logs), log-in-again (added to it since
	// logging in), unreadable (in it, and still can't read them).
	NoAccessWhy string `json:"no_access_why,omitempty"`
	User        string `json:"user,omitempty"` // the account, with NoAccessWhy
}

// Snapshot is the live status: the connection as the analyser reads it from
// the raw log, and the monitor's own state, which isn't in it (uptime, sleep,
// the baseline, cleanup, the network's name and whether it's this profile's).
func (m *Monitor) Snapshot() StatusSnapshot {
	now := time.Now()
	an := m.Analysed(now)
	m.Mu.RLock()
	defer m.Mu.RUnlock()
	host, _ := os.Hostname()
	s := StatusSnapshot{Version: about.Version, Host: host, Now: now.Unix(), Started: m.Started.Unix(), UptimeSec: int64(now.Sub(m.Started).Seconds()),
		IPv6On: m.IPv6, Internet: an.Internet, IPv6: an.IPv6, Probes: an.Probes, DNS: an.DNS, TCP: an.TCP, TLS: an.TLS, MTU: an.MTU, LastTrace: an.LastTrace,
		PublicIP: an.PublicIP, PublicIPAt: an.PublicIPAt, CGNAT: an.CGNAT, CGNATDetail: an.CGNATDetail, Clock: an.Clock, ClockWhy: an.ClockWhy, Cleanup: m.Cleanup, Alerts: an.Alerts, Analyser: an.Stopped,
		Asleep: m.pause.Asleep(), Waking: m.pause.Waiting(), Edition: about.Edition(), OS: runtime.GOOS, Metrics: m.Cfg.Metrics && m.Cfg.WebPort > 0, Profile: m.Cfg.Profile}
	if s.Clock == -1 && m.ClockOK == -1 {
		s.ClockWhy = m.clockWhy // why it's unknown, such as Windows Time not running
	}
	zone, _ := now.Zone()
	s.TZ = zone
	s.Secrets = map[string]bool{"WEB_PASSWORD_HASH": m.Cfg.WebPassHash != "" || m.Cfg.WebPassPlain != ""}
	for _, k := range config.AlertSecretKeys() {
		s.Secrets[k] = strings.TrimSpace(m.Cfg.Raw[k]) != ""
	}
	if m.Wifi.Adapter != "" {
		w := m.Wifi
		s.Wifi = &w
	}
	s.Ongoing, s.Incidents, s.Notes, s.Recent = an.Open, an.Incidents, an.Notes, an.Recent
	s.Baseline, s.Remeasure = m.Base.Alone(), m.suggestion()
	switch {
	case m.Coll != nil:
		s.BaseState, s.BaseAt, s.BaseSecs = "measuring", m.Coll.start.Add(m.Coll.dur).Unix(), int64(m.Coll.dur.Seconds())
	case m.Base == nil && !m.collRetry.IsZero():
		s.BaseState, s.BaseAt = "postponed", m.collRetry.Unix()
	case m.Base == nil && !m.Cfg.DynamicSetup:
		s.BaseState = "off"
	}
	s.Settings = map[string]string{
		"drop_after": strconv.Itoa(m.Cfg.DropAfter), "hop_count": m.hopsText(),
		"trace_every": human.Dur(m.Cfg.TraceEvery), "keep_days": strconv.Itoa(m.Cfg.KeepDays),
		"disk_min_free": m.Cfg.DiskMinFree.String(), "log_dir": m.Cfg.LogDir,
		"ping_every": human.Secs(m.Cfg.PingEvery), "ping_timeout": human.Secs(m.Cfg.PingTimeout),
		"latency_high": config.LatencyText(m.Cfg.LatencyHigh, config.FallbackLatencyHigh), "latency_severe": config.LatencyText(m.Cfg.LatencySevere, config.FallbackLatencySevere),
		"jitter_high": config.LatencyText(m.Cfg.JitterHigh, config.FallbackJitterHigh),
		"deg_loss":    human.Num(m.Cfg.DegLoss), "deg_latency": human.Num(m.Cfg.DegLatency), "deg_jitter": human.Num(m.Cfg.DegJitter),
	}
	if m.Cfg.MaxLogSize > 0 {
		s.Settings["max_log_size"] = human.Bytes(m.Cfg.MaxLogSize)
	}
	if m.Cfg.SpeedSchedule {
		var times []string
		for _, min := range m.Cfg.SpeedTimes {
			times = append(times, config.SpeedTimeText(min))
		}
		s.Settings["speed_times"], s.Settings["speed_test"] = strings.Join(times, ", "), "quick"
		if m.Cfg.SpeedFull {
			s.Settings["speed_test"] = "full"
		}
	}
	if m.Speed != nil {
		st := m.Speed.Status()
		s.SpeedRunning, s.SpeedEnded = st.State == "running", st.End
	}
	return s
}

func StatusPath(logDir string) string { return filepath.Join(logDir, config.StatusFileName) }

// WriteStatus replaces the status file. A reader holding it open for a moment
// can make the swap fail on Windows; the next one, two seconds later, works.
func WriteStatus(path string, s StatusSnapshot) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// StatusLoop keeps the status file up to date while the monitor runs, and
// leaves a final "stopped" snapshot when it ends.
func (m *Monitor) StatusLoop(ctx context.Context) {
	path := StatusPath(m.Cfg.LogDir)
	tk := time.NewTicker(2 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			WriteStatus(path, m.Snapshot())
		}
	}
}

// WriteFinalStatus marks the status file as stopped, so the tray app knows
// straight away rather than waiting for the file to go stale.
func (m *Monitor) WriteFinalStatus() {
	s := m.Snapshot()
	s.Stopped = true
	WriteStatus(StatusPath(m.Cfg.LogDir), s)
}

// ReadStatus reads the status file. fresh is false when the service hasn't
// updated it recently (it stopped, crashed, or the computer was asleep).
func ReadStatus(logDir string) (s *StatusSnapshot, fresh bool) {
	var b []byte
	var err error
	for i := 0; i < 3; i++ { // the service may be swapping it in this instant
		if b, err = os.ReadFile(StatusPath(logDir)); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		return nil, false
	}
	var st StatusSnapshot
	if json.Unmarshal(b, &st) != nil {
		return nil, false
	}
	age := time.Since(time.Unix(st.Now, 0))
	return &st, !st.Stopped && age < 15*time.Second && age > -time.Minute
}

// LogsLockedWhy is why this account can't read the logs, when LogsLocked
// (see StatusSnapshot.NoAccessWhy). cfg is the config the logs' folder came
// from: unreadable itself, it's LOGS_READABLE_BY=admins.
func LogsLockedWhy(cfg *config.Config) string {
	if runtime.GOOS != "linux" || cfg.LogsAdminOnly {
		return "admins"
	}
	if f, err := os.Open(cfg.Path); err != nil && errors.Is(err, fs.ErrPermission) {
		return "admins"
	} else if err == nil {
		f.Close()
	}
	switch listed, effective := platform.LogGroupMember(); {
	case !listed:
		return "not-in-group"
	case !effective:
		return "log-in-again"
	}
	return "unreadable"
}

// LogsLocked reports whether this user is refused the service's status file
// or log folder (LOGS_READABLE_BY=admins), rather than it not being there.
func LogsLocked(logDir string) bool {
	f, err := os.Open(StatusPath(logDir))
	if err == nil {
		f.Close()
		return false
	}
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	_, err = os.ReadDir(logDir)
	return errors.Is(err, fs.ErrPermission)
}

// StatusLive gives the report builder the open events from a status file,
// with their running time brought up to date.
// StatusLive gives a report the open events from a status file.
type StatusLive struct{ Snap *StatusSnapshot }

func (l StatusLive) OpenEvents(now time.Time) []logstore.Rec {
	var out []logstore.Rec
	for _, e := range l.Snap.Ongoing {
		if e.Start > 0 {
			e.Dur = human.Round1(now.Sub(time.Unix(e.Start, 0)).Seconds())
		}
		out = append(out, e)
	}
	return out
}
