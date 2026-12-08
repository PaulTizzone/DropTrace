package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// The service and the tray app are separate processes and nothing listens on
// the network, so the service shares its live state by rewriting a small
// status file every couple of seconds. History comes from the day files,
// which the tray app reads directly.

type ProbeLive struct {
	Key    string    `json:"key"`
	Name   string    `json:"name"`
	Kind   string    `json:"kind"`
	IP     string    `json:"ip,omitempty"`
	Label  string    `json:"label,omitempty"`
	TTL    int       `json:"ttl,omitempty"`
	OK     bool      `json:"ok"`
	RTT    float64   `json:"rtt"`
	Down   bool      `json:"down"`
	Loss60 float64   `json:"loss60"`
	Avg60  float64   `json:"avg60"`
	Spark  []float64 `json:"spark"`
}

type GroupLive struct {
	Down  bool  `json:"down"`
	Since int64 `json:"since,omitempty"`
}

type DaySoFar struct {
	Dropouts  int     `json:"dropouts"`
	DownSec   float64 `json:"down_sec"`
	UptimePct float64 `json:"uptime_pct"`
}

type StatusSnapshot struct {
	Version string `json:"version"`
	Host    string `json:"host"`
	Profile string `json:"profile,omitempty"` // the profile it belongs to (see profile.go)
	// Filled in by the desktop apps' page only:
	ActiveProfile string            `json:"active_profile,omitempty"` // the one being monitored
	Profiles      []string          `json:"profiles,omitempty"`       // every profile, to pick from
	Now           int64             `json:"now"`
	Started       int64             `json:"started"`
	UptimeSec     int64             `json:"uptime_sec"`
	Internet      GroupLive         `json:"internet"`
	IPv6On        bool              `json:"ipv6_on"`
	IPv6          GroupLive         `json:"ipv6"`
	Probes        []ProbeLive       `json:"probes"`
	Ongoing       []Rec             `json:"ongoing"`
	Incidents     []Rec             `json:"incidents"` // incidents still going
	Notes         []Note            `json:"notes"`     // the latest alert notes, for desktop notifications
	Baseline      *Baseline         `json:"baseline,omitempty"`
	BaseState     string            `json:"baseline_state,omitempty"` // measuring, postponed, off
	BaseAt        int64             `json:"baseline_at,omitempty"`    // measuring: when it finishes; postponed: when it tries again
	BaseSecs      int64             `json:"baseline_secs,omitempty"`  // measuring: how long it takes in all
	Recent        []Rec             `json:"recent"`
	LastTrace     *Rec              `json:"last_trace,omitempty"`
	DNS           []checkResult     `json:"dns"`
	TCP           []checkResult     `json:"tcp"`
	PublicIP      string            `json:"public_ip,omitempty"`
	PublicIPAt    int64             `json:"public_ip_at,omitempty"`
	CGNAT         string            `json:"cgnat,omitempty"`        // "yes" or "no"; empty when not known
	CGNATDetail   string            `json:"cgnat_detail,omitempty"` // what the check found
	Clock         int               `json:"clock"`
	ClockWhy      string            `json:"clock_why,omitempty"`
	Today         DaySoFar          `json:"today"`
	Cleanup       CleanupResult     `json:"cleanup"`
	Alerts        notifyStatus      `json:"alerts"`
	Settings      map[string]string `json:"settings"`
	TZ            string            `json:"tz"`
	Wifi          *WifiLive         `json:"wifi,omitempty"`
	Network       *NetworkLive      `json:"network,omitempty"` // the router's network and whether it's this profile's
	Asleep        bool              `json:"asleep,omitempty"`
	Waking        bool              `json:"waking,omitempty"`    // waiting for the network after a sleep
	Stopped       bool              `json:"stopped,omitempty"`   // the monitor's last word before stopping
	Edition       string            `json:"edition"`             // cli or gui: which build is reporting
	WebPage       bool              `json:"web_page,omitempty"`  // served by the service's read-only web page
	WebLogin      bool              `json:"web_login,omitempty"` // that page asks for a login
	Secrets       map[string]bool   `json:"secrets,omitempty"`   // which of secrets.conf's settings are set (never their values)
	OS            string            `json:"os"`                  // linux, windows, darwin
	Metrics       bool              `json:"metrics,omitempty"`   // the server is serving /metrics
	Viewer        *ViewerInfo       `json:"viewer,omitempty"`    // the Viewer: the file being shown

	// Filled in by the tray app, not the service.
	Service  string `json:"service,omitempty"`   // running, stopped, not installed, ...
	Stale    bool   `json:"stale,omitempty"`     // the status file stopped being updated
	NoAccess bool   `json:"no_access,omitempty"` // this user can't read the logs (LOGS_READABLE_BY=admins)
}

