package analyser

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// A small PDF writer (no libraries): text in the built-in Helvetica and
// Courier fonts, lines, rectangles and simple charts. Enough for a clear,
// printable report that opens anywhere.

const (
	pageW  = 595.28 // A4 in points
	pageH  = 841.89
	margin = 42.0
)

var helvW = [95]int{278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556, 1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556, 333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556, 556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584}
var helvBW = [95]int{278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611, 975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556, 333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611, 611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584}

type rgb struct{ r, g, b float64 }

var (
	cInk    = rgb{0.11, 0.13, 0.16}
	cMuted  = rgb{0.42, 0.45, 0.50}
	cRule   = rgb{0.86, 0.87, 0.89}
	cPanel  = rgb{0.965, 0.97, 0.975}
	cBlue   = rgb{0.16, 0.42, 0.85}
	cRed    = rgb{0.85, 0.22, 0.20}
	cRedBg  = rgb{0.99, 0.88, 0.87}
	cAmber  = rgb{0.86, 0.55, 0.06}
	cGreen  = rgb{0.13, 0.60, 0.33}
	cPurple = rgb{0.50, 0.33, 0.82}
	cPink   = rgb{0.76, 0.24, 0.60}
)

var layerColor = map[string]rgb{"lan": cAmber, "line": cRed, "isp": cPurple, "beyond": cPink, "icmp": cBlue, "unknown": cMuted, "ongoing": cRed}

type pdf struct {
	pages []*bytes.Buffer
	cur   *bytes.Buffer
	y     float64 // distance from the top of the page
}

func toWinAnsi(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			b.WriteByte(' ') // control characters (a newline in a Wi-Fi name) would break the line's text
		case r < 128:
			b.WriteRune(r)
		case r == '·':
			b.WriteByte(0xB7)
		case r == '–':
			b.WriteByte(0x96)
		case r == '—':
			b.WriteByte(0x97)
		case r == '…':
			b.WriteByte(0x85)
		case r == '‘', r == '’':
			b.WriteByte(0x92)
		case r == '“':
			b.WriteByte(0x93)
		case r == '”':
			b.WriteByte(0x94)
		case r == '°':
			b.WriteByte(0xB0)
		case r == '→':
			b.WriteString("->")
		case r == '×':
			b.WriteByte(0xD7)
		case r >= 0xA0 && r <= 0xFF:
			b.WriteByte(byte(r))
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

func pdfEsc(s string) string {
	s = toWinAnsi(s)
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "(", `\(`)
	return strings.ReplaceAll(s, ")", `\)`)
}

func textWidth(s string, size float64, font string) float64 {
	if font == "F3" {
		return float64(len(toWinAnsi(s))) * 600 * size / 1000
	}
	tbl := &helvW
	if font == "F2" {
		tbl = &helvBW
	}
	w := 0
	for _, c := range []byte(toWinAnsi(s)) {
		if c >= 32 && c < 127 {
			w += tbl[c-32]
		} else {
			w += 556
		}
	}
	return float64(w) * size / 1000
}

func (p *pdf) newPage() {
	p.cur = &bytes.Buffer{}
	p.pages = append(p.pages, p.cur)
	p.y = margin
}

func (p *pdf) ensure(h float64) {
	if p.y+h > pageH-margin-14 {
		p.newPage()
	}
}

func (p *pdf) color(c rgb, stroke bool) {
	op := "rg"
	if stroke {
		op = "RG"
	}
	fmt.Fprintf(p.cur, "%.3f %.3f %.3f %s\n", c.r, c.g, c.b, op)
}

func (p *pdf) text(x, y, size float64, font string, c rgb, s string) {
	p.color(c, false)
	fmt.Fprintf(p.cur, "BT /%s %.1f Tf %.2f %.2f Td (%s) Tj ET\n", font, size, x, pageH-y, pdfEsc(s))
}

func (p *pdf) textRight(x, y, size float64, font string, c rgb, s string) {
	p.text(x-textWidth(s, size, font), y, size, font, c, s)
}

func (p *pdf) rect(x, y, w, h float64, c rgb) {
	p.color(c, false)
	fmt.Fprintf(p.cur, "%.2f %.2f %.2f %.2f re f\n", x, pageH-y-h, w, h)
}

func (p *pdf) line(x1, y1, x2, y2, width float64, c rgb) {
	p.color(c, true)
	fmt.Fprintf(p.cur, "%.2f w %.2f %.2f m %.2f %.2f l S\n", width, x1, pageH-y1, x2, pageH-y2)
}

// wrapText splits text into lines no wider than width.
func wrapText(s string, width, size float64, font string) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		var words []string
		for _, w := range strings.Fields(para) {
			words = append(words, breakWord(w, width, size, font)...)
		}
		cur := ""
		for _, w := range words {
			try := w
			if cur != "" {
				try = cur + " " + w
			}
			if cur != "" && textWidth(try, size, font) > width {
				lines = append(lines, cur)
				cur = w
			} else {
				cur = try
			}
		}
		lines = append(lines, cur)
	}
	return lines
}

