// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The ISP fault report: what the PDF, the text summary and the evidence
// ZIP's CSVs add on top of the dashboard's numbers. Sections, in order:
// service details, test method, baseline vs observed, fault summary, every
// incident, supporting evidence, appendix.

// ReportMethod is how the evidence was gathered, for the report's method section.
type ReportMethod struct {
	PingEvery     float64   `json:"ping_every"`
	PingTimeout   float64   `json:"ping_timeout"`
	DropAfter     int       `json:"drop_after"` // rounds in a row that make a dropout, as the period ended
	HopCount      int       `json:"hop_count"`
	HopAuto       bool      `json:"hop_auto,omitempty"`
	Gateway       string    `json:"gateway"`
	TraceEvery    float64   `json:"trace_every"`
	DNSEvery      float64   `json:"dns_every"`
	TCPEvery      float64   `json:"tcp_every"`
	TLSEvery      float64   `json:"tls_every,omitempty"`
	MTUEvery      float64   `json:"mtu_every,omitempty"`
	PublicIPEvery float64   `json:"public_ip_every,omitempty"`
	Connection    string    `json:"connection,omitempty"`
	LatencyLimits string    `json:"latency_limits"`
	ClockWarnings int       `json:"clock_warnings"`
	Drops         []DropRun `json:"drop_after_changes,omitempty"` // when the count changed in the period: each, and from when
	Partial       bool      `json:"partial,omitempty"`            // the Viewer, from logs without their settings: only what the logs record is known
}

// setDrops takes the dropout counts the logs say were in force, in place of
// the one set now.
func (m *ReportMethod) setDrops(drops []DropRun) {
	if len(drops) == 0 {
		return
	}
	m.DropAfter = drops[len(drops)-1].After
	if len(drops) > 1 {
		m.Drops = drops
	}
}

// DropText is how many of unit ("ping") in a row made a dropout, with when
// that changed: "2 pings in a row (3 from 29 Dec 2026 12:04)".
func (m ReportMethod) DropText(unit string) string {
	if len(m.Drops) < 2 {
		return human.Plural(unit, m.DropAfter) + " in a row"
	}
	var later []string
	for _, d := range m.Drops[1:] {
		later = append(later, fmt.Sprintf("%d from %s", d.After, time.Unix(d.From, 0).Format("2 Jan 2006 15:04")))
	}
	return human.Plural(unit, m.Drops[0].After) + " in a row (" + strings.Join(later, ", ") + ")"
}

func reportMethod(cfg *config.Config, bl *Baseline, events []logstore.Rec) ReportMethod {
	m := ReportMethod{PingEvery: cfg.PingEvery.Seconds(), PingTimeout: cfg.PingTimeout.Seconds(), DropAfter: cfg.DropAfter,
		HopCount: cfg.HopCount, HopAuto: cfg.HopAuto, Gateway: cfg.Gateway, TraceEvery: cfg.TraceEvery.Seconds(), DNSEvery: cfg.DNSEvery.Seconds(), TCPEvery: cfg.TCPEvery.Seconds()}
	if len(cfg.TLSChecks) > 0 {
		m.TLSEvery = cfg.TLSEvery.Seconds()
	}
	m.MTUEvery = cfg.MTUEvery.Seconds()
	if cfg.PublicIP {
		m.PublicIPEvery = cfg.PublicIPEvery.Seconds()
	}
	if bl != nil {
		m.Connection = bl.Connection
	}
	if m.Connection == "" {
		m.Connection = platform.WiredOrWifi(cfg.Interface)
	}
	switch {
	case cfg.LatencyHigh > 0 || cfg.LatencySevere > 0 || cfg.JitterHigh > 0:
		m.LatencyLimits = "set by hand"
	case bl != nil:
		m.LatencyLimits = "measured from this connection on " + time.Unix(bl.Measured, 0).Format("2 Jan 2006")
	default:
		m.LatencyLimits = "standard (latency 150 / 400 ms, jitter 30 ms)"
	}
	for _, e := range events {
		if e.Type == "clock" {
			m.ClockWarnings++
		}
	}
	if cfg.Origin != nil && cfg.Origin.Partial {
		// Only what the logs' MONITOR STARTED line says is known.
		m.Partial = true
		m.Gateway, m.HopCount, m.HopAuto, m.DNSEvery, m.TCPEvery, m.PublicIPEvery = "", 0, false, 0, 0, 0
		m.TLSEvery, m.MTUEvery = 0, 0
		if bl == nil {
			m.LatencyLimits = ""
		}
		if m.Connection == platform.WiredOrWifi(cfg.Interface) && bl == nil {
			m.Connection = ""
		}
	}
	return m
}

