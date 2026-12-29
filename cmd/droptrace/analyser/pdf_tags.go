// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// The tagged PDF (#59): a structure tree, built as the report is laid out,
// that gives screen readers its headings, paragraphs, tables, figures (with
// alt text made from the same data) and links, in reading order. Every
// piece of text is marked content belonging to an element; lines, panels
// and colour bars are artifacts, and so is the page footer. The fonts are
// the standard 14, not embedded, so it isn't claimed as PDF/UA.

// selem is an element of the structure tree.
type selem struct {
	tag    string // Document, H1, H2, H3, P, Table, TR, TH, TD, Figure, Link, TOC, TOCI, Div
	alt    string // a Figure's description, in words
	actual string // what a screen reader says for text drawn otherwise (an upper-case label)
	scope  string // a TH's: Column or Row
	parent *selem
	kids   []skid
	obj    int // its object number, once written
}

// skid is one of an element's children: an element, marked content on a
// page, or a link annotation.
type skid struct {
	elem       *selem
	page, mcid int
	link       int // an index into pdf.links, or -1
}

// open starts an element inside the current one; close goes back up.
func (p *pdf) open(tag string) *selem {
	e := &selem{tag: tag, parent: p.se}
	p.se.kids = append(p.se.kids, skid{elem: e, link: -1})
	p.se = e
	return e
}

func (p *pdf) close() { p.se = p.se.parent }

// in draws what fn draws inside a new element.
func (p *pdf) in(tag string, fn func()) *selem {
	e := p.open(tag)
	fn()
	p.close()
	return e
}

// marked runs draw inside marked content of the current element on the
// current page, unless it's already inside some (a figure, an artifact).
func (p *pdf) marked(draw func()) {
	if p.raw {
		draw()
		return
	}
	pg := p.pg
	id := p.mcids[pg]
	p.mcids[pg]++
	p.se.kids = append(p.se.kids, skid{page: pg, mcid: id, link: -1})
	fmt.Fprintf(p.cur, "/%s <</MCID %d>> BDC\n", p.se.tag, id)
	p.raw = true
	draw()
	p.raw = false
	p.cur.WriteString("EMC\n")
}

// artifact draws decoration that isn't part of the content: lines, panels,
// colour bars, a table's repeated header.
func (p *pdf) artifact(draw func()) {
	if p.raw {
		draw()
		return
	}
	p.cur.WriteString("/Artifact BMC\n")
	p.raw = true
	draw()
	p.raw = false
	p.cur.WriteString("EMC\n")
}

// figure draws a picture as one Figure, described by alt.
func (p *pdf) figure(alt string, draw func()) {
	e := p.open("Figure")
	e.alt = alt
	p.marked(draw)
	p.close()
}

// linkTo makes l's rectangle on the current page a link, with what draw
// draws inside its Link element.
func (p *pdf) linkTo(l pdfLink, draw func()) {
	e := p.open("Link")
	l.page, l.elem = p.pg, e
	p.links = append(p.links, l)
	e.kids = append(e.kids, skid{link: len(p.links) - 1})
	draw()
	p.close()
}

