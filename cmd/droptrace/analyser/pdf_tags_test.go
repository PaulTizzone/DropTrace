// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// pdfOp is an operator in a content stream, with its operands as written.
type pdfOp struct {
	op   string
	args []string
}

// contentOps splits a content stream into its operators, skipping over
// strings (which can hold anything) and dictionaries' tokens.
func contentOps(s string) []pdfOp {
	var ops []pdfOp
	var args []string
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == ' ' || c == '\n' || c == '\r' || c == '\t':
			i++
		case c == '(':
			depth, j := 0, i
			for ; j < len(s); j++ {
				if s[j] == '\\' {
					j++
					continue
				}
				if s[j] == '(' {
					depth++
				} else if s[j] == ')' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			args = append(args, s[i:j+1])
			i = j + 1
		case strings.HasPrefix(s[i:], "<<"), strings.HasPrefix(s[i:], ">>"):
			args = append(args, s[i:i+2])
			i += 2
		case c == '[' || c == ']':
			args = append(args, string(c))
			i++
		default:
			j := i + 1
			for j < len(s) && !strings.ContainsRune(" \n\r\t()[]<>/", rune(s[j])) {
				j++
			}
			tok := s[i:j]
			i = j
			if c == '/' || c == '-' || c == '.' || c >= '0' && c <= '9' {
				args = append(args, tok)
			} else {
				ops = append(ops, pdfOp{tok, args})
				args = nil
			}
		}
	}
	return ops
}

// decodeText reads a text string written by pdfText.
func decodeText(t *testing.T, s string) string {
	t.Helper()
	m := regexp.MustCompile(`^<FEFF([0-9A-F]*)>`).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("not UTF-16 with a BOM: %.40s", s)
	}
	raw, _ := hex.DecodeString(m[1])
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = uint16(raw[2*i])<<8 | uint16(raw[2*i+1])
	}
	return string(utf16.Decode(u))
}

type mcKey struct{ page, mcid int }

type structElem struct {
	obj, parent int
	tag         string
	kids        []int   // child elements
	mcrs        []mcKey // marked content, in order
	objrs       []int   // annotations
	dict        string
}

var (
	reKid  = regexp.MustCompile(`<< /Type /MCR /Pg (\d+) 0 R /MCID (\d+) >>|<< /Type /OBJR /Obj (\d+) 0 R /Pg (\d+) 0 R >>|(\d+) 0 R`)
	reNums = regexp.MustCompile(`(\d+) \[([^\]]*)\]|(\d+) (\d+) 0 R`)
)

// tagged is what the tagging test reads out of a PDF.
type tagged struct {
	f       *pdfFile
	elems   map[int]*structElem
	order   []*structElem       // in reading order
	parents map[int]map[int]int // the parent tree: page -> MCID -> element
	annots  map[int]int         // the parent tree: key -> element
	text    map[mcKey]string    // what each piece of marked content draws
	tags    map[mcKey]string    // its tag in the content stream
}