// IncidentRow is an incident with the dropout inside it, if there was one.
type IncidentRow struct {
	logstore.Rec
	Location string // lan, line, isp, icmp, unknown, or "" (no dropout)
	Verdict  string
	Evidence string
	Hops     []netprobe.Hop
}

func (r IncidentRow) chain() string {
	var seen []string
	for _, s := range r.Steps {
		if s.End {
			continue
		}
		dup := false
		for _, x := range seen {
			dup = dup || x == s.Title
		}
		if !dup {
			seen = append(seen, s.Title)
		}
	}
	return strings.Join(seen, " > ")
}

// failing is what the steps say failed: "8.8.8.8 (Google), 4 lost in a row; ...".
func (r IncidentRow) failing() string {
	var out []string
	for _, s := range r.Steps {
		if s.End || s.Detail == "" {
			continue
		}
		d := s.Title + ": " + s.Detail
		if s.Repeats > 0 {
			d += fmt.Sprintf(" (+%d repeats)", s.Repeats)
		}
		out = append(out, d)
		if len(out) == 4 {
			break
		}
	}
	return strings.Join(out, "\n")
}

func incEnd(e logstore.Rec, now int64) int64 {
	if e.End != 0 {
		return e.End
	}
	return now
}

// reportIncidents pairs each incident with the dropout that happened in it.
func reportIncidents(rep *Report) []IncidentRow {
	var drops []logstore.Rec
	for _, e := range rep.Events {
		if e.Type == "dropout" {
			drops = append(drops, e)
		}
	}
	var out []IncidentRow
	for _, e := range rep.Events {
		if e.Type != "incident" {
			continue
		}
		row := IncidentRow{Rec: e}
		end := incEnd(e, rep.Generated)
		for _, d := range drops {
			if d.Start >= e.Start-10 && d.Start <= end {
				row.Location, row.Verdict, row.Evidence, row.Hops = d.Layer, d.Verdict, d.Evidence, d.Hops
				if row.Location == "" {
					row.Location = "ongoing"
				}
				break
			}
		}
		out = append(out, row)
	}
	// A dropout no incident covers (data from before the rules engine) is
	// still listed, as a high one.
	for _, d := range drops {
		covered := false
		for _, in := range out {
			if d.Start >= in.Start-10 && d.Start <= incEnd(in.Rec, rep.Generated) {
				covered = true
				break
			}
		}
		if !covered {
			r := logstore.Rec{Type: "incident", ID: d.ID, Start: d.Start, End: d.End, Sev: "high", Title: "Dropout"}
			loc := d.Layer
			if loc == "" {
				loc = "ongoing"
			}
			out = append(out, IncidentRow{Rec: r, Location: loc, Verdict: d.Verdict, Evidence: d.Evidence, Hops: d.Hops})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Start < out[b].Start })
	return out
}

var severityOrder = []string{"critical", "high", "medium", "low", "info"}

// FaultSummary is the report's fault section in numbers.
type FaultSummary struct {
	Incidents  int
	BySeverity map[string]int
	ByLocation map[string]int // dropouts by where they happened
	HourDown   [24]float64    // seconds down by hour of day
	HourInc    [24]int        // medium or worse incidents by hour of day
	BarInc     []int          // the same by the hour, day, week or month they started in, as rep.Bars
	Worst      []string       // the worst hours, as text
}

