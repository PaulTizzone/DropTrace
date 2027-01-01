// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"fmt"
	"image/color"
	"image/jpeg"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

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

	pdfTitle = "Internet Fault Report"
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
	pg    int     // the page being drawn on, from 0
	y     float64 // distance from the top of the page
	toc   []tocEntry
	links []pdfLink
	// The structure tree (pdf_tags.go): its root, the element being drawn,
	// the contents' place in it, and each page's marked content so far.
	doc, se, tocElem *selem
	mcids            []int
	raw              bool // inside marked content or an artifact already
	// The photos drawn (#106), as /Im0, /Im1 … on every page.
	images []pdfImage
}

// pdfImage is a JPEG drawn in the report, embedded as it is (DCTDecode).
type pdfImage struct {
	jpg  []byte
	w, h int
	gray bool
}

func newPDF() *pdf {
	p := &pdf{doc: &selem{tag: "Document"}}
	p.se = p.doc
	p.newPage()
	return p
}

// tocEntry is a heading, for the contents on page 1 and the bookmarks.
type tocEntry struct {
	title string  // as the contents lists it
	sub   bool    // a subheading inside a section
	name  string  // its named destination (report.pdf#incidents)
	page  int     // from 0
	y     float64 // its top, from the top of the page
}

// pdfLink is a link: a rectangle on a page (from the top, as drawn) that
// jumps to the heading named, or opens a web address.
type pdfLink struct {
	page       int
	x, y, w, h float64
	dest       string
	uri        string // https only (Ookla's result pages)
	alt        string // where it goes, in words
	elem       *selem // its Link element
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
	p.mcids = append(p.mcids, 0)
	p.pg = len(p.pages) - 1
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

// text is content: it belongs to the element being drawn.
func (p *pdf) text(x, y, size float64, font string, c rgb, s string) {
	p.marked(func() {
		p.color(c, false)
		fmt.Fprintf(p.cur, "BT /%s %.1f Tf %.2f %.2f Td (%s) Tj ET\n", font, size, x, pageH-y, pdfEsc(s))
	})
}

func (p *pdf) textRight(x, y, size float64, font string, c rgb, s string) {
	p.text(x-textWidth(s, size, font), y, size, font, c, s)
}

// rect and line are decoration (artifacts), unless drawn inside a figure.
func (p *pdf) rect(x, y, w, h float64, c rgb) {
	p.artifact(func() {
		p.color(c, false)
		fmt.Fprintf(p.cur, "%.2f %.2f %.2f %.2f re f\n", x, pageH-y-h, w, h)
	})
}

func (p *pdf) line(x1, y1, x2, y2, width float64, c rgb) {
	p.artifact(func() {
		p.color(c, true)
		fmt.Fprintf(p.cur, "%.2f w %.2f %.2f m %.2f %.2f l S\n", width, x1, pageH-y1, x2, pageH-y2)
	})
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

// spaced ends every line but the last with the space the wrap took out, so
// text read out or copied from the PDF doesn't run words together.
func spaced(lines []string) []string {
	for i := range len(lines) - 1 {
		lines[i] += " "
	}
	return lines
}

// para writes wrapped text at the current position, as a paragraph, and
// moves down.
func (p *pdf) para(x, width, size float64, font string, c rgb, s string) {
	lh := size * 1.35
	p.in("P", func() {
		for _, l := range spaced(wrapText(s, width, size, font)) {
			p.ensure(lh)
			p.text(x, p.y+size, size, font, c, l)
			p.y += lh
		}
	})
}

// The room a section's heading takes, a subheading, and the charts under
// some of them, so a heading goes over the page with its chart.
const (
	headingH  = 38.0
	subheadH  = 22.0
	barChartH = 114.0 + markRow
	hourBarsH = 76.0
	latencyH  = 92.0 // the latency chart's plot, the first under "Over time"

	// An entry before and since: its name, eight rows and the note.
	beforeSinceH = 205.0
)

// heading starts a numbered section; name is its named destination.
func (p *pdf) heading(name, s string) {
	p.ensure(110) // room for the heading and the start of what follows
	p.y += 10
	p.mark(name, s, false)
	p.in("H2", func() { p.text(margin, p.y+13, 13, "F2", cInk, s) })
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

// chartH is the room a chart with a plot h high takes.
func chartH(h float64) float64 { return h + 34 + markRow }

// chart draws a line chart over the report's time buckets, shading downtime
// red: one figure, described in words from the same numbers.
func (p *pdf) chart(rep *Report, title, unit string, series []chartSeries, down []float64, threshold float64, h float64) {
	p.ensure(chartH(h))
	p.figure(chartAlt(rep, title, unit, series, down, threshold), func() { p.drawChart(rep, title, unit, series, down, threshold, h) })
}

func (p *pdf) drawChart(rep *Report, title, unit string, series []chartSeries, down []float64, threshold float64, h float64) {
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
	p.y += 16 + markRow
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
	p.chartAxis(rep, plotX, top, plotW, h)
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

// statBox is a number in a panel: its label, value and what it counts, read
// as one paragraph. With link set, the box goes there (link.dest), and
// link.alt says where.
func (p *pdf) statBox(x, y, w float64, label, value, sub string, c rgb, link pdfLink) {
	p.rect(x, y, w, 52, cPanel)
	p.rect(x, y, 3, 52, c)
	p.in("P", func() {
		draw := func() {
			e := p.open("Span")
			e.actual = label + ": " // drawn in capitals, which a screen reader may spell out
			p.text(x+10, y+14, 7.5, "F1", cMuted, strings.ToUpper(label))
			p.close()
			if sub != "" {
				value += " "
			}
			p.text(x+10, y+33, 16, "F2", cInk, value)
			if sub != "" {
				p.text(x+10, y+45, 7, "F1", cMuted, sub)
			}
		}
		if link.dest == "" {
			draw()
			return
		}
		link.x, link.y, link.w, link.h = x, y, w, 52
		p.linkTo(link, draw)
	})
}

// rowMark is the colour bar at the start of a table row. With alt, the
// colour says something no column does, so it's a figure described by alt;
// without, it repeats a column, and it's decoration.
type rowMark struct {
	c   rgb
	alt string
}

// tableStart is the room a table's header and first row take, so a section's
// heading isn't left at the foot of a page with only the header under it.
func tableStart(widths []float64, rows [][]string) float64 {
	if len(rows) == 0 {
		return 0
	}
	n := 1
	for i, c := range rows[0] {
		n = max(n, len(wrapText(strings.TrimPrefix(c, "`"), widths[i]*(pageW-2*margin)-8, tableSize, "F1")))
	}
	return min(17+float64(n)*tableSize*1.3+5, 400)
}

// tableSize is a table's text size.
const tableSize = 8.0

// table draws rows with wrapped cells. widths are fractions of the page
// width. A column's title is drawn in capitals and read as written; one
// written "shown|read" is drawn as shown and read as read. With rowHead,
// each row's first cell names it.
func (p *pdf) table(cols []string, widths []float64, rows [][]string, marks []rowMark, rowHead bool) {
	full := pageW - 2*margin
	size := tableSize
	lh := size * 1.3
	drawHeader := func(tagged bool) {
		p.rect(margin, p.y, full, 15, cPanel)
		x := margin
		for i, c := range cols {
			shown, read, ok := strings.Cut(c, "|")
			if !ok {
				read = shown
			}
			if tagged {
				e := p.open("TH")
				e.scope, e.actual = "Column", read
			}
			p.text(x+4, p.y+10.5, 7.5, "F2", cMuted, strings.ToUpper(shown))
			if tagged {
				p.close()
			}
			x += widths[i] * full
		}
		p.y += 17
	}
	p.ensure(40)
	p.open("Table")
	defer p.close()
	p.in("TR", func() { drawHeader(true) })
	for ri, row := range rows {
		var cells [][]string
		maxL := 1
		for i, c := range row {
			font := "F1"
			if strings.HasPrefix(c, "`") {
				font = "F3"
				c = c[1:]
			}
			ls := spaced(wrapText(c, widths[i]*full-8, size, font))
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
			p.artifact(func() { drawHeader(false) }) // the header again, on the next page: read once
		}
		x := margin
		p.open("TR")
		for i, ls := range cells {
			col := cInk
			e := p.open("TD")
			if i == 0 && rowHead {
				e.tag, e.scope = "TH", "Row"
			}
			for j, l := range ls {
				font := "F1"
				if strings.HasPrefix(l, "`") {
					font, l = "F3", l[1:]
				}
				p.text(x+5, p.y+size+1+float64(j)*lh, size, font, col, l)
			}
			if i == 0 && ri < len(marks) {
				m := marks[ri]
				draw := func() { p.rect(margin, p.y, 2.5, h-3, m.c) }
				if m.alt != "" {
					p.figure(m.alt, draw)
				} else {
					draw()
				}
			}
			p.close()
			x += widths[i] * full
		}
		p.close()
		p.y += h
		p.line(margin, p.y-2, margin+full, p.y-2, 0.3, cRule)
	}
}

// RenderPDF lays the report out twice: first to find its headings, so the
// contents on page 1 can be given its room, then for real, recording each
// heading's page for the contents, the bookmarks and the links. The headings
// come from the data, not the layout, so both passes have the same ones.
func RenderPDF(rep *Report) []byte {
	rows := 0
	if first := layoutPDF(rep, 0); len(first.toc) > 0 {
		_, rows = tocColumns(first.toc)
	}
	p := layoutPDF(rep, rows)
	p.contents(rows)
	return p.bytes(rep)
}

// layoutPDF draws the report, leaving room for a contents of tocRows lines
// under the title block.
func layoutPDF(rep *Report, tocRows int) *pdf {
	p := newPDF()
	tt := rep.Totals
	from, to := time.Unix(rep.From, 0), time.Unix(rep.To, 0)
	if g := time.Unix(rep.AsAt, 0); to.After(g) {
		to = g
	}

	// Title block
	p.rect(0, 0, pageW, 92, rgb{0.10, 0.13, 0.20})
	p.in("H1", func() { p.text(margin, 38, 20, "F2", rgb{1, 1, 1}, pdfTitle) })
	p.in("P", func() {
		p.text(margin, 57, 10, "F1", rgb{0.80, 0.84, 0.92}, fmt.Sprintf("%s  to  %s   (%s)", from.Format("Mon 2 Jan 2006 15:04"), to.Format("Mon 2 Jan 2006 15:04"), rep.TZ))
	})
	sub := "Monitored from " + HostNames(rep)
	if sv := rep.Service; sv.ISP != "" || sv.ServiceID != "" {
		sub = strings.Trim(strings.Join([]string{sv.ISP, sv.ServiceID, sv.Connection}, "  ·  "), " ·")
		sub = strings.ReplaceAll(sub, "  ·    ·  ", "  ·  ")
	}
	p.in("P", func() { p.text(margin, 74, 8.5, "F1", rgb{0.65, 0.70, 0.80}, sub) })
	p.y = 108
	if tocRows > 0 {
		p.y += contentsHeight(tocRows) + 4
		p.tocElem = p.in("Div", func() {}) // filled in by contents, once the pages are known
	}

	// 1 Service details
	sv := rep.Service
	p.heading("service-details", "1  Service details")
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
	add("Plan speed", sv.Plan())
	add("Monitored from", rep.Host+" (droptrace "+rep.Version+")")
	add("Period", fmt.Sprintf("%s to %s, %s", from.Format("Mon 2 Jan 2006 15:04"), to.Format("Mon 2 Jan 2006 15:04"), rep.TZ))
	p.kvTable(kv)
	if rep.ServiceHidden {
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Service details are left out of reports from the web page while it has no login. Set WEB_USER and a password (droptrace web-password), or export the report from the app or with droptrace export.")
	} else if sv.Customer == "" && sv.ISP == "" && sv.ServiceID == "" {
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Service details aren't filled in. Add them in Settings > Your service (or report.conf) so the ISP can find the service.")
	}
	if ds := rep.Diagnostics; len(ds) > 0 {
		p.subhead(DiagHeading)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, DiagNote)
		p.y += 4
		latest := [][]string{{"When", ds[0].WhenText("Mon 2 Jan 2006 15:04")}}
		for _, part := range ds[0].DiagParts() {
			latest = append(latest, []string{part[0], part[1]})
		}
		p.kvTable(latest)
		p.diagPhotos(ds[0], rep.photo)
		if len(ds) > 1 {
			var earlier [][]string
			for i, e := range ds[1:] {
				if i == diagEarlierMax {
					earlier = append(earlier, []string{"", fmt.Sprintf("And %d earlier, in diagnostics.json in the evidence pack.", len(ds)-1-diagEarlierMax)})
					break
				}
				earlier = append(earlier, []string{e.WhenText("2 Jan 2006 15:04"), strings.TrimSpace(e.Summary() + " " + e.PhotosNote())})
			}
			p.subhead("Earlier entries")
			p.table([]string{"When", "What you noted"}, []float64{.3, .7}, earlier, nil, false)
		}
		for i := range rep.BeforeSince {
			b := &rep.BeforeSince[i]
			if i == 0 {
				p.ensure(subheadH + beforeSinceH)
				p.subhead(BeforeSinceHeading)
			}
			p.ensure(beforeSinceH) // each entry in one piece, not its name on one page and its figures on the next
			p.para(margin, pageW-2*margin, 8.5, "F2", cInk, b.When)
			p.para(margin, pageW-2*margin, 8.5, "F1", cInk, human.Truncate(b.Summary, 300))
			p.y += 3
			p.table([]string{"Measured", "Before", "Since"}, []float64{.26, .37, .37}, b.Rows(), nil, true)
			p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, b.Note())
			p.y += 6
		}
		if rep.BeforeSinceMore > 0 {
			p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, beforeSinceLeftOut(rep.BeforeSinceMore))
		}
	}

	// 2 Test method
	md := rep.Method
	p.heading("how-it-was-tested", "2  How it was tested")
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
	add("A dropout is", "every internet target missing "+md.DropText("ping")+"; it ends at the first reply")
	other := []string{fmt.Sprintf("traceroute every %s and at the start and end of every dropout", human.Dur(time.Duration(md.TraceEvery)*time.Second))}
	if md.DNSEvery > 0 {
		other = append(other, "DNS lookups every "+human.Dur(time.Duration(md.DNSEvery)*time.Second))
	}
	if md.TCPEvery > 0 {
		other = append(other, "TCP connections every "+human.Dur(time.Duration(md.TCPEvery)*time.Second))
	}
	if md.TLSEvery > 0 {
		other = append(other, "TLS handshakes every "+human.Dur(time.Duration(md.TLSEvery)*time.Second))
	}
	if md.MTUEvery > 0 {
		other = append(other, "path MTU every "+human.Dur(time.Duration(md.MTUEvery)*time.Second))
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
	p.heading("normal-vs-seen", "3  Normal for this connection vs what was seen")
	if len(rep.Baselines) > 0 {
		for _, n := range rep.BaselineNotes {
			p.para(margin, pageW-2*margin, 8.5, "F1", cInk, n)
		}
		for i, u := range rep.Baselines {
			if len(rep.Baselines) > 1 {
				when := whenText(rep.Baselines, i)
				p.subheadAs(when+" (measured "+time.Unix(u.Baseline.Measured, 0).Format("2 Jan 2006")+")", when)
			}
			rows, marks := normalVsSeen(u)
			p.table([]string{"|Probe", "Normal", "Slow / severe", "Jitter", "Seen", "Seen loss", "Seen jitter"}, []float64{.26, .1, .16, .1, .12, .13, .13}, rows, marks, true)
			bl := u.Baseline
			text := fmt.Sprintf("\"Normal\" and its jitter were measured over %s on %s while the connection was healthy%s, from %d pings to each target.",
				human.Dur(time.Duration(bl.Seconds)*time.Second), time.Unix(bl.Measured, 0).Format(reportTime), map[bool]string{true: " over " + bl.Connection, false: ""}[bl.Connection != ""], bl.targetPings())
			if i == len(rep.Baselines)-1 {
				over := "this report's period"
				if i > 0 {
					over = "the time each baseline was in force"
				}
				text += " \"Seen\" is the average over " + over + ", including slow times; loss for each probe includes dropouts. Green: within normal; amber: above the slow limit, 1% loss or the jitter limit; red: above the severe limit or 5% loss."
			}
			p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, text)
		}
	} else {
		p.para(margin, pageW-2*margin, 8.5, "F1", cInk, "The connection hasn't been measured, so standard limits were used (slow from 150 ms, severe from 400 ms). Averages for this period: latency "+human.Ms(tt.AvgLatency)+" ms, loss "+fmt.Sprintf("%.2f%%", tt.AvgLoss)+", jitter "+human.Ms(tt.AvgJitter)+" ms.")
	}

	// 4 Fault summary
	incs := reportIncidents(rep)
	fs := faultSummary(rep, incs)
	p.heading("fault-summary", "4  Fault summary")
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
	// The counts jump to their lists: each dropout in 6, each incident in 5.
	measured := pdfLink{dest: "what-was-measured", alt: "Each dropout, in 6 What was measured"}
	p.statBox(margin, p.y, bw, "Uptime", fmt.Sprintf("%.3f%%", tt.UptimePct), "of the time monitored", upColor, pdfLink{})
	p.statBox(margin+(bw+8), p.y, bw, "Dropouts", fmt.Sprint(tt.Dropouts), "all targets unreachable", dropColor, measured)
	p.statBox(margin+2*(bw+8), p.y, bw, "Time down", human.Dur(time.Duration(tt.DownSec)*time.Second), "longest "+human.Dur(time.Duration(tt.LongestSec)*time.Second), dropColor, measured)
	p.statBox(margin+3*(bw+8), p.y, bw, "Incidents", fmt.Sprint(fs.Incidents), fmt.Sprintf("%d critical · %d high", fs.BySeverity["critical"], fs.BySeverity["high"]), sevColor["high"],
		pdfLink{dest: "incidents", alt: "Each incident, in 5 Every incident"})
	p.y += 60
	p.statBox(margin, p.y, bw, "Latency", human.Ms(tt.AvgLatency)+" ms", "95% under "+human.Ms(tt.P95Latency)+" ms", cBlue, pdfLink{})
	p.statBox(margin+(bw+8), p.y, bw, "Packet loss", fmt.Sprintf("%.2f%%", tt.AvgLoss), "outside dropouts", cBlue, pdfLink{})
	p.statBox(margin+2*(bw+8), p.y, bw, "Jitter", human.Ms(tt.AvgJitter)+" ms", "average", cBlue, pdfLink{})
	p.statBox(margin+3*(bw+8), p.y, bw, "Degraded", fmt.Sprintf("%d min", tt.DegradedMin), human.Plural("period", tt.Degraded), cAmber, pdfLink{})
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
		p.para(margin, full, 7.5, "F1", cMuted, LayerNote())
		p.para(margin, full, 7.5, "F1", cMuted, PingNote)
	}
	if tt.DownSec > 0 || fs.Incidents > 0 {
		p.ensure(subheadH + barChartH)
		p.subhead("Time down by " + rep.Unit)
		p.barChart(rep, fs.BarInc)
		if rep.Unit != UnitHour { // up to 3 days, the chart above has each hour
			p.ensure(subheadH + hourBarsH)
			p.subhead("Time of day")
			p.hourBars(fs.HourDown, fs.HourInc)
		}
		if len(fs.Worst) > 0 {
			p.para(margin, pageW-2*margin, 8, "F1", cInk, "Worst hours: "+strings.Join(fs.Worst, "; ")+".")
		}
	}
	if len(rep.Patterns) > 0 {
		p.subhead("Patterns")
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, rep.PatternsNote)
		for _, l := range rep.Patterns {
			p.para(margin, pageW-2*margin, 8, "F1", cInk, l)
		}
	}

	// Charts
	p.ensure(subheadH + 30 + chartH(latencyH)) // 30: the note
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
	p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Red shading marks time when no internet target answered. The dashed amber line is the slow-connection threshold. "+markNote[rep.Unit])
	p.y += 4
	p.chart(rep, "Latency (average across targets)", "ms", latS, down, rep.Thresholds["latency"], latencyH)
	p.chart(rep, "Packet loss outside dropouts", "%", []chartSeries{loss}, down, rep.Thresholds["loss"], 70)
	p.chart(rep, "Jitter", "ms", []chartSeries{jit}, down, rep.Thresholds["jitter"], 70)
	if anyDNS {
		p.chart(rep, "DNS lookup and TCP connect time", "ms", []chartSeries{dns, tcp}, down, 0, 70)
	}

	// 5 Every incident
	var rows [][]string
	// Each row's bar is the severity's colour, which the Severity column says.
	var marks []rowMark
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
		if d := DuringText(in.Rec); d != "" {
			what += "\n" + d
		}
		for _, n := range DiagBeside(rep.Diagnostics, in.Start, incEnd(in.Rec, rep.AsAt)) {
			what += "\n" + n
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
		dur := human.Dur(time.Duration(incEnd(in.Rec, rep.AsAt)-in.Start) * time.Second)
		rows = append(rows, []string{time.Unix(in.Start, 0).Format("2006-01-02 15:04:05") + "\nto " + end, dur, human.CapFirst(in.Sev), what, where})
		marks = append(marks, rowMark{c: sevColor[in.Sev]})
	}
	widths := []float64{.15, .09, .09, .33, .34}
	p.ensure(headingH + tableStart(widths, rows))
	p.heading("incidents", fmt.Sprintf("5  Every incident (%d)", len(incs)))
	if len(incs) == 0 {
		p.para(margin, pageW-2*margin, 9, "F1", cInk, "No incidents in this period.")
	} else {
		p.table([]string{"When", "Lasted", "Severity", "What happened", "Where, and the verdict"}, widths, rows, marks, false)
		if len(incs) > 400 {
			p.para(margin, pageW-2*margin, 8, "F1", cMuted, fmt.Sprintf("The newest 400 of %d incidents are listed; the rest are in incidents.csv in the evidence pack.", len(incs)))
		}
	}

	// 6 What was measured
	p.heading("what-was-measured", "6  What was measured")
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
		p.table([]string{"When", "Lasted", "What happened", "Measured"}, []float64{.17, .11, .24, .48}, frows, nil, false)
		if len(rep.Facts) > 400 {
			p.para(margin, pageW-2*margin, 8, "F1", cMuted, fmt.Sprintf("The newest 400 of %d are listed; the rest are in events.csv in the evidence pack.", len(rep.Facts)))
		}
	}

	// 7 Supporting evidence
	p.heading("supporting-evidence", "7  Supporting evidence")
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
	p.subheadAs(fmt.Sprintf("Public IP changes %d · route changes %d · path MTU changes %d · DNS outages %d · TCP outages %d · TLS outages %d · router outages %d", tt.IPChanges, tt.RouteChanges, tt.MTUChanges, tt.DNSOutages, tt.TCPOutages, tt.TLSOutages, tt.GatewayDowns), "Network changes and outages")
	if len(rows) > 0 {
		p.table([]string{"When", "Event", "Lasted", "Details"}, []float64{.17, .23, .11, .49}, rows, nil, false)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "A public IP change can mean the connection to the ISP was set up again (it can also come from the ISP reassigning the address, or a VPN or backup connection), so each change is recorded even if pings barely missed. DNS, TCP and TLS failures are counted only while pings to the targets kept working.")
	} else {
		p.para(margin, pageW-2*margin, 8.5, "F1", cInk, "No other events in this period.")
	}
	p.subhead("Speed tests")
	if len(rep.SpeedTests) == 0 {
		p.para(margin, pageW-2*margin, 8.5, "F1", cInk, "None run in this period. Speed tests run when someone asks for one, and at set times of day only while that's turned on (SPEEDTEST_SCHEDULE).")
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
			lat := human.MsShort(s.IdleMs) + " / " + human.MsShort(math.Max(s.DownLoadMs, s.UpLoadMs))
			if s.JitterMs > 0 {
				lat += ", jitter " + human.Ms(s.JitterMs) + " ms"
			}
			if s.LossPct != nil {
				lat += fmt.Sprintf(", loss %g%%", human.Round1(*s.LossPct))
			}
			mode := s.Mode
			if s.Scheduled != "" {
				mode += ", scheduled"
			}
			rows = append(rows, []string{time.Unix(s.At, 0).Format("2006-01-02 15:04"), mb(s.DownMbps, s.DownCapped), mb(s.UpMbps, s.UpCapped), lat, via + " · " + mode})
		}
		p.table([]string{"When", "Download", "Upload", "Latency idle / loaded", "Via"}, []float64{.15, .15, .15, .27, .28}, rows, nil, false)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, speedNote(rep.SpeedTests))
		if len(rep.SpeedRanges) > 0 {
			p.y += 4
			rows = nil
			for _, r := range rep.SpeedRanges {
				down, up := r.Text()
				rows = append(rows, []string{r.Name, r.Count(), down, up})
			}
			if sv := rep.Service; sv.Plan() != "" {
				rows = append(rows, []string{"Your plan", "", planCell(sv.PlanDown), planCell(sv.PlanUp)})
			}
			p.table([]string{"When", "Tests", "Download: slowest / middle / fastest", "Upload: slowest / middle / fastest"}, []float64{.24, .14, .31, .31}, rows, nil, false)
			p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, rep.SpeedNote)
		}
		var ookla []*logstore.SpeedResult
		for _, s := range rep.SpeedTests {
			if s.ResultURL != "" {
				ookla = append(ookla, s)
			}
		}
		if len(ookla) > 0 {
			p.y += 4
			p.para(margin, pageW-2*margin, 8.5, "F2", cInk, "Ookla's result pages (Ookla keeps each result: anyone with the link can check it)")
			for _, s := range ookla {
				at := time.Unix(s.At, 0).Format("2006-01-02 15:04")
				p.webLink(margin, 8, at+"   ", s.ResultURL, "Ookla's result page for the test at "+at)
			}
		}
	}
	if len(rep.SpeedMissed) > 0 {
		p.y += 4
		p.para(margin, pageW-2*margin, 8.5, "F1", cInk, SpeedMissedText(rep.SpeedMissed))
		rows = nil
		for i := len(rep.SpeedMissed) - 1; i >= 0 && len(rows) < speedMissedMax; i-- {
			m := rep.SpeedMissed[i]
			rows = append(rows, []string{time.Unix(m.At, 0).Format("2006-01-02 15:04"), human.CapFirst(m.Text())})
		}
		if more := len(rep.SpeedMissed) - len(rows); more > 0 {
			rows = append(rows, []string{"", fmt.Sprintf("And %d earlier, in the raw logs.", more)})
		}
		p.table([]string{"Given up on", "Scheduled for"}, []float64{.2, .8}, rows, nil, false)
	}

	// 8 Appendix
	p.heading("appendix", "8  Appendix")
	if len(rep.Probes) > 0 {
		head := "Each target, your router and the route hops"
		for _, pr := range rep.Probes {
			if pr.Kind == "lan" {
				head = "Each target, your router, your LAN addresses and the route hops"
				break
			}
		}
		p.subhead(head)
		rows = nil
		for _, pr := range rep.Probes {
			kind := map[string]string{"gateway": "Your router", "lan": "LAN address", "hop": "Route hop", "target": "Internet target", "target6": "IPv6 target"}[pr.Kind]
			rows = append(rows, []string{pr.Name, kind, human.Ms(pr.Avg) + " ms", fmt.Sprintf("%.2f%%", pr.Loss), human.Ms(pr.Jit) + " ms", fmt.Sprint(pr.Sent), fmt.Sprint(pr.Recv), fmt.Sprint(pr.Sent - pr.Recv)})
		}
		p.table([]string{"Probe", "Type", "Latency", "Loss", "Jitter", "Pings sent", "Pings received", "Pings lost"}, []float64{.23, .13, .10, .09, .09, .11, .14, .11}, rows, nil, true)
		p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "Loss figures include dropouts. Many ISP routers give pings to themselves a low priority, so some loss on a middle hop is normal when the hops after it are fine.")
	}
	if len(rep.Bars) > 1 {
		p.subhead("By " + rep.Unit)
		rows = nil
		for _, d := range rep.Bars {
			if d.MonitoredSec == 0 {
				rows = append(rows, []string{d.title(), "no data", "", "", "", "", "", ""})
				continue
			}
			rows = append(rows, []string{d.title(), fmt.Sprint(d.Dropouts), human.Dur(time.Duration(d.DownSec) * time.Second), fmt.Sprintf("%.3f%%", d.UptimePct),
				human.Ms(d.AvgLatency) + " ms", fmt.Sprintf("%.2f%%", d.Loss), human.Ms(d.Jitter) + " ms", fmt.Sprintf("%d min", d.DegradedMin)})
		}
		p.table([]string{UnitHead[rep.Unit], "Dropouts", "Down", "Uptime", "Latency", "Loss", "Jitter", "Degraded"}, []float64{.22, .10, .12, .12, .12, .10, .11, .11}, rows, nil, true)
	}
	if len(rep.Gaps) > 0 {
		p.subheadAs("No data (monitor not running, the computer asleep, or the log left out)", "No data")
		rows = nil
		for _, g := range rep.Gaps {
			rows = append(rows, []string{time.Unix(g.Start, 0).Format("2006-01-02 15:04"), time.Unix(g.End, 0).Format("2006-01-02 15:04"), human.Dur(time.Duration(g.End-g.Start) * time.Second), gapWhy(g)})
		}
		p.table([]string{"From", "To", "Length", "Why"}, []float64{.25, .25, .2, .3}, rows, nil, false)
	}
	p.para(margin, pageW-2*margin, 7.5, "F1", cMuted, "The evidence pack (ZIP) has every log line, the per-minute data, and these tables as CSV files.")
	return p
}