// writeTags writes the structure tree, and returns the catalog's entries
// for it and each link annotation's /StructParent. pageObj and linkObj are
// the pages' and annotations' object numbers.
func (p *pdf) writeTags(alloc func() int, put func(int, string), pageObj func(int) int, linkObj func(int) int, title string) string {
	root, tree, meta := alloc(), alloc(), alloc()
	var number func(e *selem)
	number = func(e *selem) {
		e.obj = alloc()
		for _, k := range e.kids {
			if k.elem != nil {
				number(k.elem)
			}
		}
	}
	number(p.doc)
	// The parent tree: for each page, the element each MCID belongs to;
	// for each link annotation, its Link element.
	parents := make([][]int, len(p.pages))
	for i := range parents {
		parents[i] = make([]int, p.mcids[i])
	}
	var write func(e *selem, parent int)
	write = func(e *selem, parent int) {
		var kids []string
		for _, k := range e.kids {
			switch {
			case k.elem != nil:
				kids = append(kids, fmt.Sprintf("%d 0 R", k.elem.obj))
				write(k.elem, e.obj)
			case k.link >= 0:
				kids = append(kids, fmt.Sprintf("<< /Type /OBJR /Obj %d 0 R /Pg %d 0 R >>", linkObj(k.link), pageObj(p.links[k.link].page)))
			default:
				kids = append(kids, fmt.Sprintf("<< /Type /MCR /Pg %d 0 R /MCID %d >>", pageObj(k.page), k.mcid))
				parents[k.page][k.mcid] = e.obj
			}
		}
		b := fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /K [%s]", e.tag, parent, strings.Join(kids, " "))
		if e.alt != "" {
			b += " /Alt " + pdfText(e.alt)
		}
		if e.actual != "" {
			b += " /ActualText " + pdfText(e.actual)
		}
		if e.scope != "" {
			b += " /A << /O /Table /Scope /" + e.scope + " >>"
		}
		put(e.obj, b+" >>")
	}
	write(p.doc, root)
	var nums []string
	for i, ids := range parents {
		refs := make([]string, len(ids))
		for j, o := range ids {
			refs[j] = fmt.Sprintf("%d 0 R", o) // every MCID is an element's: the tagging test checks
		}
		nums = append(nums, fmt.Sprintf("%d [%s]", i, strings.Join(refs, " ")))
	}
	for j, l := range p.links {
		nums = append(nums, fmt.Sprintf("%d %d 0 R", len(p.pages)+j, l.elem.obj))
	}
	put(root, fmt.Sprintf("<< /Type /StructTreeRoot /K %d 0 R /ParentTree %d 0 R /ParentTreeNextKey %d >>", p.doc.obj, tree, len(p.pages)+len(p.links)))
	put(tree, "<< /Nums ["+strings.Join(nums, " ")+"] >>")
	xmp := `<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title><rdf:Alt><rdf:li xml:lang="x-default">` + xmlEsc(title) + `</rdf:li></rdf:Alt></dc:title>
<dc:language><rdf:Bag><rdf:li>en-AU</rdf:li></rdf:Bag></dc:language>
</rdf:Description></rdf:RDF></x:xmpmeta>
<?xpacket end="r"?>`
	put(meta, fmt.Sprintf("<< /Type /Metadata /Subtype /XML /Length %d >>\nstream\n%s\nendstream", len(xmp), xmp))
	return fmt.Sprintf(" /StructTreeRoot %d 0 R /MarkInfo << /Marked true >> /Lang (en-AU) /ViewerPreferences << /DisplayDocTitle true >> /Metadata %d 0 R", root, meta)
}

func xmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// baselineMark is the colour of a row in "Normal vs what was seen", and in
// words, which of the limits what was seen went over.
func baselineMark(lat, loss, jit float64, b ProbeBase) rowMark {
	var red, amber []string
	switch {
	case lat > b.Severe:
		red = append(red, "average latency above the severe limit")
	case lat > b.High:
		amber = append(amber, "average latency above the slow limit")
	}
	switch {
	case loss >= 5:
		red = append(red, "5% loss or more")
	case loss >= 1:
		amber = append(amber, "1% loss or more")
	}
	if jit > b.JitLimit {
		amber = append(amber, "jitter above its limit")
	}
	switch {
	case len(red) > 0:
		return rowMark{cRed, "Red: " + strings.Join(append(red, amber...), ", ")}
	case len(amber) > 0:
		return rowMark{cAmber, "Amber: " + strings.Join(amber, ", ")}
	}
	return rowMark{cGreen, "Green: within normal"}
}

// withUnit is a chart's value as its alt text says it.
func withUnit(v float64, unit string) string {
	if unit == "%" {
		return fmt.Sprintf("%g%%", human.Round2(v))
	}
	return human.Ms(v) + " " + unit
}