// breakWord splits a word too wide for a line on its own (an IPv6 address,
// a long URL or ID) into pieces that fit, so it never runs into the next column.
func breakWord(w string, width, size float64, font string) []string {
	if width <= 0 || textWidth(w, size, font) <= width {
		return []string{w}
	}
	var out []string
	cur := ""
	for _, r := range w {
		if cur != "" && textWidth(cur+string(r), size, font) > width {
			out = append(out, cur)
			cur = ""
		}
		cur += string(r)
	}
	return append(out, cur)
}

// para writes wrapped text at the current position and moves down.
func (p *pdf) para(x, width, size float64, font string, c rgb, s string) {
	lh := size * 1.35
	for _, l := range wrapText(s, width, size, font) {
		p.ensure(lh)
		p.text(x, p.y+size, size, font, c, l)
		p.y += lh
	}
}

func (p *pdf) heading(s string) {
	p.ensure(110) // room for the heading and the start of what follows
	p.y += 10
	p.text(margin, p.y+13, 13, "F2", cInk, s)
	p.y += 20
	p.line(margin, p.y, pageW-margin, p.y, 0.6, cRule)
	p.y += 8
}

type chartSeries struct {
	vals  []float64
	has   []bool
	color rgb
	name  string
}

// chart draws a line chart over the report's time buckets, shading downtime red.
func (p *pdf) chart(rep *Report, title, unit string, series []chartSeries, down []float64, threshold float64, h float64) {
	p.ensure(h + 34)
	x0, w := margin, pageW-2*margin
	p.text(x0, p.y+10, 9.5, "F2", cInk, title)
	lx := x0 + textWidth(title, 9.5, "F2") + 12
	if len(series) > 1 {
		for _, s := range series {
			p.rect(lx, p.y+4, 8, 3, s.color)
			p.text(lx+11, p.y+9.5, 8, "F1", cMuted, s.name)
			lx += 22 + textWidth(s.name, 8, "F1")
		}
	}
	p.y += 16
	top := p.y
	plotX, plotW := x0+34, w-34
	maxV := 0.0
	for _, s := range series {
		for i, v := range s.vals {
			if s.has[i] && v > maxV {
				maxV = v
			}
		}
	}
	if threshold > maxV {
		maxV = threshold * 1.1
	}
	maxV = niceMax(maxV)
	p.rect(plotX, top, plotW, h, cPanel)
	n := len(rep.Series)
	if n == 0 {
		p.y += h + 10
		return
	}
	bw := plotW / float64(n)
	for i, d := range down {
		if d > 0 {
			p.rect(plotX+float64(i)*bw, top, math.Max(bw, 0.8), h, cRedBg)
		}
	}
	for i := 0; i <= 4; i++ {
		gy := top + h - h*float64(i)/4
		p.line(plotX, gy, plotX+plotW, gy, 0.3, cRule)
		lbl := fmtAxis(maxV * float64(i) / 4)
		if i == 4 {
			lbl += " " + unit
		}
		p.textRight(plotX-4, gy+3, 7, "F1", cMuted, lbl)
	}
	if threshold > 0 && threshold <= maxV {
		ty := top + h - h*threshold/maxV
		for x := plotX; x < plotX+plotW; x += 6 {
			p.line(x, ty, math.Min(x+3, plotX+plotW), ty, 0.6, cAmber)
		}
	}
	for _, s := range series {
		p.color(s.color, true)
		fmt.Fprintf(p.cur, "0.9 w 1 j 1 J\n")
		pen := false
		for i, v := range s.vals {
			if !s.has[i] {
				if pen {
					fmt.Fprintf(p.cur, "S\n")
				}
				pen = false
				continue
			}
			px := plotX + (float64(i)+0.5)*bw
			py := top + h - h*math.Min(v, maxV)/maxV
			if !pen {
				fmt.Fprintf(p.cur, "%.2f %.2f m ", px, pageH-py)
				pen = true
			} else {
				fmt.Fprintf(p.cur, "%.2f %.2f l ", px, pageH-py)
			}
		}
		if pen {
			fmt.Fprintf(p.cur, "S\n")
		}
	}
	// time axis labels
	span := rep.To - rep.From
	format := "15:04"
	if span > 2*86400 {
		format = "Jan 2"
	}
	for i := 0; i <= 4; i++ {
		t := rep.Series[0].T + int64(float64(n)*float64(rep.Step)*float64(i)/4)
		lx := plotX + plotW*float64(i)/4
		s := time.Unix(t, 0).Format(format)
		tw := textWidth(s, 7, "F1")
		if i == 4 {
			lx -= tw
		} else if i > 0 {
			lx -= tw / 2
		}
		p.text(lx, top+h+9, 7, "F1", cMuted, s)
	}
	p.y = top + h + 20
}

func niceMax(v float64) float64 {
	if v <= 0 {
		return 1
	}
	raw := v / 4
	exp := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10} {
		if m*exp >= raw {
			return m * exp * 4
		}
	}
	return 40 * exp
}

