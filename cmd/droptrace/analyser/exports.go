// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"archive/zip"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// ParseWhen reads one end of a period, in the logs' time zone (time.Local):
// unix seconds, a day (YYYY-MM-DD: its start, or with end its end, the next
// day's start) or a day and a time to the minute (YYYY-MM-DDTHH:MM, or with
// a space, as typed on a command line).
func ParseWhen(s string, end bool) (time.Time, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(n, 0), nil
	}
	if t, err := time.ParseInLocation(human.DayFormat, s, time.Local); err == nil {
		if end {
			return t.AddDate(0, 0, 1), nil
		}
		return t, nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("can't read the time %q (use YYYY-MM-DD, \"YYYY-MM-DD HH:MM\" or unix seconds)", s)
}

// ExportName names a file of the period from to to: by its days when it
// starts at the start of a day and ends at the end of one (or now), and to
// the minute otherwise.
func ExportName(what string, from, to time.Time) string {
	dayStart := func(t time.Time) bool { return t.Equal(human.StartOfDay(t)) }
	if !dayStart(from) || !(dayStart(to) || !to.Before(human.ClockNow().Add(-time.Minute))) {
		const stamp = "2006-01-02-1504"
		t := to.Format(stamp)
		if from.Format(human.DayFormat) == to.Format(human.DayFormat) {
			t = to.Format("1504")
		}
		return "droptrace-" + what + "-" + from.Format(stamp) + "-to-" + t
	}
	f, t := from.Format(human.DayFormat), to.Add(-time.Second).Format(human.DayFormat)
	if f == t {
		return "droptrace-" + what + "-" + f
	}
	return "droptrace-" + what + "-" + f + "-to-" + t
}