// chartAlt describes a chart in words, from the numbers it draws: each
// line's average, lowest and highest (and when), the points above the
// dashed line, and the points with time down. Numbers only, no causes.
func chartAlt(rep *Report, title, unit string, series []chartSeries, down []float64, threshold float64) string {
	n := len(rep.Series)
	if n == 0 {
		return "Chart: " + title + ". No data in this period."
	}
	f := "Mon 2 Jan 15:04"
	var b strings.Builder
	step := human.Plural("second", int(rep.Step))
	switch {
	case rep.Step%3600 == 0:
		step = human.Plural("hour", int(rep.Step/3600))
	case rep.Step%60 == 0:
		step = human.Plural("minute", int(rep.Step/60))
	}
	fmt.Fprintf(&b, "Chart: %s, %s to %s, a point every %s.", title, time.Unix(rep.Series[0].T, 0).Format(f),
		time.Unix(rep.Series[n-1].T+rep.Step, 0).Format(f), step)
	b.WriteString(marksAlt(rep.Unit, chartMarks(rep)))
	for _, s := range series {
		name := ""
		if len(series) > 1 {
			name = s.name + ": "
		}
		cnt, sum, above := 0, 0.0, 0
		lo, hi, at := 0.0, 0.0, int64(0)
		for i, v := range s.vals {
			if !s.has[i] {
				continue
			}
			if cnt == 0 || v < lo {
				lo = v
			}
			if cnt == 0 || v > hi {
				hi, at = v, rep.Series[i].T
			}
			cnt++
			sum += v
			if threshold > 0 && v > threshold {
				above++
			}
		}
		if cnt == 0 {
			fmt.Fprintf(&b, " %sno data.", name)
			continue
		}
		fmt.Fprintf(&b, " %saverage %s, lowest %s, highest %s (%s)", name, withUnit(sum/float64(cnt), unit), withUnit(lo, unit), withUnit(hi, unit), time.Unix(at, 0).Format(f))
		if threshold > 0 {
			fmt.Fprintf(&b, "; above the threshold line at %s in %d of %d points", withUnit(threshold, unit), above, cnt)
		}
		b.WriteString(".")
	}
	downN := 0
	for _, d := range down {
		if d > 0 {
			downN++
		}
	}
	if downN > 0 {
		fmt.Fprintf(&b, " Shaded red: no internet target answered during part of %s.", human.Plural("point", downN))
	}
	return b.String()
}

// marksAlt says where a chart's grey dashed lines are.
func marksAlt(unit string, marks []axisMark) string {
	if len(marks) == 0 {
		return ""
	}
	var at []string
	for _, m := range marks {
		at = append(at, m.text)
	}
	return " A new " + newUnit(unit) + " starts at: " + strings.Join(at, ", ") + "."
}

// barAlt describes the bars by hour, day, week or month in words.
func barAlt(rep *Report, inc []int) string {
	var d, in []string
	none := 0
	for i := range rep.Bars {
		b := &rep.Bars[i]
		if b.DownSec > 0 {
			d = append(d, b.Name+" "+human.Dur(time.Duration(b.DownSec)*time.Second))
		}
		if inc[i] > 0 {
			in = append(in, fmt.Sprintf("%s %d", b.Name, inc[i]))
		}
		if b.MonitoredSec == 0 {
			none++
		}
	}
	s := fmt.Sprintf("Chart: time down by %s, %s to %s. ", rep.Unit, rep.Bars[0].Name, rep.Bars[len(rep.Bars)-1].Name)
	if len(d) == 0 {
		s += "None."
	} else {
		s += strings.Join(d, ", ") + "; none in any other " + rep.Unit + "."
	}
	if none > 0 {
		s += fmt.Sprintf(" No data in %d of the %s.", none, human.Plural(rep.Unit, len(rep.Bars)))
	}
	if len(in) > 0 {
		s += " Medium or worse incidents that started in each " + rep.Unit + ": " + strings.Join(in, ", ") + "."
	}
	return s
}

// hourAlt describes the time-of-day bars in words.
func hourAlt(down [24]float64, inc [24]int) string {
	var d, in []string
	for h := 0; h < 24; h++ {
		if down[h] > 0 {
			d = append(d, fmt.Sprintf("%02d:00 %s", h, human.Dur(time.Duration(down[h])*time.Second)))
		}
		if inc[h] > 0 {
			in = append(in, fmt.Sprintf("%02d:00 %d", h, inc[h]))
		}
	}
	s := "Chart: time down in each hour of the day. "
	if len(d) == 0 {
		s += "None."
	} else {
		s += strings.Join(d, ", ") + "; none in the other hours."
	}
	if len(in) > 0 {
		s += " Medium or worse incidents that started in each hour: " + strings.Join(in, ", ") + "."
	}
	return s
}