var sevColor = map[string]rgb{"critical": rgb{0.78, 0.12, 0.14}, "high": rgb{0.93, 0.45, 0.22}, "medium": rgb{0.93, 0.68, 0.10}, "low": cBlue, "info": cMuted}

// diagPhotos draws an entry's photos small, side by side, each a Figure
// described by its caption (or a description made for it), with the
// caption under it (#106). read gets a photo's JPEG by its hash.
func (p *pdf) diagPhotos(e DiagEntry, read func(string) ([]byte, error)) {
	if len(e.Photos) == 0 {
		return
	}
	const gap, boxH, capSize, capLine = 10.0, 110.0, 7.0, 9.0
	cw := (pageW - 2*margin - gap*float64(DiagMaxPhotos-1)) / float64(DiagMaxPhotos)
	type cell struct {
		img    int // index in p.images, or -1: it can't be read
		dw, dh float64
		lines  []string
	}
	var cells []cell
	tallest := 0
	for i, ph := range e.Photos {
		c := cell{img: -1}
		if read != nil {
			if b, err := read(ph.SHA256); err == nil {
				if cfg, err := jpeg.DecodeConfig(bytes.NewReader(b)); err == nil && cfg.Width > 0 && cfg.Height > 0 &&
					(cfg.ColorModel == color.YCbCrModel || cfg.ColorModel == color.GrayModel) {
					sc := math.Min(cw/float64(cfg.Width), boxH/float64(cfg.Height))
					c.dw, c.dh = float64(cfg.Width)*sc, float64(cfg.Height)*sc
					p.images = append(p.images, pdfImage{jpg: b, w: cfg.Width, h: cfg.Height, gray: cfg.ColorModel == color.GrayModel})
					c.img = len(p.images) - 1
				}
			}
		}
		text := ph.Caption
		if text == "" {
			text = fmt.Sprintf("Photo %d", i+1)
		}
		c.lines = spaced(wrapText(text, cw, capSize, "F1"))
		tallest = max(tallest, len(c.lines))
		cells = append(cells, c)
	}
	p.ensure(boxH + 6 + float64(tallest)*capLine + 10)
	p.y += 4
	top := p.y
	for i, c := range cells {
		x := margin + float64(i)*(cw+gap)
		if c.img >= 0 {
			y := top + boxH - c.dh // their feet on one line
			p.figure(PhotoAlt(e, i), func() {
				fmt.Fprintf(p.cur, "q %.2f 0 0 %.2f %.2f %.2f cm /Im%d Do Q\n", c.dw, c.dh, x, pageH-y-c.dh, c.img)
			})
		} else {
			p.rect(x, top, cw, boxH, cPanel)
			p.in("P", func() { p.text(x+6, top+boxH/2, 7.5, "F1", cMuted, "This photo can't be read.") })
		}
		p.in("P", func() {
			for j, l := range c.lines {
				p.text(x, top+boxH+6+capSize+float64(j)*capLine, capSize, "F1", cMuted, l)
			}
		})
	}
	p.y = top + boxH + 6 + float64(tallest)*capLine + 8
}

