package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The ISP fault report: what the PDF, the text summary and the evidence
// ZIP's CSVs add on top of the dashboard's numbers. Sections, in order:
// service details, test method, baseline vs observed, fault summary, every
// incident, supporting evidence, appendix.

// ReportMethod is how the evidence was gathered, for the report's method section.
type ReportMethod struct {
	PingEvery     float64 `json:"ping_every"`
	PingTimeout   float64 `json:"ping_timeout"`
	DropAfter     int     `json:"drop_after"`
	HopCount      int     `json:"hop_count"`
	HopAuto       bool    `json:"hop_auto,omitempty"`
	Gateway       string  `json:"gateway"`
	TraceEvery    float64 `json:"trace_every"`
	DNSEvery      float64 `json:"dns_every"`
	TCPEvery      float64 `json:"tcp_every"`
	PublicIPEvery float64 `json:"public_ip_every,omitempty"`
	Connection    string  `json:"connection,omitempty"`
	LatencyLimits string  `json:"latency_limits"`
	ClockWarnings int     `json:"clock_warnings"`
	Partial       bool    `json:"partial,omitempty"` // the Viewer, from logs without their settings: only what the logs record is known
}

func reportMethod(cfg *Config, bl *Baseline, events []Rec) ReportMethod {
	m := ReportMethod{PingEvery: cfg.PingEvery.Seconds(), PingTimeout: cfg.PingTimeout.Seconds(), DropAfter: cfg.DropAfter,
		HopCount: cfg.HopCount, HopAuto: cfg.HopAuto, Gateway: cfg.Gateway, TraceEvery: cfg.TraceEvery.Seconds(), DNSEvery: cfg.DNSEvery.Seconds(), TCPEvery: cfg.TCPEvery.Seconds()}
	if cfg.PublicIP {
		m.PublicIPEvery = cfg.PublicIPEvery.Seconds()
	}
	if bl != nil {
		m.Connection = bl.Connection
	}
	if m.Connection == "" {
		m.Connection = wiredOrWifi(cfg.Interface)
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
		if bl == nil {
			m.LatencyLimits = ""
		}
		if m.Connection == wiredOrWifi(cfg.Interface) && bl == nil {
			m.Connection = ""
		}
	}
	return m
}

