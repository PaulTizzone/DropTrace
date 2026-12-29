// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// What was measured (#44) carries no verdict, layer or cause: a dropout shows
// its evidence (the numbers), never its verdict text.
func TestFactsHaveNoVerdicts(t *testing.T) {
	evs := []logstore.Rec{
		{Type: "dropout", Start: 100, End: 130, Dur: 30, Title: "Internet dropout", Layer: "line",
			Verdict: "The pings appear to have stopped between your premises and that hop.", Evidence: "router 192.168.1.1 30/30, hop 2 100.64.1.1 0/30, internet targets 0/60"},
		{Type: "public_ip", U: 200, Title: "Public IP changed", Detail: "from 203.0.113.7 to 203.0.113.9", Verdict: "That happens when the connection to the ISP is set up again."},
		{Type: "cgnat", U: 210, Title: "Public IP past your equipment (looks like CGNAT)", Detail: "appears not to be"},
		{Type: "incident", Start: 90, Title: "Dropout"},
		{Type: "tcp", Start: 300, End: 320, Dur: 20, Title: "TCP connections failing", Detail: "every TCP connection check failed", Verdict: "Pings kept working", Reason: "during-dropout"},
	}
	fs := facts(evs)
	if len(fs) != 3 {
		t.Fatalf("want the dropout, the public IP change and the TCP outage, got %+v", fs)
	}
	for _, f := range fs {
		for _, w := range []string{"appear", "verdict", "Router to ISP", "set up again", "looks like", "could be"} {
			if strings.Contains(f.Measured, w) || strings.Contains(f.What, w) {
				t.Errorf("fact guesses (%q): %+v", w, f)
			}
		}
	}
	if fs[0].Measured != evs[0].Evidence || fs[0].Lasted != "30s" || fs[0].End != 130 {
		t.Errorf("dropout: %+v", fs[0])
	}
	if fs[1].Lasted != "" || fs[1].End != 0 || fs[1].Measured != "from 203.0.113.7 to 203.0.113.9" {
		t.Errorf("public IP: %+v", fs[1])
	}
	if !strings.HasSuffix(fs[2].Measured, "(during a dropout)") {
		t.Errorf("tcp: %+v", fs[2])
	}
}
