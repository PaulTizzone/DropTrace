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
	DownCapped bool    `json:"down_capped,omitempty"` // stopped before settling (the cap, or the server refused more)
	UpCapped   bool    `json:"up_capped,omitempty"`
	IdleMs     float64 `json:"idle_ms"`              // latency before the test
	DownLoadMs float64 `json:"down_load_ms"`         // latency while downloading
	UpLoadMs   float64 `json:"up_load_ms"`           // latency while uploading
	Connection string  `json:"connection,omitempty"` // wired, or Wi-Fi (adapter)
	Provider   string  `json:"provider,omitempty"`   // whose speed test servers: Cloudflare
	Server     string  `json:"server,omitempty"`     // the provider's server, e.g. SYD (Cloudflare's location)
	// Ookla's test (#54) measures these too, and gives each result a page.
	JitterMs  float64  `json:"jitter_ms,omitempty"`  // jitter while idle
	LossPct   *float64 `json:"loss_pct,omitempty"`   // packet loss; none when it couldn't be measured
	ResultURL string   `json:"result_url,omitempty"` // the result's page at the provider
}

// Summary is the one-line form used in logs, notifications and the CLI.
func (r *SpeedResult) Summary() string {
	s := fmt.Sprintf("%s down, %s up", human.Mbps(r.DownMbps, r.DownCapped), human.Mbps(r.UpMbps, r.UpCapped))
	s += fmt.Sprintf(" (%s test", r.Mode)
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