func (m *Monitor) Snapshot() StatusSnapshot {
	now := time.Now()
	m.mu.RLock()
	defer m.mu.RUnlock()
	host, _ := os.Hostname()
	s := StatusSnapshot{Version: version, Host: host, Now: now.Unix(), Started: m.started.Unix(), UptimeSec: int64(now.Sub(m.started).Seconds()),
		IPv6On: m.ipv6, PublicIP: m.publicIP, CGNAT: m.cgnat, CGNATDetail: m.cgnatDetail, Clock: m.clockOK, ClockWhy: m.clockWhy, Cleanup: m.cleanup, Alerts: m.notify.Status(),
		Asleep: !m.sleepAt.IsZero(), Waking: !m.graceUntil.IsZero(), Edition: edition(), OS: runtime.GOOS, Metrics: m.cfg.Metrics && m.cfg.WebPort > 0, Profile: m.cfg.Profile}
	zone, _ := now.Zone()
	s.TZ = zone
	s.Secrets = map[string]bool{"WEBHOOK_URL": m.cfg.WebhookURL != "", "WEB_PASSWORD_HASH": m.cfg.WebPassHash != "" || m.cfg.WebPassPlain != ""}
	if !m.publicAt.IsZero() {
		s.PublicIPAt = m.publicAt.Unix()
	}
	if m.wifi.Adapter != "" {
		w := m.wifi
		s.Wifi = &w
	}
	if m.network != nil {
		n := *m.network
		s.Network = &n
	}
	s.Internet = GroupLive{Down: m.inet.down}
	if m.inet.down {
		s.Internet.Since = m.inet.start.Unix()
	}
	s.IPv6 = GroupLive{Down: m.inet6.down}
	if m.inet6.down {
		s.IPv6.Since = m.inet6.start.Unix()
	}
	for _, p := range m.probes {
		pl := ProbeLive{Key: p.key, Kind: p.kind, Label: p.label, TTL: p.ttl, OK: p.lastOK, RTT: p.lastRTT, Down: p.down}
		switch p.kind {
		case "hop":
			pl.Name = fmt.Sprintf("Hop %d", p.ttl)
		case "gateway":
			pl.Name = "Your router"
		default:
			pl.Name = p.label
		}
		if p.ip != nil {
			pl.IP = p.ip.String()
		}
		if pl.Name == "" {
			pl.Name = pl.IP
		}
		pl.Spark = append([]float64(nil), p.spark...)
		n, lost, sum, ok := 0, 0, 0.0, 0
		perMin := max(1, int(math.Ceil(60/m.cfg.PingEvery.Seconds()))) // the last minute of pings
		for i := len(p.spark) - 1; i >= 0 && n < perMin; i-- {
			n++
			if p.spark[i] < 0 {
				lost++
			} else {
				sum += p.spark[i]
				ok++
			}
		}
		if n > 0 {
			pl.Loss60 = round1(pct(lost, n))
		}
		if ok > 0 {
			pl.Avg60 = round1(sum / float64(ok))
		}
		s.Probes = append(s.Probes, pl)
	}
	s.Ongoing = m.openEvents(now)
	s.Incidents = m.eng.open()
	s.Notes = append([]Note(nil), m.notes...)
	s.Baseline = m.base
	switch {
	case m.coll != nil:
		s.BaseState, s.BaseAt, s.BaseSecs = "measuring", m.coll.start.Add(m.coll.dur).Unix(), int64(m.coll.dur.Seconds())
	case m.base == nil && !m.collRetry.IsZero():
		s.BaseState, s.BaseAt = "postponed", m.collRetry.Unix()
	case m.base == nil && !m.cfg.DynamicSetup:
		s.BaseState = "off"
	}
	for i := len(m.recent) - 1; i >= 0 && len(s.Recent) < 40; i-- {
		s.Recent = append(s.Recent, m.recent[i])
	}
	s.LastTrace = m.lastTrace
	s.DNS, s.TCP = m.lastDNS, m.lastTCP
	s.Settings = map[string]string{
		"drop_after": strconv.Itoa(m.cfg.DropAfter), "hop_count": m.hopsText(),
		"trace_every": fmtDur(m.cfg.TraceEvery), "keep_days": strconv.Itoa(m.cfg.KeepDays),
		"disk_min_free": m.cfg.DiskMinFree.String(), "log_dir": m.cfg.LogDir,
		"ping_every": fmtSecs(m.cfg.PingEvery), "ping_timeout": fmtSecs(m.cfg.PingTimeout),
		"latency_high": latencyText(m.cfg.LatencyHigh, fallbackLatencyHigh), "latency_severe": latencyText(m.cfg.LatencySevere, fallbackLatencySevere),
		"jitter_high": latencyText(m.cfg.JitterHigh, fallbackJitterHigh),
		"deg_loss":    fmtNum(m.cfg.DegLoss), "deg_latency": fmtNum(m.cfg.DegLatency), "deg_jitter": fmtNum(m.cfg.DegJitter),
	}
	if m.cfg.MaxLogSize > 0 {
		s.Settings["max_log_size"] = humanBytes(m.cfg.MaxLogSize)
	}
	return s
}