// readTags reads the structure tree and checks every page's content stream:
// everything painted is marked content or an artifact, never both, and each
// MCID is used once.
func readTags(t *testing.T, f *pdfFile) *tagged {
	t.Helper()
	tg := &tagged{f: f, elems: map[int]*structElem{}, parents: map[int]map[int]int{}, annots: map[int]int{}, text: map[mcKey]string{}, tags: map[mcKey]string{}}
	cat := f.objs[1]
	for _, want := range []string{"/MarkInfo << /Marked true >>", "/Lang (en-AU)", "/DisplayDocTitle true"} {
		if !strings.Contains(cat, want) {
			t.Errorf("the catalog has no %s: %s", want, cat)
		}
	}
	if m := f.ref(1, "/Metadata"); !strings.Contains(f.objs[m], "<dc:title><rdf:Alt><rdf:li xml:lang=\"x-default\">Internet Fault Report<") {
		t.Errorf("no title in the XMP metadata: %s", f.objs[m])
	}
	root := f.ref(1, "/StructTreeRoot")
	if root == 0 || !strings.Contains(f.objs[root], "/Type /StructTreeRoot") {
		t.Fatalf("no structure tree: %s", cat)
	}
	nums := f.objs[f.ref(root, "/ParentTree")]
	inner := nums[strings.Index(nums, "/Nums [")+7 : strings.LastIndex(nums, "]")]
	for _, m := range reNums.FindAllStringSubmatch(inner, -1) {
		if m[1] != "" {
			pg, _ := strconv.Atoi(m[1])
			tg.parents[pg] = map[int]int{}
			for id, r := range reRef.FindAllStringSubmatch(m[2], -1) {
				tg.parents[pg][id], _ = strconv.Atoi(r[1])
			}
			continue
		}
		k, _ := strconv.Atoi(m[3])
		tg.annots[k], _ = strconv.Atoi(m[4])
	}
	if next := fmt.Sprintf("/ParentTreeNextKey %d", len(f.pages)+len(tg.annots)); !strings.Contains(f.objs[root], next) {
		t.Errorf("the structure tree root should have %s: %s", next, f.objs[root])
	}

	var walk func(obj, parent int)
	walk = func(obj, parent int) {
		d := f.objs[obj]
		m := regexp.MustCompile(`^<< /Type /StructElem /S /(\w+) /P (\d+) 0 R /K \[([^\]]*)\]`).FindStringSubmatch(d)
		if m == nil {
			t.Fatalf("object %d isn't a structure element: %.80s", obj, d)
		}
		e := &structElem{obj: obj, tag: m[1], dict: d}
		e.parent, _ = strconv.Atoi(m[2])
		if e.parent != parent {
			t.Errorf("%s %d: /P %d, but it's a child of %d", e.tag, obj, e.parent, parent)
		}
		tg.elems[obj] = e
		tg.order = append(tg.order, e)
		for _, k := range reKid.FindAllStringSubmatch(m[3], -1) {
			switch {
			case k[1] != "":
				pg, _ := strconv.Atoi(k[1])
				id, _ := strconv.Atoi(k[2])
				e.mcrs = append(e.mcrs, mcKey{f.pageOf(pg), id})
			case k[3] != "":
				a, _ := strconv.Atoi(k[3])
				e.objrs = append(e.objrs, a)
			default:
				c, _ := strconv.Atoi(k[5])
				e.kids = append(e.kids, c)
				walk(c, obj)
			}
		}
	}
	walk(f.ref(root, "/K"), root)

	for i := range f.pages {
		if !strings.Contains(f.objs[f.pages[i]], fmt.Sprintf("/StructParents %d /Tabs /S", i)) {
			t.Errorf("page %d has no /StructParents %d or /Tabs /S: %s", i+1, i, f.objs[f.pages[i]])
		}
		depth, mc := 0, mcKey{-1, -1}
		for _, op := range contentOps(f.content(i)) {
			switch op.op {
			case "BDC", "BMC":
				if depth++; depth > 1 {
					t.Fatalf("page %d: marked content inside marked content", i+1)
				}
				mc = mcKey{-1, -1}
				for j, a := range op.args {
					if a == "/MCID" {
						id, _ := strconv.Atoi(op.args[j+1])
						mc = mcKey{i, id}
						if _, dup := tg.tags[mc]; dup {
							t.Errorf("page %d: MCID %d used twice", i+1, id)
						}
						tg.tags[mc] = strings.TrimPrefix(op.args[0], "/")
					}
				}
				if mc.page < 0 && op.args[0] != "/Artifact" {
					t.Errorf("page %d: marked content %s without an MCID", i+1, op.args[0])
				}
			case "EMC":
				depth--
			case "Tj", "f", "S":
				if depth != 1 {
					t.Fatalf("page %d: %s %q drawn outside marked content and artifacts", i+1, op.op, op.args)
				}
				if op.op == "Tj" && mc.page >= 0 {
					a := op.args[0]
					tg.text[mc] += strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`).Replace(a[1 : len(a)-1])
				}
			}
		}
		if depth != 0 {
			t.Errorf("page %d: marked content left open", i+1)
		}
	}
	return tg
}

// textOf is what an element and everything inside it draws, in order.
func (tg *tagged) textOf(e *structElem) string {
	var parts []string
	for _, k := range e.mcrs {
		parts = append(parts, tg.text[k])
	}
	for _, c := range e.kids {
		parts = append(parts, tg.textOf(tg.elems[c]))
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

// The report is a tagged PDF (#59): every page's content is in the
// structure tree or marked as an artifact, every MCID is in the parent tree,
// and the tree reads in order, with alt text, table headers and links.
func TestPDFTagged(t *testing.T) {
	rep := tocReport(t)
	rep.SpeedTests = []*logstore.SpeedResult{{At: time.Now().Add(-time.Hour).Unix(), Mode: "standard", Provider: "Ookla", Server: "Example (1)", DownMbps: 100, UpMbps: 20,
		ResultURL: "https://www.speedtest.net/result/c/00000000-0000-4000-8000-000000000002"}}
	rep.Diagnostics = []DiagEntry{ // #100
		{ID: 2, When: rep.To - 3600, Steps: []string{"restarted"}, Conditions: []string{"rain"}, Notes: "Replaced the router's power pack on 12 December, which made no difference to the dropouts in the evenings"},
		{ID: 1, When: rep.To - 7200, Lights: "the optical light was red"}}
	if len(rep.Patterns) == 0 {
		t.Fatal("the report should have patterns (#93), so they're tagged too")
	}
	f := readPDF(t, RenderPDF(rep))
	tg := readTags(t, f)

	// Every MCID in the content is an element's, and the parent tree says so.
	owner := map[mcKey]*structElem{}
	for _, e := range tg.order {
		for _, k := range e.mcrs {
			if owner[k] != nil {
				t.Errorf("page %d MCID %d belongs to two elements", k.page+1, k.mcid)
			}
			owner[k] = e
		}
	}
	perPage := map[int]int{}
	for k, tag := range tg.tags {
		perPage[k.page]++
		e := owner[k]
		switch {
		case e == nil:
			t.Errorf("page %d MCID %d isn't in the structure tree", k.page+1, k.mcid)
		case e.tag != tag:
			t.Errorf("page %d MCID %d is marked %s in the page, but its element is %s", k.page+1, k.mcid, tag, e.tag)
		case tg.parents[k.page][k.mcid] != e.obj:
			t.Errorf("page %d MCID %d: the parent tree says %d, not %d", k.page+1, k.mcid, tg.parents[k.page][k.mcid], e.obj)
		}
	}
	for k := range owner {
		if _, ok := tg.tags[k]; !ok {
			t.Errorf("the structure tree has page %d MCID %d, which the page doesn't", k.page+1, k.mcid)
		}
	}
	for i := range f.pages {
		if perPage[i] == 0 || len(tg.parents[i]) != perPage[i] {
			t.Errorf("page %d: %d pieces of marked content, %d in the parent tree", i+1, perPage[i], len(tg.parents[i]))
		}
	}

	// Elements: what they hold.
	var headings []string
	count := map[string]int{}
	for _, e := range tg.order {
		count[e.tag]++
		switch e.tag {
		case "Figure":
			m := regexp.MustCompile(`/Alt (<[0-9A-F]+>)`).FindStringSubmatch(e.dict)
			if m == nil || len(decodeText(t, m[1])) < 10 {
				t.Errorf("a figure without alt text: %s", e.dict)
			}
		case "Table":
			// Headed: its first row all column headers, or every row
			// starting with a row header.
			cols, rows := true, true
			for i, r := range e.kids {
				tr := tg.elems[r]
				if tr.tag != "TR" {
					t.Fatalf("a table holding %s", tr.tag)
				}
				for j, c := range tr.kids {
					th := tg.elems[c]
					isTH := th.tag == "TH" && strings.Contains(th.dict, "/A << /O /Table /Scope /")
					cols = cols && (i > 0 || isTH && strings.Contains(th.dict, "/Scope /Column") && strings.Contains(th.dict, "/ActualText"))
					rows = rows && (j > 0 || isTH && strings.Contains(th.dict, "/Scope /Row"))
				}
			}
			if !cols && !rows {
				t.Errorf("a table without headers: %s", tg.textOf(e))
			}
		case "TR":
			if tg.elems[e.parent].tag != "Table" {
				t.Errorf("a row outside a table")
			}
		case "TOCI":
			// Its link inside a Reference: PDF 2.0 (and veraPDF) won't
			// have a Link straight in a TOCI.
			if len(e.kids) != 1 || tg.elems[e.kids[0]].tag != "Reference" || tg.elems[tg.elems[e.kids[0]].kids[0]].tag != "Link" {
				t.Errorf("a contents entry that isn't a Reference holding a Link: %s", tg.textOf(e))
			}
		case "Link":
			if len(e.objrs) != 1 {
				t.Fatalf("a link element with %d annotations", len(e.objrs))
			}
			a := e.objrs[0]
			m := regexp.MustCompile(`/StructParent (\d+)`).FindStringSubmatch(f.objs[a])
			if m == nil || !strings.Contains(f.objs[a], "/Contents <FEFF") {
				t.Fatalf("a link annotation without /StructParent or /Contents: %s", f.objs[a])
			}
			if k, _ := strconv.Atoi(m[1]); tg.annots[k] != e.obj {
				t.Errorf("annotation %d: the parent tree has %d for key %d, not its Link %d", a, tg.annots[k], k, e.obj)
			}
			if tg.textOf(e) == "" {
				t.Errorf("a link with no text: %s", f.objs[a])
			}
		case "H1", "H2":
			headings = append(headings, e.tag+" "+tg.textOf(e))
		}
	}
	// Every link annotation on every page is one of them.
	links := 0
	for i := range f.pages {
		links += len(f.links(t, i)) + len(f.webLinks(i))
	}
	if links != count["Link"] || links != len(tg.annots) {
		t.Errorf("%d link annotations, %d Link elements, %d in the parent tree", links, count["Link"], len(tg.annots))
	}
	for _, tag := range []string{"Figure", "Table", "TH", "TD", "TOC", "TOCI", "L", "LI", "H3"} {
		if count[tag] == 0 {
			t.Errorf("no %s elements", tag)
		}
	}

	// Reading order: the title, then the sections in order.
	want := []string{"H1 Internet Fault Report", "H2 1 Service details", "H2 2 How it was tested", "H2 3 Normal for this connection vs what was seen", "H2 4 Fault summary",
		fmt.Sprintf("H2 5 Every incident (%d)", len(reportIncidents(rep))), "H2 6 What was measured", "H2 7 Supporting evidence", "H2 8 Appendix"}
	if strings.Join(headings, "|") != strings.Join(want, "|") {
		t.Errorf("headings in reading order:\n%q\nwant\n%q", headings, want)
	}
	doc := tg.order[0]
	if doc.tag != "Document" {
		t.Fatalf("the tree starts with %s", doc.tag)
	}
	var first []string
	for _, c := range doc.kids[:5] {
		first = append(first, tg.elems[c].tag)
	}
	if strings.Join(first, " ") != "H1 P P Div H2" {
		t.Errorf("the first page reads %q; want the title block, the contents, then section 1", first)
	}
}

// Alt text gives the numbers the picture shows, never a cause.
func TestPDFAltText(t *testing.T) {
	base := time.Date(2026, 3, 2, 10, 0, 0, 0, time.Local).Unix()
	rep := &Report{Step: 60, Series: []Point{{T: base}, {T: base + 60}, {T: base + 120}}}
	s := chartSeries{vals: []float64{20, 0, 300}, has: []bool{true, false, true}, name: "IPv4"}
	got := chartAlt(rep, "Latency", "ms", []chartSeries{s}, []float64{0, 30, 0}, 150)
	for _, want := range []string{"Chart: Latency, Mon 2 Mar 10:00 to Mon 2 Mar 10:03, a point every 1 minute",
		"average 160 ms, lowest 20.0 ms, highest 300 ms (Mon 2 Mar 10:02)", "above the threshold line at 150 ms in 1 of 2 points", "during part of 1 point"} {
		if !strings.Contains(got, want) {
			t.Errorf("chartAlt = %q\nwant %q in it", got, want)
		}
	}
	if got := chartAlt(&Report{}, "Jitter", "ms", nil, nil, 0); got != "Chart: Jitter. No data in this period." {
		t.Errorf("chartAlt with no data = %q", got)
	}
	var down [24]float64
	var inc [24]int
	down[3], inc[3], inc[22] = 90, 2, 1
	if got, want := hourAlt(down, inc), "Chart: time down in each hour of the day. 03:00 1m 30s; none in the other hours. Medium or worse incidents that started in each hour: 03:00 2, 22:00 1."; got != want {
		t.Errorf("hourAlt = %q\nwant %q", got, want)
	}
	b := ProbeBase{High: 100, Severe: 300, JitLimit: 10}
	for _, c := range []struct {
		lat, loss, jit float64
		want           string
	}{
		{20, 0, 2, "Green: within normal"},
		{150, 0, 2, "Amber: average latency above the slow limit"},
		{20, 0, 12, "Amber: jitter above its limit"},
		{350, 1, 2, "Red: average latency above the severe limit, 1% loss or more"},
		{20, 6, 2, "Red: 5% loss or more"},
	} {
		if got := baselineMark(c.lat, c.loss, c.jit, b).alt; got != c.want {
			t.Errorf("baselineMark(%v, %v, %v) = %q, want %q", c.lat, c.loss, c.jit, got, c.want)
		}
	}
	for _, s := range []string{got, hourAlt(down, inc)} {
		for _, word := range []string{"likely", "probably", "because", "caused"} {
			if strings.Contains(s, word) {
				t.Errorf("alt text guesses a cause (%q): %s", word, s)
			}
		}
	}
}