// LogMatcher filters log entries (raw, events and system) by kind and free text.
func LogMatcher(kind, q string) func(logstore.LogEntry) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	prefix := func(body string, ps ...string) bool {
		for _, p := range ps {
			if strings.HasPrefix(body, p) {
				return true
			}
		}
		return false
	}
	contains := func(body string, ps ...string) bool {
		for _, p := range ps {
			if strings.Contains(body, p) {
				return true
			}
		}
		return false
	}
	var keep func(file, body string) bool
	// The kinds are the Logs tab's (web/index.html, #log-kind).
	switch kind {
	case "", "all":
	case "events":
		// What happened, without the measurements themselves.
		keep = func(file, body string) bool {
			switch file {
			case logstore.EventsExt:
				return true
			case logstore.SystemExt:
				return prefix(body, "WARNING", "CLEANUP", "SETTINGS CHANGED", "PROFILES ", "UPDATED", "REINSTALLED", "UPDATE STARTED", "UPDATE CANCELLED", "UPDATE FAILED")
			}
			return !prefix(body, "PING ", "DNS ", "TCP ", "TLS ", "MTU ", "PUBLIC IP ", "TRACEROUTE ", "SETTINGS ", "DROPTRACE ", "TRAFFIC ") && !(prefix(body, "WIFI ") && strings.Contains(body, " signal "))
		}
	case "dropouts":
		keep = func(_, body string) bool {
			return contains(body, "DROPOUT", "CONNECTION RESTORED", "IPV6 RESTORED") || prefix(body, "VERDICT")
		}
	case "missed":
		keep = func(_, body string) bool { return targetMissed(body) || prefix(body, "TARGET DOWN", "TARGET UP") }
	case "hits":
		// The raw log's failures (what .hits.log held): the rounds when a
		// target missed, the dropouts with their traceroutes, and the lines
		// that say who measured and how.
		keep = func(file, body string) bool {
			return file == logstore.RawExt && (targetMissed(body) || prefix(body, "*** DROPOUT DETECTED", "*** CONNECTION RESTORED",
				"TRACEROUTE (dropout)", "TRACEROUTE (restored)", "DROPTRACE ", "START ", "SETTINGS ", "STOP "))
		}
	case "pings":
		keep = func(_, body string) bool { return prefix(body, "PING ") }
	case "traceroute":
		keep = func(_, body string) bool { return prefix(body, "TRACEROUTE") }
	case "dns":
		keep = func(_, body string) bool { return contains(body, "DNS") && !prefix(body, "SETTINGS ") }
	case "tcp":
		keep = func(_, body string) bool { return contains(body, "TCP") && !prefix(body, "SETTINGS ") }
	case "tls":
		keep = func(_, body string) bool { return contains(body, "TLS") && !prefix(body, "SETTINGS ") }
	case "network":
		// The public IP, the router and the route: the raw log's checks and
		// what the analyser made of them (NETWORK: logs up to v0.8.0-beta).
		keep = func(_, body string) bool {
			return prefix(body, "PUBLIC IP", "ROUTER ", "ROUTE CHANGED", "CGNAT", "NO CGNAT", "NETWORK ", "MTU ", "PATH MTU") || contains(body, "Public IP", "Route changed", "Path MTU")
		}
	case "speedtests":
		keep = func(_, body string) bool {
			return prefix(body, "SPEEDTEST ") || contains(body, "Speed test", "speed test scheduled")
		}
	case "adapter":
		keep = func(_, body string) bool {
			return prefix(body, "ADAPTER", "ADDRESS ", "WIFI", "SLEEP", "RESUME") || contains(body, "Network adapter", "Wi-Fi disconnected", "Address changed", "IPv6 prefix changed")
		}
	case "traffic":
		keep = func(_, body string) bool { return prefix(body, "TRAFFIC ") }
	case "alerts":
		keep = func(_, body string) bool { return prefix(body, "ALERT ") }
	case "diagnostics": // changes to the person's own entries (#100)
		keep = func(file, body string) bool { return file == logstore.RawExt && prefix(body, "DIAGNOSTICS ") }
	case "system":
		keep = func(file, _ string) bool { return file == logstore.SystemExt }
	case "settings":
		keep = func(file, body string) bool {
			return file == logstore.SystemExt && prefix(body, "SETTINGS CHANGED", "PROFILES ")
		}
	case "updates":
		keep = func(file, body string) bool {
			return file == logstore.SystemExt && prefix(body, "UPDATE", "REINSTALLED")
		}
	case "signins":
		keep = func(file, body string) bool { return file == logstore.SystemExt && prefix(body, "WEB LOGIN") }
	default:
		k := strings.ToUpper(kind)
		keep = func(_, body string) bool { return strings.Contains(body, k) }
	}
	return func(e logstore.LogEntry) bool {
		if keep != nil {
			body := e.Text
			if len(body) > 28 {
				body = body[28:]
			}
			if !keep(e.File, body) {
				return false
			}
		}
		return q == "" || strings.Contains(strings.ToLower(e.Text), q)
	}
}

// targetMissed says whether a PING line has a target that didn't answer
// (the targets are the replies with no "router" or "hopN" before them).
func targetMissed(body string) bool {
	rest, ok := strings.CutPrefix(body, "PING ")
	if !ok {
		return false
	}
	for _, seg := range strings.Split(rest, " | ") {
		if f := strings.Fields(seg); len(f) == 2 && (f[1] == logstore.NoReply || strings.HasPrefix(f[1], "!")) {
			return true
		}
	}
	return false
}

// Exports: a plain-text log, a plain-text summary, the PDF report, and a ZIP
// with all of them plus the raw daily files.

func WriteLogText(w io.Writer, store *logstore.Store, from, to time.Time, match func(logstore.LogEntry) bool) {
	fmt.Fprintf(w, "# droptrace log, %s to %s\n", from.Format("2006-01-02 15:04"), to.Format("2006-01-02 15:04"))
	wrote := false
	store.EachLogDay(from, to, match, func(entries []logstore.LogEntry) {
		wrote = true
		for _, e := range entries {
			io.WriteString(w, e.Text+"\n")
		}
	})
	if !wrote {
		fmt.Fprintln(w, "# (nothing logged in this period)")
	}
}

func gapWhy(g Gap) string {
	switch g.Why {
	case "asleep":
		return "computer asleep"
	case "unread":
		return "log in another format (left out)"
	}
	return "monitor not running"
}

func evDur(e logstore.Rec) string {
	if e.End == 0 {
		return "still going (" + human.Dur(time.Duration(e.Dur*float64(time.Second))) + " so far)"
	}
	return human.Dur(time.Duration(e.Dur * float64(time.Second)))
}