// subhead is a small heading inside a section, listed in the contents and
// bookmarks as itself.
func (p *pdf) subhead(s string) { p.subheadAs(s, s) }

// subheadAs is a subheading listed as toc (shorter than what it shows).
func (p *pdf) subheadAs(s, toc string) {
	p.ensure(60) // and a table's header with a row
	p.y += 6
	p.mark(slug(toc), toc, true)
	p.in("H3", func() { p.text(margin, p.y+9, 9.5, "F2", cInk, s) })
	p.y += 16
}

// mark records a heading at the current position for the contents and
// bookmarks, with name made unique.
func (p *pdf) mark(name, title string, sub bool) {
	base := name
	for n := 2; ; n++ {
		taken := false
		for _, e := range p.toc {
			taken = taken || e.name == name
		}
		if !taken {
			break
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
	p.toc = append(p.toc, tocEntry{title: title, sub: sub, name: name, page: len(p.pages) - 1, y: p.y})
}

// speedMissedMax is how many scheduled tests without a result are listed.
const speedMissedMax = 20

// planCell is one of the plan's speeds, or a dash when it isn't given.
func planCell(v float64) string {
	if v <= 0 {
		return "–"
	}
	return human.Num(v) + " Mbps"
}

// speedNote says how the tests in the table were run, for the providers
// they used.
func speedNote(tests []*logstore.SpeedResult) string {
	var own []string
	ookla := false
	for _, s := range tests {
		name := s.Provider
		switch name {
		case "Ookla":
			ookla = true
			continue
		case "":
			name = "Cloudflare" // before there was a choice
		}
		if !slices.Contains(own, name) {
			own = append(own, name)
		}
	}
	var out []string
	if len(own) > 0 {
		slices.Sort(own)
		out = append(out, "The "+strings.Join(own, " and ")+" tests are DropTrace's own: download, then upload, over six connections, stopping when the speed settles, after 8 seconds each, or at the data limit. \"Capped\" means one stopped before the speed settled, so the real speed may be higher.")
	}
	if ookla {
		out = append(out, "The Ookla tests ran in Ookla's Speedtest CLI (installed separately), against the Ookla server shown; DropTrace records what the CLI reports.")
	}
	return strings.Join(out, " ")
}

// webLink writes a line of text, then the web address after it as a link;
// alt says what it opens.
func (p *pdf) webLink(x, size float64, label, uri, alt string) {
	lh := size * 1.35
	p.ensure(lh)
	p.in("P", func() {
		p.text(x, p.y+size, size, "F1", cInk, label)
		ux := x + textWidth(label, size, "F1")
		p.linkTo(pdfLink{x: ux, y: p.y, w: textWidth(uri, size, "F1"), h: lh, uri: uri, alt: alt}, func() {
			p.text(ux, p.y+size, size, "F1", cBlue, uri)
		})
	})
	p.y += lh
}

// The contents on page 1: two columns of headings with their pages, each
// line a link to its heading.
const (
	tocTop  = 108.0 // under the title block
	tocLine = 12.0
	tocHead = 22.0 // its label
)

func contentsHeight(rows int) float64 { return tocHead + float64(rows)*tocLine + 6 }

// tocColumns splits the headings into two columns at a section, as evenly as
// it can: the first column is toc[:split]. rows is the longer column's length.
func tocColumns(toc []tocEntry) (split, rows int) {
	split, rows = len(toc), len(toc)
	for k := 1; k < len(toc); k++ {
		if toc[k].sub {
			continue
		}
		if r := max(k, len(toc)-k); r < rows {
			split, rows = k, r
		}
	}
	return split, rows
}

// contents draws the contents in the room left for rows lines on page 1,
// once every heading's page is known.
func (p *pdf) contents(rows int) {
	if rows == 0 || len(p.toc) == 0 || p.tocElem == nil {
		return
	}
	cur, pg, se := p.cur, p.pg, p.se
	defer func() { p.cur, p.pg, p.se = cur, pg, se }()
	p.cur, p.pg, p.se = p.pages[0], 0, p.tocElem // read after the title block
	full := pageW - 2*margin
	p.rect(margin, tocTop, full, contentsHeight(rows), cPanel)
	label := p.open("P")
	label.actual = "Contents"
	p.text(margin+10, tocTop+14, 7.5, "F1", cMuted, "CONTENTS")
	p.close()
	p.open("TOC")
	defer p.close()
	split, _ := tocColumns(p.toc)
	cw := (full - 20 - 18) / 2
	for col, entries := range [][]tocEntry{p.toc[:split], p.toc[split:]} {
		x := margin + 10 + float64(col)*(cw+18)
		for i, e := range entries {
			if i >= rows {
				break // can't happen: both passes have the same headings
			}
			top := tocTop + tocHead + float64(i)*tocLine
			base := top + 9
			num := fmt.Sprint(e.page + 1)
			numX := x + cw - textWidth(num, 8, "F1")
			tx, size, font := x, 8.5, "F2"
			if e.sub {
				tx, size, font = x+10, 8, "F1"
			}
			title := e.title
			for title != "" && tx+textWidth(title, size, font) > numX-10 {
				r := []rune(strings.TrimSuffix(title, "…"))
				title = strings.TrimSpace(string(r[:len(r)-1])) + "…"
			}
			whole := strings.Join(strings.Fields(e.title), " ")
			p.in("TOCI", func() {
				p.in("Reference", func() { // PDF 2.0 puts a TOCI's link in one, as Acrobat does
					p.linkTo(pdfLink{x: x - 3, y: top, w: cw + 6, h: tocLine, dest: e.name, alt: whole + ", page " + num}, func() {
						t := p.open("Span")
						t.actual = whole + ", page " // the whole title, where it's cut short
						p.text(tx, base, size, font, cInk, title)
						p.close()
						p.text(numX, base, 8, "F1", cMuted, num)
					})
				})
			})
			if from, to := tx+textWidth(title, size, font)+4, numX-4; to > from {
				p.artifact(func() {
					p.color(cMuted, true)
					fmt.Fprintf(p.cur, "[0.6 2.4] 0 d 0.6 w %.2f %.2f m %.2f %.2f l S [] 0 d\n", from, pageH-base, to, pageH-base)
				})
			}
		}
	}
}

// slug makes a destination name from a title: "Speed tests" is speed-tests.
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}

// kvTable is label: value rows, without lines: a table of two columns, the
// first naming each row.
func (p *pdf) kvTable(rows [][]string) {
	full := pageW - 2*margin
	lw := 150.0
	p.open("Table")
	for _, r := range rows {
		ls := spaced(wrapText(r[1], full-lw, 8.5, "F1"))
		p.ensure(float64(len(ls))*11 + 4)
		p.in("TR", func() {
			e := p.open("TH")
			e.scope = "Row"
			p.text(margin, p.y+9, 8.5, "F2", cMuted, r[0])
			p.close()
			p.in("TD", func() {
				for j, l := range ls {
					p.text(margin+lw, p.y+9+float64(j)*11, 8.5, "F1", cInk, l)
				}
			})
		})
		p.y += float64(len(ls))*11 + 4
	}
	p.close()
	p.y += 2
}

// legend draws coloured keys with counts on one line, skipping zero counts:
// a list, its colours decoration (the bar above it is too).
func (p *pdf) legend(keys []string, info func(string) (string, rgb, int)) {
	lx := margin
	p.open("L")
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
		p.in("LI", func() {
			p.in("LBody", func() { p.text(lx+10, p.y, 8.5, "F1", cInk, s) })
		})
		lx += 26 + textWidth(s, 8.5, "F1")
	}
	p.close()
	p.y += 10
}