const statusFileName = ".status.json"

func statusPath(logDir string) string { return filepath.Join(logDir, statusFileName) }

// writeStatus replaces the status file. A reader holding it open for a moment
// can make the swap fail on Windows; the next one, two seconds later, works.
func writeStatus(path string, s StatusSnapshot) error {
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

// statusLoop keeps the status file up to date while the monitor runs, and
// leaves a final "stopped" snapshot when it ends.
func (m *Monitor) statusLoop(ctx context.Context) {
	path := statusPath(m.cfg.LogDir)
	tk := time.NewTicker(2 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			writeStatus(path, m.Snapshot())
		}
	}
}

// writeFinalStatus marks the status file as stopped, so the tray app knows
// straight away rather than waiting for the file to go stale.
func (m *Monitor) writeFinalStatus() {
	s := m.Snapshot()
	s.Stopped = true
	writeStatus(statusPath(m.cfg.LogDir), s)
}

// readStatus reads the status file. fresh is false when the service hasn't
// updated it recently (it stopped, crashed, or the computer was asleep).
func readStatus(logDir string) (s *StatusSnapshot, fresh bool) {
	var b []byte
	var err error
	for i := 0; i < 3; i++ { // the service may be swapping it in this instant
		if b, err = os.ReadFile(statusPath(logDir)); err == nil {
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

// logsLocked reports whether this user is refused the service's status file
// or log folder (LOGS_READABLE_BY=admins), rather than it not being there.
func logsLocked(logDir string) bool {
	f, err := os.Open(statusPath(logDir))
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

// statusLive gives the report builder the open events from a status file,
// with their running time brought up to date.
type statusLive struct{ s *StatusSnapshot }

func (l statusLive) OpenEvents(now time.Time) []Rec {
	var out []Rec
	for _, e := range l.s.Ongoing {
		if e.Start > 0 {
			e.Dur = round1(now.Sub(time.Unix(e.Start, 0)).Seconds())
		}
		out = append(out, e)
	}
	return out
}
