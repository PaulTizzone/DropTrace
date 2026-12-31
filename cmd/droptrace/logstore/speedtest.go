// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"fmt"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// SpeedResult is one speed test, as saved in the logs and shown everywhere.
type SpeedResult struct {
	At         int64   `json:"at"`
	Mode       string  `json:"mode"` // quick or full (DropTrace's own test), or standard (Ookla's)
	DownMbps   float64 `json:"down_mbps"`
	UpMbps     float64 `json:"up_mbps"`
	DownMB     float64 `json:"down_mb"` // data used
	UpMB       float64 `json:"up_mb"`
	DownCapped bool    `json:"down_capped,omitempty"` // stopped at its data cap before the speed settled
	UpCapped   bool    `json:"up_capped,omitempty"`
	Scheduled  string  `json:"scheduled,omitempty"`  // the time it was scheduled for ("19:30"), when nobody asked for it (#162)
	Secs       int     `json:"secs,omitempty"`       // how long the whole test took (#75)
	IdleMs     float64 `json:"idle_ms"`              // latency before the test; 0: not measured
	DownLoadMs float64 `json:"down_load_ms"`         // latency while downloading; 0: not measured (#75)
	UpLoadMs   float64 `json:"up_load_ms"`           // latency while uploading; 0: not measured
	Connection string  `json:"connection,omitempty"` // wired, or Wi-Fi (adapter)
	Provider   string  `json:"provider,omitempty"`   // whose speed test servers: Cloudflare
	Server     string  `json:"server,omitempty"`     // the provider's server, e.g. SYD (Cloudflare's location)
	// Ookla's test (#54) measures these too, and gives each result a page.
	JitterMs  float64  `json:"jitter_ms,omitempty"`  // jitter while idle
	LossPct   *float64 `json:"loss_pct,omitempty"`   // packet loss; none when it couldn't be measured
	ResultURL string   `json:"result_url,omitempty"` // the result's page at the provider
}

// speedSecsUnknown is how long a test is taken to have run when its line
// doesn't say (one saved before the length was written, #75): longer than
// Cloudflare's and LibreSpeed's tests take, about as long as Ookla's.
const speedSecsUnknown = 60

// Span is when the test ran: from its start to its end.
func (r *SpeedResult) Span() (from, to int64) {
	secs := int64(r.Secs)
	if secs <= 0 {
		secs = speedSecsUnknown
	}
	return r.At, r.At + secs
}

// Summary is the one-line form used in logs, notifications and the CLI.
func (r *SpeedResult) Summary() string {
	s := fmt.Sprintf("%s down, %s up", human.Mbps(r.DownMbps, r.DownCapped), human.Mbps(r.UpMbps, r.UpCapped))
	s += fmt.Sprintf(" (%s test", r.Mode)
	if r.Scheduled != "" {
		s += ", scheduled for " + r.Scheduled
	}
	if r.Connection != "" {
		s += ", " + r.Connection
	}
	if v := r.Via(); v != "" {
		s += ", " + v
	}
	s += fmt.Sprintf("); latency %s idle, %s downloading, %s uploading", human.MsShort(r.IdleMs), human.MsShort(r.DownLoadMs), human.MsShort(r.UpLoadMs))
	if r.JitterMs > 0 {
		s += ", jitter " + human.MsShort(r.JitterMs)
	}
	if r.LossPct != nil {
		s += fmt.Sprintf(", packet loss %.1f%%", *r.LossPct)
	}
	if r.DownCapped || r.UpCapped {
		s += "; capped: real speed may be higher"
	}
	return s
}

// Via is the provider and server, e.g. "Cloudflare SYD".
func (r *SpeedResult) Via() string {
	return strings.TrimSpace(r.Provider + " " + r.Server)
}

// SpeedMissed is a scheduled speed test that gave no result (#162).
type SpeedMissed struct {
	At        int64  `json:"at"`        // when it was given up on
	Scheduled string `json:"scheduled"` // the time it was scheduled for
	Started   bool   `json:"started"`   // it began, but didn't finish
	Why       string `json:"why"`
}

// Text is the one-line form: "19:30 not run: the internet connection was down".
func (m SpeedMissed) Text() string {
	what := " not run: "
	if m.Started {
		what = " not finished: "
	}
	return m.Scheduled + what + m.Why
}