// hourBars shows downtime (red bars) and incidents (amber dots) by hour of
// day: a figure, described in words.
func (p *pdf) hourBars(down [24]float64, inc [24]int) {
	h := hourBarsH - 30
	p.ensure(hourBarsH)
	full := pageW - 2*margin
	bw := full / 24
	mx := 0.0
	for _, d := range down {
		mx = math.Max(mx, d)
	}
	top := p.y
	p.figure(hourAlt(down, inc), func() {
		p.line(margin, top+h, margin+full, top+h, 0.4, cRule)
		for i := 0; i < 24; i++ {
			x := margin + float64(i)*bw
			if down[i] > 0 && mx > 0 {
				bh := math.Max(2, h*down[i]/mx)
				p.rect(x+1.5, top+h-bh, bw-3, bh, cRed)
			}
			if inc[i] > 0 {
				s := fmt.Sprint(inc[i])
				box := math.Max(10, textWidth(s, 6, "F2")+3)
				p.rect(x+bw/2-box/2, top-2, box, 9, cAmber)
				p.text(x+bw/2-textWidth(s, 6, "F2")/2, top+5, 6, "F2", rgb{1, 1, 1}, s)
			}
			if i%3 == 0 {
				p.text(x+1, top+h+9, 6.5, "F1", cMuted, fmt.Sprintf("%02d:00", i))
			}
		}
	})
	p.y = top + h + 14
	note := "Red bars: time down in each hour of the day"
	if mx > 0 {
		note += " (tallest " + human.Dur(time.Duration(mx)*time.Second) + ")"
	}
	p.para(margin, full, 7, "F1", cMuted, note+". Amber boxes: medium or worse incidents that started in that hour.")
}