func fmtAxis(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.0f", v)
	}
	if v < 1 {
		return fmt.Sprintf("%.2f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

func (p *pdf) statBox(x, y, w float64, label, value, sub string, c rgb) {
	p.rect(x, y, w, 52, cPanel)
	p.rect(x, y, 3, 52, c)
	p.text(x+10, y+14, 7.5, "F1", cMuted, strings.ToUpper(label))
	p.text(x+10, y+33, 16, "F2", cInk, value)
	if sub != "" {
		p.text(x+10, y+45, 7, "F1", cMuted, sub)
	}
}

// table draws rows with wrapped cells. widths are fractions of the page width.
func (p *pdf) table(cols []string, widths []float64, rows [][]string, colors []rgb) {
	full := pageW - 2*margin
	size := 8.0
	lh := size * 1.3
	drawHeader := func() {
		p.rect(margin, p.y, full, 15, cPanel)
		x := margin
		for i, c := range cols {
			p.text(x+4, p.y+10.5, 7.5, "F2", cMuted, strings.ToUpper(c))
			x += widths[i] * full
		}
		p.y += 17
	}
	p.ensure(40)
	drawHeader()
	for ri, row := range rows {
		var cells [][]string
		maxL := 1
		for i, c := range row {
			font := "F1"
			if strings.HasPrefix(c, "`") {
				font = "F3"
				c = c[1:]
			}
			ls := wrapText(c, widths[i]*full-8, size, font)
			if font == "F3" {
				for j := range ls {
					ls[j] = "`" + ls[j]
				}
			}
			cells = append(cells, ls)
			if len(ls) > maxL {
				maxL = len(ls)
			}
		}
		h := float64(maxL)*lh + 5
		if p.y+h > pageH-margin-14 {
			p.newPage()
			drawHeader()
		}
		x := margin
		for i, ls := range cells {
			col := cInk
			if i == 0 && colors != nil && ri < len(colors) {
				p.rect(margin, p.y, 2.5, h-3, colors[ri])
			}
			for j, l := range ls {
				font := "F1"
				if strings.HasPrefix(l, "`") {
					font, l = "F3", l[1:]
				}
				p.text(x+5, p.y+size+1+float64(j)*lh, size, font, col, l)
			}
			x += widths[i] * full
		}
		p.y += h
		p.line(margin, p.y-2, margin+full, p.y-2, 0.3, cRule)
	}
}

func RenderPDF(rep *Report) []byte {
	p := &pdf{}
	p.newPage()
	tt := rep.Totals
	from, to := time.Unix(rep.From, 0), time.Unix(rep.To, 0)
	if g := time.Unix(rep.Generated, 0); to.After(g) {
		to = g
	}

	// Title block
	p.rect(0, 0, pageW, 92, rgb{0.10, 0.13, 0.20})
	p.text(margin, 38, 20, "F2", rgb{1, 1, 1}, "Internet Fault Report")
	p.text(margin, 57, 10, "F1", rgb{0.80, 0.84, 0.92}, fmt.Sprintf("%s  to  %s   (%s)", from.Format("Mon 2 Jan 2006 15:04"), to.Format("Mon 2 Jan 2006 15:04"), rep.TZ))
	sub := "Monitored from " + HostNames(rep)
	if sv := rep.Service; sv.ISP != "" || sv.ServiceID != "" {
		sub = strings.Trim(strings.Join([]string{sv.ISP, sv.ServiceID, sv.Connection}, "  ·  "), " ·")
		sub = strings.ReplaceAll(sub, "  ·    ·  ", "  ·  ")
	}
	p.text(margin, 74, 8.5, "F1", rgb{0.65, 0.70, 0.80}, sub)
	p.y = 108

	// 1 Service details
	sv := rep.Service
	p.heading("1  Service details")
	kv := [][]string{}
	add := func(k, v string) {
		if v != "" {
			kv = append(kv, []string{k, v})
		}
	}
	add("Account holder", sv.Customer)
	add("Internet provider", sv.ISP)
	add("Service / account number", sv.ServiceID)
	add("Connection type", sv.Connection)
	add("Monitored from", rep.Host+" (droptrace "+rep.Version+")")
	add("Period", fmt.Sprintf("%s to %s, %s", from.Format("Mon 2 Jan 2006 15:04"), to.Format("Mon 2 Jan 2006 15:04"), rep.TZ))
	p.kvTable(kv)
	if rep.ServiceHidden {
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Service details are left out of reports from the web page while it has no login. Set WEB_USER and a password (droptrace web-password), or export the report from the app or with droptrace export.")
	} else if sv.Customer == "" && sv.ISP == "" && sv.ServiceID == "" {
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Service details aren't filled in. Add them in Settings > Your service (or report.conf) so the ISP can find the service.")
	}

	// 2 Test method
	md := rep.Method
	p.heading("2  How it was tested")
	gw := "your router (found automatically)"
	switch md.Gateway {
	case "off":
		gw = "not pinged"
	case "auto", "":
	default:
		gw = "your router at " + md.Gateway
	}
	kv = nil
	add("Internet targets", strings.Join(rep.Targets, ", "))
	hops := fmt.Sprintf("the first %d hops of the route", md.HopCount)
	if md.HopAuto {
		hops = "the route's hops up to the first ISP hop and one more"
	} else if md.HopCount == 0 {
		hops = "no route hops"
	}
	if md.Partial {
		add("Also pinged", "not recorded in these logs")
	} else {
		add("Also pinged", fmt.Sprintf("%s, and %s", gw, hops))
	}
	add("Ping interval", fmt.Sprintf("every %s, reply needed within %s", human.Secs(time.Duration(md.PingEvery*float64(time.Second))), human.Secs(time.Duration(md.PingTimeout*float64(time.Second)))))
	add("A dropout is", fmt.Sprintf("every internet target missing %d pings in a row; it ends at the first reply", md.DropAfter))
	other := []string{fmt.Sprintf("traceroute every %s and at the start and end of every dropout", human.Dur(time.Duration(md.TraceEvery)*time.Second))}
	if md.DNSEvery > 0 {
		other = append(other, "DNS lookups every "+human.Dur(time.Duration(md.DNSEvery)*time.Second))
	}
	if md.TCPEvery > 0 {
		other = append(other, "TCP connections every "+human.Dur(time.Duration(md.TCPEvery)*time.Second))
	}
	if md.PublicIPEvery > 0 {
		other = append(other, "public IP every "+human.Dur(time.Duration(md.PublicIPEvery)*time.Second))
	}
	add("Other checks", strings.Join(other, "; "))
	if md.Partial && md.LatencyLimits == "" {
		add("Latency limits", "not recorded in these logs")
	} else {
		add("Latency limits", md.LatencyLimits)
	}
	conn := md.Connection
	if conn == "" {
		conn = "not known"
	}
	add("This computer's link", conn)
	clock := "no warnings in this period"
	if md.ClockWarnings > 0 {
		clock = fmt.Sprintf("reported as not synchronised %s in this period", human.Plural("time", md.ClockWarnings))
	}
	add("Clock", clock+"; timestamps include the UTC offset")
	mon := human.Dur(time.Duration(tt.MonitoredSec) * time.Second)
	if tt.NoDataSec > 0 {
		mon += fmt.Sprintf(", not monitored for %s (listed in the appendix)", human.Dur(time.Duration(tt.NoDataSec)*time.Second))
	}
	add("Time monitored", mon)
	p.kvTable(kv)
	if strings.HasPrefix(conn, "Wi-Fi") {
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "This computer used Wi-Fi. A dropout while its Wi-Fi was disconnected is placed in the local network.")
	}
	for _, u := range rep.Unread {
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, u.Text)
	}

	// 3 Baseline vs observed
	p.heading("3  Normal for this connection vs what was seen")
	if bl := rep.Baseline; bl != nil {
		var rows [][]string
		var colors []rgb
		obs := map[string]ProbeInfo{}
		for _, pr := range rep.Probes {
			obs[pr.Key] = pr
		}
		order := map[string]int{"internet": 0, "target": 1, "target6": 2, "gateway": 3, "hop": 4}
		keys := human.SortedKeys(bl.Probes)
		sort.SliceStable(keys, func(a, b int) bool { return order[bl.Probes[keys[a]].Kind] < order[bl.Probes[keys[b]].Kind] })
		for _, k := range keys {
			b := bl.Probes[k]
			if b.Kind == "ipv6" || (b.Kind == "hop" && k != bl.ISPHop) || b.Median == 0 {
				continue
			}
			name := b.Name
			switch {
			case b.Kind == "internet":
				name = "Internet (all targets)"
			case b.Kind == "gateway":
				name = "Your router"
			case k == bl.ISPHop:
				name = "ISP's first router (" + b.Name + ")"
			}
			var lat, loss, jit float64
			has := false
			if b.Kind == "internet" {
				lat, loss, jit, has = tt.AvgLatency, tt.AvgLoss, tt.AvgJitter, tt.MonitoredSec > 0
			} else if o, ok := obs[k]; ok {
				lat, loss, jit, has = o.Avg, o.Loss, o.Jit, o.Sent > 0
			}
			seen := []string{"no data", "", ""}
			col := cGreen
			if has {
				seen = []string{human.Ms(lat) + " ms", fmt.Sprintf("%.2f%%", loss), human.Ms(jit) + " ms"}
				switch {
				case lat > b.Severe || loss >= 5:
					col = cRed
				case lat > b.High || loss >= 1 || jit > b.JitLimit:
					col = cAmber
				}
			} else {
				col = cMuted
			}
			rows = append(rows, []string{name, human.Ms(b.Median) + " ms", human.Ms(b.High) + " / " + human.Ms(b.Severe) + " ms", human.Ms(b.Jitter) + " ms", seen[0], seen[1], seen[2]})
			colors = append(colors, col)
		}
		p.table([]string{"", "Normal", "Slow / severe", "Jitter", "Seen", "Seen loss", "Seen jitter"}, []float64{.26, .1, .16, .1, .12, .13, .13}, rows, colors)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, fmt.Sprintf("\"Normal\" and its jitter were measured over %s on %s while the connection was healthy%s, from %d pings to each target. \"Seen\" is the average over this report's period, including slow times; loss for each probe includes dropouts. Green: within normal; amber: above the slow limit or 1%% loss; red: above the severe limit or 5%% loss.",
			human.Dur(time.Duration(bl.Seconds)*time.Second), time.Unix(bl.Measured, 0).Format("2 Jan 2006 15:04"), map[bool]string{true: " over " + bl.Connection, false: ""}[bl.Connection != ""], bl.targetPings()))
	} else {
		p.para(margin, pageW-2*margin, 8.5, "F1", cInk, "The connection hasn't been measured, so standard limits were used (slow from 150 ms, severe from 400 ms). Averages for this period: latency "+human.Ms(tt.AvgLatency)+" ms, loss "+fmt.Sprintf("%.2f%%", tt.AvgLoss)+", jitter "+human.Ms(tt.AvgJitter)+" ms.")
	}

	// 4 Fault summary
	incs := reportIncidents(rep)
	fs := faultSummary(rep, incs)
	p.heading("4  Fault summary")
	bw := (pageW - 2*margin - 3*8) / 4
	upColor := cGreen
	if tt.UptimePct < 99.9 {
		upColor = cAmber
	}
	if tt.UptimePct < 99 {
		upColor = cRed
	}
	dropColor := cGreen
	if tt.Dropouts > 0 {
		dropColor = cRed
	}
	p.ensure(124)
	p.statBox(margin, p.y, bw, "Uptime", fmt.Sprintf("%.3f%%", tt.UptimePct), "of the time monitored", upColor)
	p.statBox(margin+(bw+8), p.y, bw, "Dropouts", fmt.Sprint(tt.Dropouts), "all targets unreachable", dropColor)
	p.statBox(margin+2*(bw+8), p.y, bw, "Time down", human.Dur(time.Duration(tt.DownSec)*time.Second), "longest "+human.Dur(time.Duration(tt.LongestSec)*time.Second), dropColor)
	p.statBox(margin+3*(bw+8), p.y, bw, "Incidents", fmt.Sprint(fs.Incidents), fmt.Sprintf("%d critical · %d high", fs.BySeverity["critical"], fs.BySeverity["high"]), sevColor["high"])
	p.y += 60
	p.statBox(margin, p.y, bw, "Latency", human.Ms(tt.AvgLatency)+" ms", "95% under "+human.Ms(tt.P95Latency)+" ms", cBlue)
	p.statBox(margin+(bw+8), p.y, bw, "Packet loss", fmt.Sprintf("%.2f%%", tt.AvgLoss), "while connected", cBlue)
	p.statBox(margin+2*(bw+8), p.y, bw, "Jitter", human.Ms(tt.AvgJitter)+" ms", "average", cBlue)
	p.statBox(margin+3*(bw+8), p.y, bw, "Degraded", fmt.Sprintf("%d min", tt.DegradedMin), human.Plural("period", tt.Degraded), cAmber)
	p.y += 64

	if fs.Incidents > 0 {
		p.subhead("Incidents by severity")
		x, full := margin, pageW-2*margin
		for _, s := range severityOrder {
			if n := fs.BySeverity[s]; n > 0 {
				w := full * float64(n) / float64(fs.Incidents)
				p.rect(x, p.y, w, 10, sevColor[s])
				x += w
			}
		}
		p.y += 18
		p.legend(severityOrder, func(k string) (string, rgb, int) { return human.CapFirst(k), sevColor[k], fs.BySeverity[k] })
	}
	if tt.Dropouts > 0 {
		p.subhead("Where the pings stopped")
		total := 0
		for _, n := range tt.Verdicts {
			total += n
		}
		x, full := margin, pageW-2*margin
		order := []string{"lan", "line", "isp", "beyond", "icmp", "unknown", "ongoing"}
		for _, k := range order {
			if n := tt.Verdicts[k]; n > 0 {
				w := full * float64(n) / float64(total)
				p.rect(x, p.y, w, 10, layerColor[k])
				x += w
			}
		}
		p.y += 18
		p.legend(order, func(k string) (string, rgb, int) {
			if k == "ongoing" {
				return "Still going", layerColor[k], tt.Verdicts[k]
			}
			return LayerNames[k], layerColor[k], tt.Verdicts[k]
		})
		p.para(margin, full, 7.5, "F1", cMuted, "Local network: your router (or a device on your side before the ISP) stopped answering too, or this computer's Wi-Fi or adapter went down. Router to ISP: your side kept answering but the ISP's first hop didn't. Inside the ISP or beyond: your side and the ISP's first hops kept answering, but nothing further did. Past your network: your side kept answering, but no ISP hop was answering pings beforehand, so it can't be narrowed down further. Pings only: pings failed but TCP connections still worked.")
		p.para(margin, full, 7.5, "F1", cMuted, PingNote)
	}
	if tt.DownSec > 0 || fs.Incidents > 0 {
		p.subhead("Time of day")
		p.hourBars(fs.HourDown, fs.HourInc)
		if len(fs.Worst) > 0 {
			p.para(margin, pageW-2*margin, 8, "F1", cInk, "Worst hours: "+strings.Join(fs.Worst, "; ")+".")
		}
	}

	// Charts
	p.subhead("Over time")
	n := len(rep.Series)
	lat := chartSeries{vals: make([]float64, n), has: make([]bool, n), color: cBlue, name: "IPv4"}
	loss := chartSeries{vals: make([]float64, n), has: make([]bool, n), color: cRed, name: "loss"}
	jit := chartSeries{vals: make([]float64, n), has: make([]bool, n), color: cPurple, name: "jitter"}
	dns := chartSeries{vals: make([]float64, n), has: make([]bool, n), color: cGreen, name: "DNS"}
	tcp := chartSeries{vals: make([]float64, n), has: make([]bool, n), color: cAmber, name: "TCP"}
	lat6 := chartSeries{vals: make([]float64, n), has: make([]bool, n), color: cPurple, name: "IPv6"}
	down := make([]float64, n)
	any6, anyDNS := false, false
	for i, pt := range rep.Series {
		lat.vals[i], lat.has[i] = pt.Lat, pt.Has && pt.Lat > 0
		loss.vals[i], loss.has[i] = pt.Loss, pt.Has
		jit.vals[i], jit.has[i] = pt.Jit, pt.Has && pt.Lat > 0
		dns.vals[i], dns.has[i] = pt.DNSMs, pt.DNSMs > 0
		tcp.vals[i], tcp.has[i] = pt.TCPMs, pt.TCPMs > 0
		lat6.vals[i], lat6.has[i] = pt.Lat6, pt.Lat6 > 0
		if pt.Lat6 > 0 {
			any6 = true
		}
		if pt.DNSMs > 0 || pt.TCPMs > 0 {
			anyDNS = true
		}
		down[i] = float64(pt.Down)
	}
	latS := []chartSeries{lat}
	if any6 {
		latS = append(latS, lat6)
	}
	p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Red shading marks time when no internet target answered. The dashed amber line is the slow-connection threshold.")
	p.y += 4
	p.chart(rep, "Latency (average across targets)", "ms", latS, down, rep.Thresholds["latency"], 92)
	p.chart(rep, "Packet loss while connected", "%", []chartSeries{loss}, down, rep.Thresholds["loss"], 70)
	p.chart(rep, "Jitter", "ms", []chartSeries{jit}, down, rep.Thresholds["jitter"], 70)
	if anyDNS {
		p.chart(rep, "DNS lookup and TCP connect time", "ms", []chartSeries{dns, tcp}, down, 0, 70)
	}

	// 5 What was measured
	p.heading("5  What was measured")
	p.para(margin, pageW-2*margin, 8, "F1", cMuted, FactsNote)
	p.y += 4
	if len(rep.Facts) == 0 {
		p.para(margin, pageW-2*margin, 9, "F1", cInk, "Nothing in this period.")
	} else {
		var frows [][]string
		for i := len(rep.Facts) - 1; i >= 0 && len(frows) < 400; i-- { // newest first
			f := rep.Facts[i]
			frows = append(frows, []string{time.Unix(f.Start, 0).Format("2006-01-02 15:04:05"), f.Lasted, f.What, f.Measured})
		}
		p.table([]string{"When", "Lasted", "What happened", "Measured"}, []float64{.17, .11, .24, .48}, frows, nil)
		if len(rep.Facts) > 400 {
			p.para(margin, pageW-2*margin, 8, "F1", cMuted, fmt.Sprintf("The newest 400 of %d are listed; the rest are in events.csv in the evidence pack.", len(rep.Facts)))
		}
	}

	// 6 Every incident
	p.heading(fmt.Sprintf("6  Every incident (%d)", len(incs)))
	var rows [][]string
	var colors []rgb
	for i := len(incs) - 1; i >= 0 && len(rows) < 400; i-- { // newest first
		in := incs[i]
		end := "still going"
		if in.End != 0 {
			end = time.Unix(in.End, 0).Format("15:04:05")
		}
		what := in.Title
		if c := in.chain(); c != "" && c != in.Title {
			what += "\n" + c
		}
		if f := in.failing(); f != "" {
			what += "\n" + f
		}
		where := ""
		if in.Location != "" {
			where = LayerNames[in.Location]
			if in.Location == "ongoing" {
				where = "Still going"
			}
			if in.Verdict != "" {
				where += "\n" + in.Verdict
			}
			if in.Evidence != "" {
				where += "\nEvidence: " + in.Evidence
			}
		}
		if len(in.Hops) > 0 {
			var hs []string
			for _, h := range in.Hops {
				if h.IP == "" {
					hs = append(hs, fmt.Sprintf("%d *", h.TTL))
				} else {
					hs = append(hs, fmt.Sprintf("%d %s", h.TTL, h.IP))
				}
			}
			where += "\nTraceroute: " + strings.Join(hs, " · ")
		}
		dur := human.Dur(time.Duration(incEnd(in.Rec, rep.Generated)-in.Start) * time.Second)
		rows = append(rows, []string{time.Unix(in.Start, 0).Format("2006-01-02 15:04:05") + "\nto " + end, dur, human.CapFirst(in.Sev), what, where})
		colors = append(colors, sevColor[in.Sev])
	}
	if len(incs) == 0 {
		p.para(margin, pageW-2*margin, 9, "F1", cInk, "No incidents in this period.")
	} else {
		p.table([]string{"When", "Lasted", "Severity", "What happened", "Where, and the verdict"}, []float64{.15, .09, .09, .33, .34}, rows, colors)
		if len(incs) > 400 {
			p.para(margin, pageW-2*margin, 8, "F1", cMuted, fmt.Sprintf("The newest 400 of %d incidents are listed; the rest are in incidents.csv in the evidence pack.", len(incs)))
		}
	}

	// 7 Supporting evidence
	p.heading("7  Supporting evidence")
	rows = nil
	for _, e := range rep.Events {
		switch e.Type {
		case "dropout", "monitor", "trace", "incident", "baseline", "clock", "cleanup":
			continue
		}
		if len(rows) >= 300 {
			break
		}
		d := ""
		if e.Start != 0 {
			d = evDur(e)
		}
		detail := e.Detail
		if e.Verdict != "" && e.Reason != "during-dropout" {
			detail = strings.TrimSpace(detail + ". " + e.Verdict)
		}
		if e.Reason == "during-dropout" {
			detail += " (during a dropout)"
		}
		rows = append(rows, []string{time.Unix(logstore.EvStart(e), 0).Format("2006-01-02 15:04:05"), e.Title, d, human.CapFirst(strings.TrimPrefix(detail, ". "))})
	}
	p.subhead(fmt.Sprintf("Public IP changes %d · route changes %d · DNS outages %d · TCP outages %d · router outages %d", tt.IPChanges, tt.RouteChanges, tt.DNSOutages, tt.TCPOutages, tt.GatewayDowns))
	if len(rows) > 0 {
		p.table([]string{"When", "Event", "Lasted", "Details"}, []float64{.17, .23, .11, .49}, rows, nil)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "A public IP change can mean the connection to the ISP was set up again (it can also come from the ISP reassigning the address, or a VPN or backup connection), so each change is recorded even if pings barely missed. DNS and TCP failures are counted only while pings to the targets kept working.")
	} else {
		p.para(margin, pageW-2*margin, 8.5, "F1", cInk, "No other events in this period.")
	}
	p.subhead("Speed tests")
	if len(rep.SpeedTests) == 0 {
		p.para(margin, pageW-2*margin, 8.5, "F1", cInk, "None run in this period. Speed tests only run on request (droptrace speedtest, or the buttons in the app).")
	} else {
		rows = nil
		for i := len(rep.SpeedTests) - 1; i >= 0; i-- {
			s := rep.SpeedTests[i]
			mb := func(v float64, c bool) string {
				if c {
					return human.Mbps(v, false) + " (capped)"
				}
				return human.Mbps(v, false)
			}
			via := strings.Trim(s.Connection+", "+s.Via(), ", ")
			rows = append(rows, []string{time.Unix(s.At, 0).Format("2006-01-02 15:04"), mb(s.DownMbps, s.DownCapped), mb(s.UpMbps, s.UpCapped),
				human.MsShort(s.IdleMs) + " / " + human.MsShort(math.Max(s.DownLoadMs, s.UpLoadMs)), via + " · " + s.Mode})
		}
		p.table([]string{"When", "Download", "Upload", "Latency idle / loaded", "Via"}, []float64{.18, .19, .19, .19, .25}, rows, nil)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Tested against Cloudflare's speed test servers over six connections. \"Capped\" means the test reached its data limit before the speed settled, so the real speed may be higher.")
	}

	// 8 Appendix
	p.heading("8  Appendix")
	if len(rep.Probes) > 0 {
		p.subhead("Each target, your router and the route hops")
		rows = nil
		for _, pr := range rep.Probes {
			kind := map[string]string{"gateway": "Your router", "hop": "Route hop", "target": "Internet target", "target6": "IPv6 target"}[pr.Kind]
			rows = append(rows, []string{pr.Name, kind, human.Ms(pr.Avg) + " ms", fmt.Sprintf("%.2f%%", pr.Loss), human.Ms(pr.Jit) + " ms", fmt.Sprint(pr.Sent), fmt.Sprint(pr.Recv), fmt.Sprint(pr.Sent - pr.Recv)})
		}
		p.table([]string{"Probe", "Type", "Latency", "Loss", "Jitter", "Pings sent", "Pings received", "Pings lost"}, []float64{.23, .13, .10, .09, .09, .11, .14, .11}, rows, nil)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Loss figures include dropouts. Many ISP routers give pings to themselves a low priority, so some loss on a middle hop is normal when the hops after it are fine.")
	}
	if len(rep.Days) > 1 {
		p.subhead("By day")
		rows = nil
		for _, d := range rep.Days {
			if d.MonitoredSec == 0 {
				rows = append(rows, []string{d.Day, "no data", "", "", "", "", "", ""})
				continue
			}
			rows = append(rows, []string{d.Day, fmt.Sprint(d.Dropouts), human.Dur(time.Duration(d.DownSec) * time.Second), fmt.Sprintf("%.3f%%", d.UptimePct),
				human.Ms(d.AvgLatency) + " ms", fmt.Sprintf("%.2f%%", d.Loss), human.Ms(d.Jitter) + " ms", fmt.Sprintf("%d min", d.DegradedMin)})
		}
		p.table([]string{"Day", "Dropouts", "Down", "Uptime", "Latency", "Loss", "Jitter", "Degraded"}, []float64{.16, .11, .13, .13, .12, .11, .12, .12}, rows, nil)
	}
	if len(rep.Gaps) > 0 {
		p.subhead("No data (monitor not running, the computer asleep, or the log left out)")
		rows = nil
		for _, g := range rep.Gaps {
			rows = append(rows, []string{time.Unix(g.Start, 0).Format("2006-01-02 15:04"), time.Unix(g.End, 0).Format("2006-01-02 15:04"), human.Dur(time.Duration(g.End-g.Start) * time.Second), gapWhy(g)})
		}
		p.table([]string{"From", "To", "Length", "Why"}, []float64{.25, .25, .2, .3}, rows, nil)
	}
	p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "The evidence pack (ZIP) has every log line, the per-minute data, and these tables as CSV files.")

	return p.bytes(rep)
}

