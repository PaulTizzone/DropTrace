// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"math"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// The connection as it is now, from the raw log: each probe's latest
// replies, the latest checks and traceroute. The live status shows it for
// the running monitor, and the Viewer as at the end of its logs.

const sparkLen = 120 // pings shown in each probe's sparkline

// ProbeLive is a probe as it is now.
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
	Sent   uint64    `json:"-"` // pings since the monitor started (/metrics)
	Lost   uint64    `json:"-"`
}

// GroupLive is the internet (the IPv4 targets) or IPv6: down, and since when.
type GroupLive struct {
	Down  bool  `json:"down"`
	Since int64 `json:"since,omitempty"`
}

func (g *dgroup) live() GroupLive {
	if !g.Down() {
		return GroupLive{}
	}
	return GroupLive{Down: true, Since: g.Since().Unix()}
}

// recent is a probe's latest pings.
type recent struct {
	ok         bool
	rtt        float64
	sent, lost uint64
	spark      [sparkLen]float64 // -1 = lost; a ring, next at i
	i, n       int
}

func (r *recent) add(ok bool, rtt float64) {
	r.ok = ok
	r.sent++
	if ok {
		r.rtt = human.Round1(rtt)
	} else {
		r.lost++
		rtt = -1
	}
	r.spark[r.i] = rtt
	r.i = (r.i + 1) % sparkLen
	r.n = min(r.n+1, sparkLen)
}

// last is the latest n pings, oldest first.
func (r *recent) last(n int) []float64 {
	n = min(n, r.n)
	out := make([]float64, n)
	for k := range out {
		out[k] = r.spark[(r.i-n+k+sparkLen)%sparkLen]
	}
	return out
}

func (a *Analyser) probesNow() []ProbeLive {
	perMin := max(1, int(math.Ceil(60/a.cfg.PingEvery.Seconds()))) // the last minute of pings
	var out []ProbeLive
	add := func(p *probe) {
		pl := ProbeLive{Key: p.key, Kind: p.kind, Label: p.label, TTL: p.ttl, OK: p.now.ok, RTT: p.now.rtt, Down: p.st.Down(),
			Spark: p.now.last(sparkLen), Sent: p.now.sent, Lost: p.now.lost}
		if p.ip != nil {
			pl.IP = p.ip.String()
		}
		switch p.kind {
		case "hop":
			pl.Name = fmt.Sprintf("Hop %d", p.ttl)
		case "gateway":
			pl.Name = "Your router"
		case "lan":
			pl.Name = p.label
			if pl.Name == "" {
				pl.Name = "LAN address"
			}
		default:
			pl.Name = p.label
		}
		if pl.Name == "" {
			pl.Name = pl.IP
		}
		n, lost, ok, sum := 0, 0, 0, 0.0
		for _, v := range p.now.last(perMin) {
			n++
			if v < 0 {
				lost++
			} else {
				ok++
				sum += v
			}
		}
		if n > 0 {
			pl.Loss60 = human.Round1(human.Pct(lost, n))
		}
		if ok > 0 {
			pl.Avg60 = human.Round1(sum / float64(ok))
		}
		out = append(out, pl)
	}
	// a.order is the router, the LAN addresses, the hops by TTL, then the targets. The hops
	// being watched that never answered a traceroute aren't pinged, so
	// they're not in the PING lines: they go in among the hops as silent.
	pinged := map[int]bool{}
	for _, p := range a.order {
		if p.kind == "hop" {
			pinged[p.ttl] = true
		}
	}
	var silent []int
	for ttl := 1; ttl <= a.hopsWatched && ttl <= len(a.hopTrace); ttl++ {
		if h := a.hopTrace[ttl-1]; h.Reached {
			break
		} else if h.IP == "" && !pinged[ttl] {
			silent = append(silent, ttl)
		}
	}
	for _, p := range a.order {
		for p.kind != "gateway" && p.kind != "lan" && len(silent) > 0 && (p.kind != "hop" || silent[0] < p.ttl) {
			out = append(out, ProbeLive{Kind: "hop", TTL: silent[0], Name: fmt.Sprintf("Hop %d", silent[0]), Spark: []float64{}})
			silent = silent[1:]
		}
		add(p)
	}
	for _, ttl := range silent { // no targets in the PING lines yet
		out = append(out, ProbeLive{Kind: "hop", TTL: ttl, Name: fmt.Sprintf("Hop %d", ttl), Spark: []float64{}})
	}
	return out
}

// watching keeps the traceroute the hops being watched came from.
func (a *Analyser) watching(hops []netprobe.Hop) {
	a.hopTrace = append(a.hopTrace[:0], hops...)
}

// lastChecks keeps the latest DNS or TCP checks, for the status.
func lastChecks(cs []logstore.Check) []logstore.Check {
	return append([]logstore.Check(nil), cs...)
}