func SummaryText(rep *Report) string {
	var b strings.Builder
	from, to := time.Unix(rep.From, 0), time.Unix(rep.To, 0)
	tt := rep.Totals
	line := strings.Repeat("=", 72)
	fmt.Fprintf(&b, "%s\nINTERNET FAULT REPORT\n%s\n\n", line, line)
	sv := rep.Service
	for _, kv := range [][2]string{{"Account holder", sv.Customer}, {"Provider", sv.ISP}, {"Service number", sv.ServiceID}, {"Connection", sv.Connection}, {"Plan speed", sv.Plan()}} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "%-15s%s\n", kv[0]+":", kv[1])
		}
	}
	fmt.Fprintf(&b, "Period:        %s to %s (%s)\n", from.Format("2006-01-02 15:04"), to.Format("2006-01-02 15:04"), rep.TZ)
	fmt.Fprintf(&b, "Monitored by:  %s (droptrace %s)\n", rep.Host, rep.Version)
	fmt.Fprintf(&b, "Targets:       %s\n", strings.Join(rep.Targets, ", "))
	fmt.Fprintf(&b, "Generated:     %s\n\n", time.Unix(rep.Generated, 0).Format("2006-01-02 15:04:05"))
	for _, u := range rep.Unread {
		fmt.Fprintf(&b, "%s\n\n", u.Text)
	}
	if ds := rep.Diagnostics; len(ds) > 0 {
		fmt.Fprintf(&b, "YOUR DIAGNOSTICS\n----------------\n%s\n\n", wrap(DiagNote, 72, ""))
		fmt.Fprintf(&b, "Latest: %s\n", ds[0].WhenText("2006-01-02 15:04"))
		for _, part := range ds[0].DiagParts() {
			fmt.Fprintf(&b, "  %s\n", wrap(part[0]+": "+strings.ReplaceAll(part[1], "\n", " "), 70, "    "))
		}
		for k, ph := range ds[0].Photos {
			text := ph.Caption
			if text == "" {
				text = "(no caption)"
			}
			fmt.Fprintf(&b, "  Photo %d: %s\n", k+1, wrap(text+" (in the evidence ZIP: "+DiagPhotoZipName(ph.SHA256)+")", 66, "    "))
		}
		for i, e := range ds[1:] {
			if i == 0 {
				b.WriteString("Earlier:\n")
			}
			if i == diagEarlierMax {
				fmt.Fprintf(&b, "  And %d earlier, in diagnostics.json in the evidence pack.\n", len(ds)-1-diagEarlierMax)
				break
			}
			fmt.Fprintf(&b, "  %s  %s\n", e.WhenText("2006-01-02 15:04"), wrap(strings.TrimSpace(e.Summary()+" "+e.PhotosNote()), 52, "                    "))
		}
		b.WriteString("\n")
		for i := range rep.BeforeSince {
			x := &rep.BeforeSince[i]
			if i == 0 {
				fmt.Fprintf(&b, "%s\n%s\n", strings.ToUpper(BeforeSinceHeading), strings.Repeat("-", len(BeforeSinceHeading)))
			}
			fmt.Fprintf(&b, "%s\n  %s\n", x.When, wrap(human.Truncate(x.Summary, 300), 70, "  "))
			for _, r := range x.Rows() {
				if r[0] == "Period" { // too long for two columns
					fmt.Fprintf(&b, "  Before:  %s\n  Since:   %s\n  %-30s%-24s%s\n", r[1], r[2], "", "Before", "Since")
					continue
				}
				fmt.Fprintf(&b, "  %-30s%-24s%s\n", r[0], r[1], r[2])
			}
			fmt.Fprintf(&b, "  %s\n\n", wrap(x.Note(), 70, "  "))
		}
		if rep.BeforeSinceMore > 0 {
			fmt.Fprintf(&b, "%s\n\n", wrap(beforeSinceLeftOut(rep.BeforeSinceMore), 72, ""))
		}
	}

	if us := rep.Baselines; len(us) > 0 {
		fmt.Fprintf(&b, "NORMAL FOR THIS CONNECTION\n--------------------------\n")
		for i, u := range us {
			if len(us) > 1 {
				fmt.Fprintf(&b, "%s:\n", whenText(us, i))
			}
			text := "Measured " + time.Unix(u.Baseline.Measured, 0).Format("2006-01-02 15:04")
			if in, ok := u.Baseline.Probes["internet"]; ok {
				text += fmt.Sprintf(": latency %s ms (slow from %s, severe from %s), jitter %s ms (high from %s)", human.Ms(in.Median), human.Ms(in.High), human.Ms(in.Severe), human.Ms(in.Jitter), human.Ms(in.JitLimit))
			}
			if o, ok := u.Seen["internet"]; ok && o.Sent > 0 {
				text += fmt.Sprintf(". Seen: latency %s ms, jitter %s ms", human.Ms(o.Avg), human.Ms(o.Jit))
			}
			fmt.Fprintf(&b, "  %s\n", wrap(text, 70, "  "))
		}
		for _, n := range rep.BaselineNotes {
			fmt.Fprintf(&b, "%s\n", wrap(n, 72, ""))
		}
		b.WriteString("\n")
	}
	if l := rep.Method.LatencyLimits; l != "" {
		fmt.Fprintf(&b, "%s\n\n", wrap("Latency and jitter limits: "+l+".", 72, ""))
	}
	fmt.Fprintf(&b, "SUMMARY\n-------\n")
	fmt.Fprintf(&b, "Uptime:                 %.3f%%\n", tt.UptimePct)
	fmt.Fprintf(&b, "Internet dropouts:      %d\n", tt.Dropouts)
	fmt.Fprintf(&b, "Total time down:        %s\n", human.Dur(time.Duration(tt.DownSec)*time.Second))
	fmt.Fprintf(&b, "Longest dropout:        %s\n", human.Dur(time.Duration(tt.LongestSec)*time.Second))
	fmt.Fprintf(&b, "Time monitored:         %s", human.Dur(time.Duration(tt.MonitoredSec)*time.Second))
	if tt.NoDataSec > 0 {
		fmt.Fprintf(&b, " (no data for %s: the monitor wasn't running, or the computer was asleep)", human.Dur(time.Duration(tt.NoDataSec)*time.Second))
	}
	fmt.Fprintf(&b, "\nLatency avg / p95:      %s / %s ms\n", human.Ms(tt.AvgLatency), human.Ms(tt.P95Latency))
	fmt.Fprintf(&b, "Packet loss (while up): %.2f%%\n", tt.AvgLoss)
	fmt.Fprintf(&b, "Jitter avg:             %s ms\n", human.Ms(tt.AvgJitter))
	fmt.Fprintf(&b, "Degraded periods:       %d (%d minutes)\n", tt.Degraded, tt.DegradedMin)
	if tt.IPv6Dropouts > 0 {
		fmt.Fprintf(&b, "IPv6 dropouts:          %d (%s)\n", tt.IPv6Dropouts, human.Dur(time.Duration(tt.IPv6DownSec)*time.Second))
	}
	fmt.Fprintf(&b, "DNS outages:            %d\n", tt.DNSOutages)
	fmt.Fprintf(&b, "TCP outages:            %d\n", tt.TCPOutages)
	fmt.Fprintf(&b, "TLS outages:            %d\n", tt.TLSOutages)
	fmt.Fprintf(&b, "Path MTU changes:       %d\n", tt.MTUChanges)
	fmt.Fprintf(&b, "Public IP changes:      %d\n", tt.IPChanges)
	fmt.Fprintf(&b, "Router stopped answering: %d times\n", tt.GatewayDowns)
	if len(tt.Verdicts) > 0 {
		fmt.Fprintf(&b, "\nWHERE THE PINGS STOPPED\n-----------------------\n")
		for _, k := range []string{"lan", "line", "isp", "beyond", "icmp", "unknown", "ongoing"} {
			if n := tt.Verdicts[k]; n > 0 {
				name := LayerNames[k]
				if k == "ongoing" {
					name = "Still going"
				}
				fmt.Fprintf(&b, "%-26s %d\n", name+":", n)
			}
		}
		fmt.Fprintf(&b, "\n%s\n", wrap(PingNote, 72, ""))
	}
	if len(rep.Bars) > 1 {
		head := "BY " + strings.ToUpper(rep.Unit)
		w := len(UnitHead[rep.Unit])
		for _, d := range rep.Bars {
			w = max(w, len(d.title()))
		}
		fmt.Fprintf(&b, "\n%s\n%s\n%-*s %8s %10s %9s %8s %7s %7s\n", head, strings.Repeat("-", len(head)), w, UnitHead[rep.Unit], "Dropouts", "Down", "Uptime", "Latency", "Loss", "Jitter")
		for _, d := range rep.Bars {
			if d.MonitoredSec == 0 {
				fmt.Fprintf(&b, "%-*s %8s\n", w, d.title(), "no data")
				continue
			}
			fmt.Fprintf(&b, "%-*s %8d %10s %8.2f%% %6sms %6.2f%% %5sms\n", w, d.title(), d.Dropouts, human.Dur(time.Duration(d.DownSec)*time.Second),
				d.UptimePct, human.Ms(d.AvgLatency), d.Loss, human.Ms(d.Jitter))
		}
	}
	incs := reportIncidents(rep)
	if len(incs) > 0 {
		fs := faultSummary(rep, incs)
		fmt.Fprintf(&b, "\nINCIDENTS BY SEVERITY\n---------------------\n")
		for _, sev := range severityOrder {
			if n := fs.BySeverity[sev]; n > 0 {
				fmt.Fprintf(&b, "%-10s %d\n", human.CapFirst(sev)+":", n)
			}
		}
		if len(fs.Worst) > 0 {
			fmt.Fprintf(&b, "\nWorst hours:\n  %s\n", strings.Join(fs.Worst, "\n  "))
		}
		if len(rep.Patterns) > 0 {
			fmt.Fprintf(&b, "\nPatterns:\n  %s\n", wrap(rep.PatternsNote, 70, "  "))
			for _, l := range rep.Patterns {
				fmt.Fprintf(&b, "  - %s\n", wrap(l, 68, "    "))
			}
		}
		fmt.Fprintf(&b, "\nINCIDENTS\n---------\n")
		for i := len(incs) - 1; i >= 0; i-- {
			in := incs[i]
			fmt.Fprintf(&b, "%s  %-8s %s (%s)", time.Unix(in.Start, 0).Format("2006-01-02 15:04:05"), in.Sev, in.Title,
				human.Dur(time.Duration(incEnd(in.Rec, rep.AsAt)-in.Start)*time.Second))
			if c := in.chain(); c != in.Title && c != "" {
				fmt.Fprintf(&b, ": %s", c)
			}
			if in.Location != "" && in.Location != "ongoing" {
				fmt.Fprintf(&b, " [%s]", LayerNames[in.Location])
			}
			b.WriteString("\n")
			if d := DuringText(in.Rec); d != "" {
				fmt.Fprintf(&b, "    %s\n", wrap(d, 68, "    "))
			}
			for _, n := range DiagBeside(rep.Diagnostics, in.Start, incEnd(in.Rec, rep.AsAt)) {
				fmt.Fprintf(&b, "    %s\n", wrap(n, 68, "    "))
			}
		}
	}
	if len(rep.SpeedTests)+len(rep.SpeedMissed) > 0 {
		fmt.Fprintf(&b, "\nSPEED TESTS\n-----------\n")
		for _, st := range rep.SpeedTests {
			fmt.Fprintf(&b, "%s  %s\n", time.Unix(st.At, 0).Format("2006-01-02 15:04"), st.Summary())
			if st.ResultURL != "" {
				fmt.Fprintf(&b, "    Ookla's result page: %s\n", st.ResultURL)
			}
		}
		if len(rep.SpeedRanges) > 0 {
			fmt.Fprintf(&b, "\n%s\n\n", wrap("Slowest / middle / fastest. "+rep.SpeedNote, 72, ""))
			for _, r := range rep.SpeedRanges {
				down, up := r.Text()
				fmt.Fprintf(&b, "%s, tests: %s\n    down %s; up %s\n", r.Name, r.Count(), down, up)
			}
			if plan := sv.Plan(); plan != "" {
				fmt.Fprintf(&b, "Your plan: %s\n", plan)
			}
		}
		if t := SpeedMissedText(rep.SpeedMissed); t != "" {
			fmt.Fprintf(&b, "\n%s\n", wrap(t, 72, ""))
			for _, m := range rep.SpeedMissed {
				fmt.Fprintf(&b, "%s  %s\n", time.Unix(m.At, 0).Format("2006-01-02 15:04"), wrap("scheduled for "+m.Text(), 54, "                  "))
			}
		}
	}
	fmt.Fprintf(&b, "\nWHAT WAS MEASURED\n-----------------\n%s\n\n", wrap(FactsNote, 72, ""))
	for _, f := range rep.Facts {
		fmt.Fprintf(&b, "%s  %s", time.Unix(f.Start, 0).Format("2006-01-02 15:04:05"), f.What)
		if f.Lasted != "" {
			fmt.Fprintf(&b, " (%s)", f.Lasted)
		}
		if f.Measured != "" {
			fmt.Fprintf(&b, "\n    %s", wrap(f.Measured, 68, "    "))
		}
		b.WriteString("\n")
	}
	if len(rep.Facts) == 0 {
		fmt.Fprintf(&b, "Nothing in this period.\n")
	}
	fmt.Fprintf(&b, "\nDROPOUTS\n--------\n")
	n := 0
	for _, e := range rep.Events {
		if e.Type != "dropout" {
			continue
		}
		n++
		end := "now"
		if e.End != 0 {
			end = time.Unix(e.End, 0).Format("15:04:05")
		}
		fmt.Fprintf(&b, "\n#%d  %s to %s  (%s)\n", n, time.Unix(e.Start, 0).Format("2006-01-02 15:04:05"), end, evDur(e))
		if e.Layer != "" {
			fmt.Fprintf(&b, "    Where:   %s\n", LayerNames[e.Layer])
		}
		if e.Verdict != "" {
			fmt.Fprintf(&b, "    Verdict: %s\n", wrap(e.Verdict, 62, "             "))
		}
		if e.Evidence != "" {
			fmt.Fprintf(&b, "    Evidence: %s\n", wrap(e.Evidence, 61, "              "))
		}
		if len(e.Hops) > 0 {
			fmt.Fprintf(&b, "    Traceroute during the dropout:\n")
			for _, h := range e.Hops {
				if h.IP == "" {
					fmt.Fprintf(&b, "      %2d  *\n", h.TTL)
				} else {
					fmt.Fprintf(&b, "      %2d  %-15s %s ms\n", h.TTL, h.IP, human.Ms(h.RTTms))
				}
			}
		}
	}
	if n == 0 {
		fmt.Fprintf(&b, "None in this period.\n")
	}
	fmt.Fprintf(&b, "\nOTHER EVENTS\n------------\n")
	m := 0
	for _, e := range rep.Events {
		if e.Type == "dropout" || e.Type == "monitor" || e.Type == "incident" {
			continue
		}
		m++
		when := time.Unix(logstore.EvStart(e), 0).Format("2006-01-02 15:04:05")
		dur := ""
		if e.Start != 0 {
			dur = " (" + evDur(e) + ")"
		}
		fmt.Fprintf(&b, "%s  %s%s", when, e.Title, dur)
		if e.Detail != "" {
			fmt.Fprintf(&b, ": %s", e.Detail)
		}
		if e.Reason == "during-dropout" {
			fmt.Fprintf(&b, " [during a dropout]")
		}
		b.WriteString("\n")
	}
	if m == 0 {
		fmt.Fprintf(&b, "None in this period.\n")
	}
	if len(rep.Gaps) > 0 {
		fmt.Fprintf(&b, "\nNO DATA (monitor not running, the computer asleep, or the log left out)\n----------------------------------------------------------------------\n")
		for _, g := range rep.Gaps {
			fmt.Fprintf(&b, "%s to %s (%s) - %s\n", time.Unix(g.Start, 0).Format("2006-01-02 15:04"), time.Unix(g.End, 0).Format("2006-01-02 15:04"),
				human.Dur(time.Duration(g.End-g.Start)*time.Second), gapWhy(g))
		}
	}
	fmt.Fprintf(&b, "\nHow it's measured: every target is pinged every %s (reply within %s).\n"+
		"%s\n"+
		"Your router and the first ISP hops are pinged too, which shows where the pings\n"+
		"stopped: in your home network, between your router and the ISP, or inside the ISP.\n",
		human.Secs(time.Duration(rep.Method.PingEvery*float64(time.Second))), human.Secs(time.Duration(rep.Method.PingTimeout*float64(time.Second))),
		wrap("A dropout is declared when ALL internet targets miss "+rep.Method.DropText("ping")+", and ends at the first reply.", 78, ""))
	return b.String()
}