var sevColor = map[string]rgb{"critical": rgb{0.78, 0.12, 0.14}, "high": rgb{0.93, 0.45, 0.22}, "medium": rgb{0.93, 0.68, 0.10}, "low": cBlue, "info": cMuted}

// subhead is a small heading inside a section.
func (p *pdf) subhead(s string) {
	p.ensure(40)
	p.y += 6
	p.text(margin, p.y+9, 9.5, "F2", cInk, s)
	p.y += 16
}

// kvTable is label: value rows, without lines.
func (p *pdf) kvTable(rows [][]string) {
	full := pageW - 2*margin
	lw := 150.0
	for _, r := range rows {
		ls := wrapText(r[1], full-lw, 8.5, "F1")
		p.ensure(float64(len(ls))*11 + 4)
		p.text(margin, p.y+9, 8.5, "F2", cMuted, r[0])
		for j, l := range ls {
			p.text(margin+lw, p.y+9+float64(j)*11, 8.5, "F1", cInk, l)
		}
		p.y += float64(len(ls))*11 + 4
	}
	p.y += 2
}

// legend draws coloured keys with counts on one line, skipping zero counts.
func (p *pdf) legend(keys []string, info func(string) (string, rgb, int)) {
	lx := margin
	for _, k := range keys {
		name, c, n := info(k)
		if n == 0 {
			continue
		}
		s := fmt.Sprintf("%s: %d", name, n)
		if w := 10 + textWidth(s, 8.5, "F1"); lx > margin && lx+w > pageW-margin {
			lx = margin // onto the next line
			p.y += 12
		}
		p.ensure(12)
		p.rect(lx, p.y-6, 7, 7, c)
		p.text(lx+10, p.y, 8.5, "F1", cInk, s)
		lx += 26 + textWidth(s, 8.5, "F1")
	}
	p.y += 10
}

