// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// A Fact is one thing that happened, as measured: no verdict, no layer, no
// cause (#44). The dashboard's "What was measured", the PDF's section of the
// same name and the text report list them.
type Fact struct {
	Start    int64  `json:"start"`
	End      int64  `json:"end,omitempty"`    // 0 for a moment, or one still going
	Lasted   string `json:"lasted,omitempty"` // empty for a moment (a change, a test)
	What     string `json:"what"`
	Measured string `json:"measured"`
}

// FactsNote heads the facts in every front end.
const FactsNote = "Only what was measured: times, counts and replies. No verdicts or causes; those are under Incidents."

// facts lists what happened in the report's events, oldest first. Every
// event of a kind that was measured is kept; incidents, traceroutes (listed
// on their own), the CGNAT check's reading, baselines and cleanups are not
// measurements of the connection, so they're left out.
func facts(events []logstore.Rec) []Fact {
	var out []Fact
	for _, e := range events {
		f := Fact{Start: logstore.EvStart(e), What: e.Title}
		if e.Start != 0 {
			f.End, f.Lasted = e.End, evDur(e)
		}
		switch e.Type {
		case "dropout", "ipv6":
			f.Measured = e.Evidence
			if f.Measured == "" {
				f.Measured = "every internet target missed its pings"
				if e.Type == "ipv6" {
					f.Measured = "every IPv6 target missed its pings"
				}
			}
		case "target", "gateway":
			f.Measured = strings.Replace(e.Target, "gateway ", "router ", 1) + " didn't answer pings"
		case "dns", "dns_system", "tcp", "tls", "mtu", "public_ip", "route", "speedtest", "adapter_health", "address":
			f.Measured = e.Detail
		case "adapter", "wifi":
			f.Measured = e.Detail
			if f.Measured == "" {
				f.Measured = "reported by the system"
			}
		case "degraded":
			f.Measured = "over the limits for: " + e.Detail
		case "sleep":
			f.Measured = "nothing was measured while the computer slept"
		case "monitor":
			f.Measured = e.Detail
		case "clock":
			f.Measured = "the system said its clock isn't synchronised"
		default:
			continue
		}
		if e.Reason == "during-dropout" {
			f.Measured = strings.TrimSpace(f.Measured + " (during a dropout)")
		}
		out = append(out, f)
	}
	return out
}