// pdfText is a string the bookmarks show: UTF-16BE with its byte order
// mark, so any character in a heading or an ISP's name shows as it is.
func pdfText(s string) string {
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, u := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&b, "%04X", u)
	}
	return b.String() + ">"
}

func (p *pdf) bytes(rep *Report) []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	out.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	np := len(p.pages)
	// 1 catalog, 2 pages, 3-5 fonts, 6 info, then page+content pairs, then
	// the links, then the bookmarks (their root, then one per heading),
	// then the structure tree.
	pageObj := func(i int) int { return 7 + 2*i }
	linkObj := func(i int) int { return 7 + 2*np + i }
	outlineObj := func(i int) int { return 7 + 2*np + len(p.links) + i } // 0 is the root
	nOutline := 0
	if len(p.toc) > 0 {
		nOutline = 1 + len(p.toc)
	}
	tagBase := 7 + 2*np + len(p.links) + nOutline
	tags := map[int]string{}
	last := tagBase - 1
	tagged := p.writeTags(func() int { last++; return last }, func(n int, b string) { tags[n] = b }, pageObj, linkObj, pdfTitle)
	// The photos come last, after the structure tree.
	xobjects := ""
	if len(p.images) > 0 {
		var ims []string
		for i := range p.images {
			ims = append(ims, fmt.Sprintf("/Im%d %d 0 R", i, last+1+i))
		}
		xobjects = " /XObject << " + strings.Join(ims, " ") + " >>"
	}
	dests := map[string]string{}
	for _, e := range p.toc {
		// A little above the heading, keeping the reader's zoom.
		dests[e.name] = fmt.Sprintf("[%d 0 R /XYZ 0 %.2f null]", pageObj(e.page), math.Min(pageH, pageH-e.y+6))
	}
	catalog := "<< /Type /Catalog /Pages 2 0 R" + tagged
	if len(p.toc) > 0 {
		names := human.SortedKeys(dests)
		var tree []string
		for _, n := range names {
			tree = append(tree, "("+pdfEsc(n)+") "+dests[n])
		}
		catalog += fmt.Sprintf(" /Outlines %d 0 R /PageMode /UseOutlines /Names << /Dests << /Names [%s] >> >>", outlineObj(0), strings.Join(tree, " "))
	}
	obj(catalog + " >>")
	kids := make([]string, np)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", pageObj(i))
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), np))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (droptrace %s) /CreationDate (D:%s) >>",
		pdfEsc(pdfTitle), pdfEsc(about.Version), time.Unix(rep.Generated, 0).UTC().Format("20060102150405Z")))
	for i, pg := range p.pages {
		p.cur = pg
		foot := fmt.Sprintf("droptrace  ·  %s  ·  page %d of %d", HostNames(rep), i+1, np)
		pg.WriteString("/Artifact << /Type /Pagination /Subtype /Footer >> BDC\n")
		p.raw = true
		p.line(margin, pageH-margin+2, pageW-margin, pageH-margin+2, 0.4, cRule)
		p.text(margin, pageH-margin+13, 7, "F1", cMuted, foot)
		p.textRight(pageW-margin, pageH-margin+13, 7, "F1", cMuted, "Generated "+time.Unix(rep.Generated, 0).Format("2006-01-02 15:04"))
		p.raw = false
		pg.WriteString("EMC\n")
		var annots []string
		for j, l := range p.links {
			if l.page == i && (dests[l.dest] != "" || l.uri != "") {
				annots = append(annots, fmt.Sprintf("%d 0 R", linkObj(j)))
			}
		}
		annot := ""
		if len(annots) > 0 {
			annot = " /Annots [" + strings.Join(annots, " ") + "]"
		}
		// /Tabs /S: the tab key goes through the links in reading order.
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 5 0 R >>%s >> /Contents %d 0 R%s /StructParents %d /Tabs /S >>", pageW, pageH, xobjects, 8+2*i, annot, i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", pg.Len(), pg.String()))
	}
	// Links go straight to their page (explicit destinations open in more
	// viewers than names do); the names are for links from outside. Each
	// says where it goes, and is in the structure tree after the pages.
	for j, l := range p.links {
		tag := fmt.Sprintf(" /Contents %s /StructParent %d", pdfText(l.alt), np+j)
		if l.uri != "" {
			obj(fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] /A << /S /URI /URI (%s) >>%s >>", l.x, pageH-l.y-l.h, l.x+l.w, pageH-l.y, pdfEsc(l.uri), tag))
			continue
		}
		d := dests[l.dest]
		if d == "" {
			d = fmt.Sprintf("[%d 0 R /XYZ 0 %.2f null]", pageObj(l.page), pageH) // unreachable: every link names a heading
		}
		obj(fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] /Dest %s%s >>", l.x, pageH-l.y-l.h, l.x+l.w, pageH-l.y, d, tag))
	}
	if len(p.toc) > 0 {
		p.outline(obj, outlineObj, dests)
	}
	for n := tagBase; n <= last; n++ {
		obj(tags[n])
	}
	for _, im := range p.images {
		cs := "/DeviceRGB"
		if im.gray {
			cs = "/DeviceGray"
		}
		obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream", im.w, im.h, cs, len(im.jpg), im.jpg))
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}