// hourBars shows downtime (red bars) and incidents (amber dots) by hour of day.
func (p *pdf) hourBars(down [24]float64, inc [24]int) {
	h := 46.0
	p.ensure(h + 30)
	full := pageW - 2*margin
	bw := full / 24
	mx := 0.0
	for _, d := range down {
		mx = math.Max(mx, d)
	}
	top := p.y
	p.line(margin, top+h, margin+full, top+h, 0.4, cRule)
	for i := 0; i < 24; i++ {
		x := margin + float64(i)*bw
		if down[i] > 0 && mx > 0 {
			bh := math.Max(2, h*down[i]/mx)
			p.rect(x+1.5, top+h-bh, bw-3, bh, cRed)
		}
		if inc[i] > 0 {
			s := fmt.Sprint(inc[i])
			p.rect(x+bw/2-5, top-2, 10, 9, cAmber)
			p.text(x+bw/2-textWidth(s, 6, "F2")/2, top+5, 6, "F2", rgb{1, 1, 1}, s)
		}
		if i%3 == 0 {
			p.text(x+1, top+h+9, 6.5, "F1", cMuted, fmt.Sprintf("%02d:00", i))
		}
	}
	p.y = top + h + 14
	note := "Red bars: time down in each hour of the day"
	if mx > 0 {
		note += " (tallest " + human.Dur(time.Duration(mx)*time.Second) + ")"
	}
	p.para(margin, full, 7, "F1", cMuted, note+". Amber boxes: medium or worse incidents that started in that hour.")
}

func (p *pdf) bytes(rep *Report) []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	np := len(p.pages)
	// 1 catalog, 2 pages, 3-5 fonts, 6 info, then page+content pairs
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, np)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", 7+2*i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), np))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (droptrace %s) /CreationDate (D:%s) >>",
		pdfEsc("Internet Fault Report"), pdfEsc(about.Version), time.Unix(rep.Generated, 0).UTC().Format("20060102150405Z")))
	for i, pg := range p.pages {
		p.cur = pg
		foot := fmt.Sprintf("droptrace  ·  %s  ·  page %d of %d", HostNames(rep), i+1, np)
		p.line(margin, pageH-margin+2, pageW-margin, pageH-margin+2, 0.4, cRule)
		p.text(margin, pageH-margin+13, 7, "F1", cMuted, foot)
		p.textRight(pageW-margin, pageH-margin+13, 7, "F1", cMuted, "Generated "+time.Unix(rep.Generated, 0).Format("2006-01-02 15:04"))
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 5 0 R >> >> /Contents %d 0 R >>", pageW, pageH, 8+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", pg.Len(), pg.String()))
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}