func faultSummary(rep *Report, incs []IncidentRow) FaultSummary {
	f := FaultSummary{BySeverity: map[string]int{}, ByLocation: rep.Totals.Verdicts, BarInc: make([]int, len(rep.Bars))}
	for _, in := range incs {
		if in.NotCounted {
			continue // set off by a DropTrace speed test (#75)
		}
		f.Incidents++
		f.BySeverity[in.Sev]++
		if sevRank(in.Sev) >= 2 {
			f.HourInc[time.Unix(in.Start, 0).Hour()]++
			if len(rep.Bars) > 0 {
				f.BarInc[barAt(rep.Bars, in.Start)]++
			}
		}
	}
	type cell struct {
		label string
		down  float64
		inc   int
	}
	byDate := map[string]*cell{}
	// From the dropouts' own times: over a long period the charts' points are
	// hours apart.
	for _, d := range rep.Events {
		if d.Type != "dropout" {
			continue
		}
		start, end := max(d.Start, rep.From), min(incEnd(d, rep.Generated), rep.To)
		for t := unitStart(UnitHour, time.Unix(start, 0)); t.Unix() < end; {
			next := unitNext(UnitHour, t)
			down := float64(overlap(start, end, t.Unix(), next.Unix()))
			f.HourDown[t.Hour()] += down
			k := t.Format("Mon 2 Jan, 15:00")
			if byDate[k] == nil {
				byDate[k] = &cell{label: k + "-" + fmt.Sprintf("%02d:00", (t.Hour()+1)%24)}
			}
			byDate[k].down += down
			t = next
		}
	}
	for _, in := range incs {
		if sevRank(in.Sev) < 2 || in.NotCounted {
			continue
		}
		k := time.Unix(in.Start, 0).Format("Mon 2 Jan, 15:00")
		if c := byDate[k]; c != nil {
			c.inc++
		}
	}
	var cells []*cell
	for _, c := range byDate {
		cells = append(cells, c)
	}
	sort.Slice(cells, func(a, b int) bool {
		return cells[a].down > cells[b].down || (cells[a].down == cells[b].down && cells[a].label < cells[b].label)
	})
	for i, c := range cells {
		if i == 5 {
			break
		}
		s := c.label + ": " + human.Dur(time.Duration(c.down)*time.Second) + " down"
		if c.inc > 0 {
			s += ", " + human.Plural("incident", c.inc)
		}
		f.Worst = append(f.Worst, s)
	}
	return f
}

