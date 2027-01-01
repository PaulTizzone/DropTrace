// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Dynamic setup measures the connection once, while it's healthy, and keeps
// the result as baseline.json beside the logs (it's state, not config). The
// "auto" limits (LATENCY_HIGH, LATENCY_SEVERE, JITTER_HIGH) come from it, per
// target. It locks in: nothing re-measures by itself once it has succeeded.
// Only `droptrace setup` (or Re-measure in the app) does.
//
// The monitor measures from its own pings, so there's no extra traffic: the
// first few minutes after a start with DYNAMIC_SETUP on and no baseline. If
// the connection isn't healthy then, it tries again an hour later (and on
// every start) until it succeeds once.

const (
	baselinePings = 250 // pings per target, so p95 means something
	baselineMin   = 5 * time.Minute
	baselineMax   = 30 * time.Minute
	RetryAfter    = time.Hour
	// Floors for the "auto" limits, so a baseline taken on a quiet afternoon
	// doesn't turn ordinary evening congestion into high latency.
	highFloorMs    = 40
	highOverMedian = 30
	severeFloorMs  = 100
)

// BaselineFor is how long a baseline measures: long enough for baselinePings
// pings per target, at least 5 minutes, at most 30.
func BaselineFor(cfg *config.Config) time.Duration {
	d := time.Duration(baselinePings) * cfg.PingEvery
	return min(max(d, baselineMin), baselineMax)
}

// Limits works out the high, severe and jitter limits from a measurement.
func Limits(median, p95, jitter float64) (high, severe, jit float64) {
	high = math.Max(math.Max(p95*1.5, median+highOverMedian), highFloorMs)
	severe = math.Max(high*2.5, severeFloorMs)
	jit = math.Max(jitter*3, 10)
	return human.Round1(high), human.Round1(severe), human.Round1(jit)
}

// ProbeBase is one probe's (or the internet's) measured normal.
type ProbeBase struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"` // target, target6, gateway, hop, internet, ipv6
	Samples  int     `json:"samples"`
	Loss     float64 `json:"loss_pct"`
	Median   float64 `json:"median_ms"`
	P95      float64 `json:"p95_ms"`
	Jitter   float64 `json:"jitter_ms"`
	High     float64 `json:"high_ms"`      // max(p95 x 1.5, median + 30, 40)
	Severe   float64 `json:"severe_ms"`    // max(high x 2.5, 100)
	JitLimit float64 `json:"jitter_limit"` // max(jitter x 3, 10)
}

// Baseline is what dynamic setup measured.
type Baseline struct {
	Format     int                  `json:"format"` // config.StateFormat
	Measured   int64                `json:"measured"`
	Seconds    float64              `json:"seconds"`
	Version    string               `json:"version"`
	PingEvery  float64              `json:"ping_every"`
	Probes     map[string]ProbeBase `json:"probes"`
	ISPHop     string               `json:"isp_hop,omitempty"`     // key of the first hop past your network
	DNSMs      float64              `json:"dns_ms,omitempty"`      // median lookup time
	TCPMs      float64              `json:"tcp_ms,omitempty"`      // median connect time
	IPv6       bool                 `json:"ipv6"`                  // IPv6 targets answered
	CGNATCheck string               `json:"cgnat_check,omitempty"` // "yes" or "no": tracing the public IP (checkCGNAT)
	Connection string               `json:"connection,omitempty"`
	From       int64                `json:"from,omitempty"`    // when it came into force; 0 for the first, which covers the days before it too
	Earlier    []*Baseline          `json:"earlier,omitempty"` // the ones it replaced, oldest first (baselines.go)
}

// targetPings is the fewest pings any internet target got while measuring.
func (bl *Baseline) targetPings() int {
	n := 0
	for _, p := range bl.Probes {
		if p.Kind == "target" && (n == 0 || p.Samples < n) {
			n = p.Samples
		}
	}
	return n
}

func BaselinePath(logDir string) string { return filepath.Join(logDir, config.BaselineFile) }

// LoadBaseline reads the current baseline, with those it replaced.
func LoadBaseline(logDir string) (*Baseline, error) {
	b, err := os.ReadFile(BaselinePath(logDir))
	if err != nil {
		return nil, err
	}
	return parseBaseline(BaselinePath(logDir), b)
}

// SaveBaseline makes bl the baseline from now on. The one it replaces is kept
// with it, for the days it was in force (baselines.go).
func SaveBaseline(logDir string, bl *Baseline) error {
	return saveBaseline(logDir, bl, time.Now())
}