func wrap(s string, width int, prefix string) string {
	words := strings.Fields(s)
	var b strings.Builder
	n := 0
	for i, w := range words {
		if n > 0 && n+1+len(w) > width {
			b.WriteString("\n" + prefix)
			n = 0
		} else if i > 0 {
			b.WriteString(" ")
			n++
		}
		b.WriteString(w)
		n += len(w)
	}
	return b.String()
}

func WriteZip(w io.Writer, cfg *config.Config, store *logstore.Store, rep *Report) error {
	zw := zip.NewWriter(w)
	add := func(name string, data []byte) error {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return err
	}
	if err := add("report.pdf", RenderPDF(rep)); err != nil {
		return err
	}
	if err := add("summary.txt", []byte(SummaryText(rep))); err != nil {
		return err
	}
	for _, t := range csvTables {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: "tables/" + t + ".csv", Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return err
		}
		if err := WriteCSV(f, t, rep, cfg, store); err != nil {
			return err
		}
	}
	readme := `This ZIP was made by droptrace.

report.pdf     The ISP fault report: service details, how it was tested, normal
               vs observed, the fault summary, every incident with where it
               happened, supporting evidence and an appendix
summary.txt    The same summary as plain text
tables/        The same evidence as spreadsheets (CSV): incidents, events,
               per-minute numbers and speed tests
logs/          The raw log for each day: every ping, check and traceroute,
               as measured (docs/log-format.md). Each day's events log has
               what was concluded from it (events, incidents, verdicts).
               Days logged by the scripts edition also have a hits log.
               diagnostics.json, when there is one, is every entry the
               customer made in the Diagnostics tab: their own account of
               what they tried and what was going on, not measured.
               diagnostics/ holds the entries' photos, each named by its
               SHA-256, which the raw log's DIAGNOSTICS lines record

Timestamps include the UTC offset, e.g. +1100.
`
	add("README.txt", []byte(readme))
	from, to := time.Unix(rep.From, 0), time.Unix(rep.To, 0)
	for _, day := range logstore.DaysBetween(logstore.FirstDay(store.Dir, from), to.Add(-time.Second)) {
		for _, ext := range logstore.ExportExts {
			rc, err := logstore.OpenMaybeGz(filepath.Join(store.Dir, logstore.FilePrefix+day+ext))
			if err != nil {
				continue
			}
			f, err := zw.CreateHeader(&zip.FileHeader{Name: "logs/" + logstore.FilePrefix + day + ext, Method: zip.Deflate, Modified: time.Now()})
			if err == nil {
				_, err = io.Copy(f, rc)
			}
			rc.Close()
			if err != nil {
				return err
			}
		}
	}
	if !rep.ServiceHidden { // the person's own notes, like the service details (#100)
		err := addRegular(store.Dir, config.DiagnosticsFile, func(r io.Reader) error {
			f, err := zw.CreateHeader(&zip.FileHeader{Name: "logs/" + config.DiagnosticsFile, Method: zip.Deflate, Modified: time.Now()})
			if err == nil {
				_, err = io.Copy(f, r)
			}
			return err
		})
		if err == nil { // and their photos (#106), as kept: JPEGs, so stored as they are
			err = eachDiagPhoto(store.Dir, func(name string, jpg []byte) error {
				f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
				if err == nil {
					_, err = f.Write(jpg)
				}
				return err
			})
		}
		if err != nil {
			return err
		}
	}
	return zw.Close()
}
