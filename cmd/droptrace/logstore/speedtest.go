package logstore

import (
	"fmt"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// SpeedResult is one speed test, as saved in the logs and shown everywhere.
type SpeedResult struct {
	At         int64   `json:"at"`
	Mode       string  `json:"mode"` // quick or full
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
	Server     string  `json:"server,omitempty"`     // Cloudflare location, e.g. SYD
}

// Summary is the one-line form used in logs, notifications and the CLI.
func (r *SpeedResult) Summary() string {
	s := fmt.Sprintf("%s down, %s up", human.Mbps(r.DownMbps, r.DownCapped), human.Mbps(r.UpMbps, r.UpCapped))
	s += fmt.Sprintf(" (%s test", r.Mode)
	if r.Connection != "" {
		s += ", " + r.Connection
	}
	if r.Server != "" {
		s += ", Cloudflare " + r.Server
	}
	s += fmt.Sprintf("); latency %s idle, %s downloading, %s uploading", human.MsShort(r.IdleMs), human.MsShort(r.DownLoadMs), human.MsShort(r.UpLoadMs))
	if r.DownCapped || r.UpCapped {
		s += "; capped: real speed may be higher"
	}
	return s
}