func saveBaseline(logDir string, bl *Baseline, now time.Time) error {
	old, err := readBaseline(logDir)
	if err != nil {
		return fmt.Errorf("couldn't read the baseline it replaces, which has to be kept: %w", err)
	}
	bl.replaces(old, now)
	bl.Format = config.StateFormat
	b, err := json.MarshalIndent(bl, "", "  ")
	if err != nil {
		return err
	}
	// This can run as root or an administrator, in a folder the service's
	// user can change: no write follows a link (platform/nofollow.go, #30).
	if err := platform.CheckLogFolder(logDir); err != nil {
		return err
	}
	return platform.WriteNewThenReplace(BaselinePath(logDir), append(b, '\n'), 0o640)
}

// limit is the baseline's high or severe latency for a subject, or 0.
func (bl *Baseline) limit(key string, severe bool) float64 {
	if bl == nil {
		return 0
	}
	p, ok := bl.Probes[key]
	if !ok {
		return 0
	}
	if severe {
		return p.Severe
	}
	return p.High
}

// jitterLimit is the baseline's jitter limit for a subject, or 0.
func (bl *Baseline) jitterLimit(key string) float64 {
	if bl == nil {
		return 0
	}
	return bl.Probes[key].JitLimit
}

// FromHops records what the route says: the first hop past your network.
func (bl *Baseline) FromHops(hops []netprobe.Hop, keyOf func(netprobe.Hop) string) {
	for i, h := range hops {
		if h.IP == "" {
			continue
		}
		if bl.ISPHop == "" && !netprobe.HomeAddr(net.ParseIP(h.IP)) && i > 0 {
			bl.ISPHop = keyOf(h)
		}
	}
}

// Describe is the baseline as text, for `check` and `setup`.
func (bl *Baseline) Describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Measured %s over %s.\n", time.Unix(bl.Measured, 0).Format("2006-01-02 15:04"), human.Dur(time.Duration(bl.Seconds)*time.Second))
	order := map[string]int{"internet": 0, "ipv6": 1, "target": 2, "target6": 3, "gateway": 4, "lan": 5, "hop": 6}
	keys := human.SortedKeys(bl.Probes)
	sort.SliceStable(keys, func(a, c int) bool { return order[bl.Probes[keys[a]].Kind] < order[bl.Probes[keys[c]].Kind] })
	fmt.Fprintf(&b, "  %-32s %6s %8s %8s %8s %8s %8s\n", "", "pings", "median", "p95", "jitter", "high", "severe")
	for _, k := range keys {
		p := bl.Probes[k]
		name := p.Name
		if k == bl.ISPHop {
			name += " (ISP)"
		}
		if p.Median == 0 {
			fmt.Fprintf(&b, "  %-32s no replies\n", human.Truncate(name, 32))
			continue
		}
		fmt.Fprintf(&b, "  %-32s %6d %6sms %6sms %6sms %6sms %6sms\n", human.Truncate(name, 32), p.Samples, human.Ms(p.Median), human.Ms(p.P95), human.Ms(p.Jitter), human.Ms(p.High), human.Ms(p.Severe))
	}
	var extra []string
	if bl.DNSMs > 0 {
		extra = append(extra, "DNS lookups "+human.Ms(bl.DNSMs)+"ms")
	}
	if bl.TCPMs > 0 {
		extra = append(extra, "TCP connects "+human.Ms(bl.TCPMs)+"ms")
	}
	if bl.IPv6 {
		extra = append(extra, "IPv6 works")
	}
	switch bl.CGNATCheck {
	case "yes":
		extra = append(extra, "public IP not on your equipment (CGNAT)")
	case "no":
		extra = append(extra, "public IP on your equipment (no CGNAT)")
	}
	if bl.Connection != "" {
		extra = append(extra, bl.Connection)
	}
	if len(extra) > 0 {
		b.WriteString("  " + strings.Join(extra, " · ") + "\n")
	}
	return b.String()
}

// BaselineSummary is the baseline in a line.
func BaselineSummary(bl *Baseline) string {
	in, ok := bl.Probes["internet"]
	if !ok {
		return "measured"
	}
	return fmt.Sprintf("internet latency %sms (high from %sms, severe from %sms), jitter %sms",
		human.Ms(in.Median), human.Ms(in.High), human.Ms(in.Severe), human.Ms(in.Jitter))
}
