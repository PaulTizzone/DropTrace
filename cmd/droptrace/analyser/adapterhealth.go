// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// What the adapter carrying the internet said about itself (#102-#104):
// its traffic every 10 seconds, its link speed, errors and drops too brief
// for a 3-second look, and its addresses. A drop counts in a dropout's
// verdict like the adapter going down; the rest is shown beside the dropout,
// as what was measured, and doesn't change the verdict.

// adapterNote is a line the adapter wrote, kept for the dropouts near it.
type adapterNote struct {
	t    time.Time
	text string
}

type trafficAt struct {
	t  time.Time
	tr logstore.Traffic
}

const keepNotes = 100

// trafficLine keeps the last few minutes of TRAFFIC lines.
func (a *Analyser) trafficLine(t time.Time, tr logstore.Traffic) {
	a.traffic = append(a.traffic, trafficAt{t, tr})
	if len(a.traffic) > 60 {
		a.traffic = a.traffic[len(a.traffic)-60:]
	}
}

func (a *Analyser) note(t time.Time, text string) {
	a.adapterNotes = append(a.adapterNotes, adapterNote{t, text})
	if len(a.adapterNotes) > keepNotes {
		a.adapterNotes = a.adapterNotes[len(a.adapterNotes)-keepNotes:]
	}
}

func linkSpeed(mbps int, duplex string) string {
	s := fmt.Sprintf("%d Mbps", mbps)
	if duplex != "" {
		s += " " + duplex + " duplex"
	}
	return s
}

// adapterHealth takes an ADAPTER line about the adapter's health.
func (a *Analyser) adapterHealth(t time.Time, h logstore.AdapterHealth) {
	switch h.What {
	case "dropped":
		detail := "link dropped " + human.Plural("time", h.Drops) + " between 3-second checks"
		// The drop was some time since the last look.
		ls := &linkSpan{name: h.Adapter, kind: "drop", start: t.Add(-3 * time.Second), end: t, detail: detail, id: a.newID("adapter_drop", t)}
		a.links = append(a.links, ls)
		if len(a.links) > 200 {
			a.links = a.links[len(a.links)-200:]
		}
		a.event(t, logstore.Rec{Type: "adapter_health", ID: ls.id, Start: t.Unix(), Title: "Network adapter link dropped briefly: " + h.Adapter, Target: h.Adapter, Detail: detail})
		a.Eng.Signal(t, config.WatchAdapter, config.CondGoesDown, true, true, h.Adapter+" ("+detail+")")
	case "link":
		if h.WasMbps == 0 {
			return // the speed at the start: in the raw log, not an event
		}
		d := linkSpeed(h.Mbps, h.Duplex) + " (was " + linkSpeed(h.WasMbps, h.WasDuplex) + ")"
		a.note(t, h.Adapter+" link speed changed to "+d)
		a.event(t, logstore.Rec{Type: "adapter_health", Start: t.Unix(), Title: "Network adapter link speed changed: " + h.Adapter, Target: h.Adapter, Detail: d})
	case "errors":
		// Errors are counted once a minute, and only near a dropout are they
		// shown: a cable with a few errors a minute would fill the events.
		s := fmt.Sprintf("%s counted %d receive", h.Adapter, h.Receive)
		if h.CRC >= 0 {
			s += fmt.Sprintf(" (%d CRC)", h.CRC)
		}
		a.note(t, s+fmt.Sprintf(" and %d send errors in the %s to %s", h.Send, human.Dur(time.Duration(h.Secs)*time.Second), t.Format("15:04:05")))
	}
}

// address takes an ADDRESS line: a change is an event (the first look isn't).
func (a *Analyser) address(t time.Time, ad logstore.Address) {
	if !ad.Changed {
		return
	}
	list := func(v []string) string {
		if len(v) == 0 {
			return "none"
		}
		return strings.Join(v, ", ")
	}
	what, title := "IPv4 address", "Address changed: "
	if ad.IPv6 {
		what, title = "IPv6 prefix", "IPv6 prefix changed: "
	}
	d := list(ad.Now) + " (was " + list(ad.Was) + ")"
	a.note(t, ad.Adapter+" "+what+" changed to "+d)
	a.event(t, logstore.Rec{Type: "address", Start: t.Unix(), Title: title + ad.Adapter, Target: ad.Adapter, Detail: d})
}

// adapterEvidence is what the adapter said around a dropout: its traffic in
// the 10 seconds before, and the errors, speed and address changes from a
// minute before it until it ended.
func (a *Analyser) adapterEvidence(start, end time.Time) []string {
	var ev []string
	seen := map[string]bool{}
	for i := len(a.traffic) - 1; i >= 0; i-- {
		x := a.traffic[i]
		if x.t.After(start) || !x.t.After(start.Add(-15*time.Second)) || seen[x.tr.Adapter] {
			continue
		}
		seen[x.tr.Adapter] = true
		ev = append(ev, fmt.Sprintf("%s traffic in the 10s before: in %.2f out %.2f Mbps, busiest second in %.2f out %.2f",
			x.tr.Adapter, x.tr.In, x.tr.Out, x.tr.PeakIn, x.tr.PeakOut))
	}
	for _, n := range a.adapterNotes {
		if !n.t.Before(start.Add(-time.Minute)) && !n.t.After(end) {
			ev = append(ev, n.text)
		}
	}
	return ev
}