// IncidentRow is an incident with the dropout inside it, if there was one.
type IncidentRow struct {
	Rec
	Location string // lan, line, isp, icmp, unknown, or "" (no dropout)
	Verdict  string
	Evidence string
	Hops     []Hop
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

func incEnd(e Rec, now int64) int64 {
	if e.End != 0 {
		return e.End
	}
	return now
}

// reportIncidents pairs each incident with the dropout that happened in it.
func reportIncidents(rep *Report) []IncidentRow {
	var drops []Rec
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
			r := Rec{Type: "incident", ID: d.ID, Start: d.Start, End: d.End, Sev: "high", Title: "Dropout"}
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
	Worst      []string       // the worst hours, as text
}

func faultSummary(rep *Report, incs []IncidentRow) FaultSummary {
	f := FaultSummary{BySeverity: map[string]int{}, ByLocation: rep.Totals.Verdicts}
	for _, in := range incs {
		f.Incidents++
		f.BySeverity[in.Sev]++
		if sevRank(in.Sev) >= 2 {
			f.HourInc[time.Unix(in.Start, 0).Hour()]++
		}
	}
	type cell struct {
		label string
		down  float64
		inc   int
	}
	byDate := map[string]*cell{}
	for _, p := range rep.Series {
		if !p.Has || p.Down == 0 {
			continue
		}
		t := time.Unix(p.T, 0)
		f.HourDown[t.Hour()] += float64(p.Down)
		k := t.Format("Mon 2 Jan, 15:00")
		if byDate[k] == nil {
			byDate[k] = &cell{label: k + "-" + fmt.Sprintf("%02d:00", (t.Hour()+1)%24)}
		}
		byDate[k].down += float64(p.Down)
	}
	for _, in := range incs {
		if sevRank(in.Sev) < 2 {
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
		s := c.label + ": " + fmtDur(time.Duration(c.down)*time.Second) + " down"
		if c.inc > 0 {
			s += ", " + plural("incident", c.inc)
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

func writeCSV(w io.Writer, table string, rep *Report, store *Store) error {
	c := safeCSV{csv.NewWriter(w)}
	f1 := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	switch table {
	case "incidents":
		c.Write([]string{"start", "end", "duration_s", "severity", "title", "steps", "location", "verdict", "evidence", "failing", "traceroute"})
		for _, in := range reportIncidents(rep) {
			end := incEnd(in.Rec, rep.Generated)
			var hops []string
			for _, h := range in.Hops {
				hops = append(hops, strings.TrimSpace(fmt.Sprintf("%d %s", h.TTL, h.IP)))
			}
			loc := ""
			if in.Location != "" {
				loc = layerNames[in.Location]
			}
			c.Write([]string{ts(in.Start), ts(in.End), strconv.FormatInt(end-in.Start, 10), in.Sev, in.Title, in.chain(), loc, in.Verdict, in.Evidence,
				strings.ReplaceAll(in.failing(), "\n", "; "), strings.Join(hops, " | ")})
		}
	case "events":
		c.Write([]string{"start", "end", "duration_s", "type", "title", "detail", "location", "verdict", "evidence", "during_dropout"})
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
				loc = layerNames[e.Layer]
			}
			c.Write([]string{ts(evStart(e)), ts(e.End), dur, e.Type, e.Title, e.Detail, loc, e.Verdict, e.Evidence, strconv.FormatBool(e.Reason == "during-dropout")})
		}
	case "minutes":
		c.Write([]string{"minute", "pings_sent", "replies", "loss_pct", "latency_avg_ms", "latency_min_ms", "latency_max_ms", "jitter_ms",
			"down_s", "ipv6_down_s", "dns_checks", "dns_ok", "dns_ms", "tcp_checks", "tcp_ok", "tcp_ms", "degraded"})
		mins, _ := store.ReadRecs(time.Unix(rep.From, 0), time.Unix(rep.To, 0), false)
		for _, m := range mins {
			row := []string{ts(m.U), "", "", "", "", "", "", "", strconv.Itoa(m.Down), strconv.Itoa(m.Down6), "", "", "", "", "", "", m.Deg}
			if s := m.I; s != nil {
				row[1], row[2], row[3] = strconv.Itoa(s.Sent), strconv.Itoa(s.Recv), f1(round2(s.Loss()))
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
		c.Write([]string{"time", "mode", "download_mbps", "upload_mbps", "download_capped", "upload_capped", "idle_ms", "download_loaded_ms", "upload_loaded_ms", "connection", "server", "download_mb", "upload_mb"})
		for _, s := range rep.SpeedTests {
			c.Write([]string{ts(s.At), s.Mode, f1(s.DownMbps), f1(s.UpMbps), strconv.FormatBool(s.DownCapped), strconv.FormatBool(s.UpCapped),
				f1(s.IdleMs), f1(s.DownLoadMs), f1(s.UpLoadMs), s.Connection, s.Server, f1(s.DownMB), f1(s.UpMB)})
		}
	default:
		return fmt.Errorf("unknown table %q (use %s)", table, strings.Join(csvTables, ", "))
	}
	c.Flush()
	return c.Error()
}

// ---- `droptrace export` ----

// cmdExport is `droptrace export pdf|zip|csv|txt|log [--days N | --from D [--to D]]
// [--table T] [--out FILE]`: everything the Export page makes, from the command line.
func cmdExport(cfgPath string, opts []string) int {
	if len(opts) == 0 {
		fmt.Fprintln(os.Stderr, "usage: export pdf|zip|csv|txt|log|viewer [--days N | --from YYYY-MM-DD [--to YYYY-MM-DD]] [--table incidents|events|minutes|speedtests] [--out FILE]")
		return 1
	}
	kind := strings.ToLower(opts[0])
	days, table, out, fromS, toS := 7, "incidents", "", "", ""
	for i := 1; i < len(opts); i++ {
		arg := func() string {
			if i+1 >= len(opts) {
				fmt.Fprintf(os.Stderr, "%s: %s needs a value\n", progName, opts[i])
				os.Exit(1)
			}
			i++
			return opts[i]
		}
		switch o := opts[i]; o {
		case "--days":
			n, err := strconv.Atoi(arg())
			if err != nil || n < 1 {
				fmt.Fprintf(os.Stderr, "%s: --days takes a number of days\n", progName)
				return 1
			}
			days = n
		case "--from":
			fromS = arg()
		case "--to":
			toS = arg()
		case "--table":
			table = arg()
		case "--out", "-o":
			out = arg()
		default:
			fmt.Fprintf(os.Stderr, "%s: export doesn't take %q\n", progName, o)
			return 1
		}
	}
	now := time.Now()
	from, to := startOfDay(now).AddDate(0, 0, -(days-1)), now
	if fromS != "" {
		var err error
		if from, err = parseWhen(fromS, false); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 1
		}
		if toS != "" {
			if to, err = parseWhen(toS, true); err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
				return 1
			}
		}
	}
	cfg := mustConfig(cfgPath)
	store := &Store{dir: cfg.LogDir}
	ext := map[string]string{"pdf": ".pdf", "zip": ".zip", "csv": ".csv", "txt": ".txt", "log": ".log", "viewer": ".zip"}[kind]
	if ext == "" {
		fmt.Fprintf(os.Stderr, "%s: export makes pdf, zip, csv, txt, log or viewer (got %q)\n", progName, kind)
		return 1
	}
	if out == "" {
		what := map[string]string{"pdf": "report", "zip": "evidence", "txt": "summary", "log": "log", "csv": table, "viewer": "viewer"}[kind]
		out = exportName(what, from, to) + ext
	}
	write := func(w io.Writer) error {
		if kind == "log" {
			writeLogText(w, store, from, to, logMatcher("", ""))
			return nil
		}
		if kind == "viewer" {
			return writeViewerExport(w, cfg, store, from, to, false)
		}
		rep := buildReport(cfg, store, from, to, nil)
		var err error
		switch kind {
		case "pdf":
			_, err = w.Write(renderPDF(rep))
		case "zip":
			err = writeZip(w, cfg, store, rep)
		case "txt":
			_, err = io.WriteString(w, summaryText(rep))
		case "csv":
			err = writeCSV(w, table, rep, store)
		}
		return err
	}
	var err error
	if out == "-" {
		err = write(os.Stdout)
	} else {
		err = writeOutput(out, write)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
		return 1
	}
	if out != "-" {
		fmt.Fprintf(os.Stderr, "Saved %s (%s to %s)\n", out, from.Format("2006-01-02"), to.Add(-time.Second).Format("2006-01-02"))
	}
	return 0
}