func sevRank(s string) int {
	switch s {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

// ---- CSVs (in the evidence ZIP, and `export csv`) ----

var csvTables = []string{"incidents", "events", "minutes", "speedtests"}

func ts(u int64) string {
	if u == 0 {
		return ""
	}
	return time.Unix(u, 0).Format("2006-01-02 15:04:05 -0700")
}

// csvSafe stops a spreadsheet running a cell as a formula: text starting
// with = + - @ or a tab/return gets a leading ' (numbers are left alone).
func csvSafe(v string) string {
	if v == "" {
		return v
	}
	// Spreadsheets skip leading spaces and line breaks before a formula too.
	t := strings.TrimLeft(v, " \n")
	if v[0] != '\n' && (t == "" || !strings.ContainsRune("=+-@\t\r", rune(t[0]))) {
		return v
	}
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return v
	}
	return "'" + v
}

// safeCSV is a csv.Writer whose every cell goes through csvSafe.
type safeCSV struct{ *csv.Writer }

func (c safeCSV) Write(row []string) error {
	out := make([]string, len(row))
	for i, v := range row {
		out[i] = csvSafe(v)
	}
	return c.Writer.Write(out)
}

func WriteCSV(w io.Writer, table string, rep *Report, cfg *config.Config, store *logstore.Store) error {
	c := safeCSV{csv.NewWriter(w)}
	f1 := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	switch table {
	case "incidents":
		c.Write([]string{"start", "end", "duration_s", "severity", "title", "steps", "location", "verdict", "evidence", "failing", "traceroute", "note"})
		for _, in := range reportIncidents(rep) {
			end := incEnd(in.Rec, rep.Generated)
			var hops []string
			for _, h := range in.Hops {
				hops = append(hops, strings.TrimSpace(fmt.Sprintf("%d %s", h.TTL, h.IP)))
			}
			loc := ""
			if in.Location != "" {
				loc = LayerNames[in.Location]
			}
			c.Write([]string{ts(in.Start), ts(in.End), strconv.FormatInt(end-in.Start, 10), in.Sev, in.Title, in.chain(), loc, in.Verdict, in.Evidence,
				strings.ReplaceAll(in.failing(), "\n", "; "), strings.Join(hops, " | "), DuringText(in.Rec)})
		}
	case "events":
		c.Write([]string{"start", "end", "duration_s", "type", "title", "detail", "location", "verdict", "evidence", "during_dropout", "note"})
		for _, e := range rep.Events {
			if e.Type == "incident" {
				continue
			}
			dur := ""
			if e.Start != 0 && e.End != 0 {
				dur = strconv.FormatInt(e.End-e.Start, 10)
			}
			loc := ""
			if e.Layer != "" {
				loc = LayerNames[e.Layer]
			}
			c.Write([]string{ts(logstore.EvStart(e)), ts(e.End), dur, e.Type, e.Title, e.Detail, loc, e.Verdict, e.Evidence, strconv.FormatBool(e.Reason == "during-dropout"), DuringText(e)})
		}
	case "minutes":
		c.Write([]string{"minute", "pings_sent", "replies", "loss_pct", "latency_avg_ms", "latency_min_ms", "latency_max_ms", "jitter_ms",
			"down_s", "ipv6_down_s", "dns_checks", "dns_ok", "dns_ms", "tcp_checks", "tcp_ok", "tcp_ms", "degraded"})
		mins, _, _, _ := Records(cfg, store.Dir, time.Unix(rep.From, 0), time.Unix(rep.To, 0), false)
		for _, m := range mins {
			row := []string{ts(m.U), "", "", "", "", "", "", "", strconv.Itoa(m.Down), strconv.Itoa(m.Down6), "", "", "", "", "", "", m.Deg}
			if s := m.I; s != nil {
				row[1], row[2], row[3] = strconv.Itoa(s.Sent), strconv.Itoa(s.Recv), f1(human.Round2(s.Loss()))
				if s.Recv > 0 {
					row[4], row[5], row[6], row[7] = f1(s.Avg), f1(s.Min), f1(s.Max), f1(s.Jit)
				}
			}
			if d := m.DNS; d != nil {
				row[10], row[11], row[12] = strconv.Itoa(d.N), strconv.Itoa(d.OK), f1(d.Ms)
			}
			if d := m.TCP; d != nil {
				row[13], row[14], row[15] = strconv.Itoa(d.N), strconv.Itoa(d.OK), f1(d.Ms)
			}
			c.Write(row)
		}
	case "speedtests":
		c.Write([]string{"time", "mode", "download_mbps", "upload_mbps", "download_capped", "upload_capped", "idle_ms", "download_loaded_ms", "upload_loaded_ms", "jitter_ms", "loss_pct", "connection", "provider", "server", "download_mb", "upload_mb", "result_url", "seconds", "scheduled"})
		secs := func(n int) string {
			if n <= 0 {
				return ""
			}
			return strconv.Itoa(n)
		}
		for _, s := range rep.SpeedTests {
			jit, loss := "", ""
			if s.JitterMs > 0 {
				jit = f1(s.JitterMs)
			}
			if s.LossPct != nil {
				loss = f1(*s.LossPct)
			}
			ms := func(v float64) string { // empty: not measured (#75)
				if v <= 0 {
					return ""
				}
				return f1(v)
			}
			c.Write([]string{ts(s.At), s.Mode, f1(s.DownMbps), f1(s.UpMbps), strconv.FormatBool(s.DownCapped), strconv.FormatBool(s.UpCapped),
				ms(s.IdleMs), ms(s.DownLoadMs), ms(s.UpLoadMs), jit, loss, s.Connection, s.Provider, s.Server, f1(s.DownMB), f1(s.UpMB), s.ResultURL, secs(s.Secs), s.Scheduled})
		}
	default:
		return fmt.Errorf("unknown table %q (use %s)", table, strings.Join(csvTables, ", "))
	}
	c.Flush()
	return c.Error()
}