// outline writes the bookmarks: each section, open, with its subheadings
// inside. num(0) is the root's object and num(i+1) the heading p.toc[i]'s.
func (p *pdf) outline(obj func(string), num func(int) int, dests map[string]string) {
	parent := make([]int, len(p.toc)) // index in p.toc, or -1 for the root
	var tops []int
	children := map[int][]int{}
	for i, e := range p.toc {
		parent[i] = -1
		if e.sub && len(tops) > 0 {
			parent[i] = tops[len(tops)-1]
			children[parent[i]] = append(children[parent[i]], i)
		} else {
			tops = append(tops, i)
		}
	}
	ref := func(i int) string { return fmt.Sprintf("%d 0 R", num(i+1)) }
	obj(fmt.Sprintf("<< /Type /Outlines /First %s /Last %s /Count %d >>", ref(tops[0]), ref(tops[len(tops)-1]), len(p.toc)))
	for i, e := range p.toc {
		sibs, up := tops, fmt.Sprintf("%d 0 R", num(0))
		if parent[i] >= 0 {
			sibs, up = children[parent[i]], ref(parent[i])
		}
		b := fmt.Sprintf("<< /Title %s /Parent %s /Dest %s", pdfText(strings.Join(strings.Fields(e.title), " ")), up, dests[e.name])
		for k, s := range sibs {
			if s != i {
				continue
			}
			if k > 0 {
				b += " /Prev " + ref(sibs[k-1])
			}
			if k < len(sibs)-1 {
				b += " /Next " + ref(sibs[k+1])
			}
		}
		if kids := children[i]; len(kids) > 0 {
			b += fmt.Sprintf(" /First %s /Last %s /Count %d", ref(kids[0]), ref(kids[len(kids)-1]), len(kids))
		}
		obj(b + " >>")
	}
}

// normalVsSeen is the table of a baseline against what was seen while it was
// in force.
func normalVsSeen(u BaselineUse) (rows [][]string, marks []rowMark) {
	bl := u.Baseline
	order := map[string]int{"internet": 0, "target": 1, "target6": 2, "gateway": 3, "lan": 4, "hop": 5}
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
		case b.Kind == "lan":
			name = "LAN address " + strings.TrimPrefix(b.Name, "LAN ")
		case k == bl.ISPHop:
			name = "ISP's first router (" + b.Name + ")"
		}
		seen := []string{"no data", "", ""}
		mark := rowMark{cMuted, "Grey: no data"}
		if o, ok := u.Seen[k]; ok && o.Sent > 0 {
			seen = []string{human.Ms(o.Avg) + " ms", fmt.Sprintf("%.2f%%", o.Loss), human.Ms(o.Jit) + " ms"}
			mark = baselineMark(o.Avg, o.Loss, o.Jit, b)
		}
		rows = append(rows, []string{name, human.Ms(b.Median) + " ms", human.Ms(b.High) + " / " + human.Ms(b.Severe) + " ms", human.Ms(b.Jitter) + " ms", seen[0], seen[1], seen[2]})
		marks = append(marks, mark)
	}
	return rows, marks
}
