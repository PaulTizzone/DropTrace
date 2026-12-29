// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// pdfFile is just enough of a PDF reader to check what RenderPDF writes:
// its objects by number, found through the xref table.
type pdfFile struct {
	objs  map[int]string
	pages []int // page objects, in order
}

var (
	reRef     = regexp.MustCompile(`(\d+) 0 R`)
	reDest    = regexp.MustCompile(`/Dest \[(\d+) 0 R /XYZ 0 ([\d.]+) null\]`)
	reText    = regexp.MustCompile(`BT /(F\d) ([\d.]+) Tf ([\d.]+) ([\d.]+) Td \(((?:\\.|[^\\)])*)\) Tj ET`)
	reRect    = regexp.MustCompile(`/Rect \[([\d.]+) ([\d.]+) ([\d.]+) ([\d.]+)\]`)
	reNameKey = regexp.MustCompile(`\(([^)]*)\) \[(\d+) 0 R /XYZ 0 ([\d.]+) null\]`)
)

func readPDF(t *testing.T, b []byte) *pdfFile {
	t.Helper()
	m := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no startxref")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	var n int
	if _, err := fmt.Sscanf(string(b[xref:]), "xref\n0 %d\n", &n); err != nil {
		t.Fatalf("no xref table at %d: %v", xref, err)
	}
	lines := strings.Split(string(b[xref:]), "\n")[3 : 3+n-1]
	f := &pdfFile{objs: map[int]string{}}
	for i, l := range lines {
		off, err := strconv.Atoi(l[:10])
		if err != nil {
			t.Fatalf("xref line %q", l)
		}
		head := fmt.Sprintf("%d 0 obj\n", i+1)
		if !bytes.HasPrefix(b[off:], []byte(head)) {
			t.Fatalf("xref points object %d at %d, which holds %.20q", i+1, off, b[off:])
		}
		body := b[off+len(head):]
		f.objs[i+1] = string(body[:bytes.Index(body, []byte("\nendobj\n"))])
	}
	for _, r := range reRef.FindAllStringSubmatch(regexp.MustCompile(`/Kids \[([^\]]*)\]`).FindStringSubmatch(f.objs[2])[1], -1) {
		k, _ := strconv.Atoi(r[1])
		f.pages = append(f.pages, k)
	}
	return f
}

func (f *pdfFile) pageOf(obj int) int {
	for i, p := range f.pages {
		if p == obj {
			return i
		}
	}
	return -1
}

// ref is the object a key in obj's dictionary points at, or 0.
func (f *pdfFile) ref(obj int, key string) int {
	m := regexp.MustCompile(regexp.QuoteMeta(key) + ` (\d+) 0 R`).FindStringSubmatch(f.objs[obj])
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// content is page i's content stream.
func (f *pdfFile) content(i int) string {
	c := f.objs[f.ref(f.pages[i], "/Contents")]
	return c[strings.Index(c, "stream\n")+7:]
}

type pdfLinkAt struct {
	page           int // the destination's
	top            float64
	x1, y1, x2, y2 float64
}

// links are page i's link annotations, each checked to go to a page.
func (f *pdfFile) links(t *testing.T, i int) []pdfLinkAt {
	t.Helper()
	var out []pdfLinkAt
	for _, a := range reRef.FindAllStringSubmatch(regexp.MustCompile(`/Annots \[([^\]]*)\]`).FindStringSubmatch(f.objs[f.pages[i]] + "/Annots []")[1], -1) {
		n, _ := strconv.Atoi(a[1])
		o := f.objs[n]
		if strings.Contains(o, "/S /URI") {
			continue // webLinks
		}
		d, r := reDest.FindStringSubmatch(o), reRect.FindStringSubmatch(o)
		if !strings.Contains(o, "/Type /Annot /Subtype /Link") || d == nil || r == nil {
			t.Fatalf("page %d: a link that isn't one: %s", i+1, o)
		}
		var l pdfLinkAt
		pg, _ := strconv.Atoi(d[1])
		l.page = f.pageOf(pg)
		if l.page < 0 {
			t.Errorf("page %d: a link to object %d, which isn't a page", i+1, pg)
		}
		l.top, _ = strconv.ParseFloat(d[2], 64)
		fmt.Sscan(r[1]+" "+r[2]+" "+r[3]+" "+r[4], &l.x1, &l.y1, &l.x2, &l.y2)
		out = append(out, l)
	}
	return out
}

type webLinkAt struct {
	uri            string
	x1, y1, x2, y2 float64
}

// webLinks are page i's links to web addresses.
func (f *pdfFile) webLinks(i int) []webLinkAt {
	var out []webLinkAt
	for _, a := range reRef.FindAllStringSubmatch(regexp.MustCompile(`/Annots \[([^\]]*)\]`).FindStringSubmatch(f.objs[f.pages[i]] + "/Annots []")[1], -1) {
		n, _ := strconv.Atoi(a[1])
		o := f.objs[n]
		u, r := regexp.MustCompile(`/A << /S /URI /URI \(([^)]*)\) >>`).FindStringSubmatch(o), reRect.FindStringSubmatch(o)
		if u == nil || r == nil {
			continue
		}
		l := webLinkAt{uri: u[1]}
		fmt.Sscan(r[1]+" "+r[2]+" "+r[3]+" "+r[4], &l.x1, &l.y1, &l.x2, &l.y2)
		out = append(out, l)
	}
	return out
}

type outlineItem struct {
	title string
	depth int
	page  int
	top   float64
}

func decodeTitle(t *testing.T, s string) string {
	t.Helper()
	m := regexp.MustCompile(`/Title <FEFF([0-9A-F]*)>`).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("a bookmark's title isn't UTF-16 with a BOM: %s", s)
	}
	raw, _ := hex.DecodeString(m[1])
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = uint16(raw[2*i])<<8 | uint16(raw[2*i+1])
	}
	return string(utf16.Decode(u))
}

// outline walks the bookmarks in order, checking each one's links back.
func (f *pdfFile) outline(t *testing.T) []outlineItem {
	t.Helper()
	root := f.ref(1, "/Outlines")
	if root == 0 || !strings.Contains(f.objs[1], "/PageMode /UseOutlines") {
		t.Fatalf("the catalog has no bookmarks, or doesn't open on them: %s", f.objs[1])
	}
	var items []outlineItem
	var walk func(parent, depth int) int
	walk = func(parent, depth int) int {
		count, prev := 0, 0
		for it := f.ref(parent, "/First"); it != 0; it = f.ref(it, "/Next") {
			o := f.objs[it]
			if f.ref(it, "/Parent") != parent || f.ref(it, "/Prev") != prev {
				t.Errorf("bookmark %d: wrong /Parent or /Prev: %s", it, o)
			}
			d := reDest.FindStringSubmatch(o)
			if d == nil {
				t.Fatalf("bookmark %d has no destination: %s", it, o)
			}
			pg, _ := strconv.Atoi(d[1])
			top, _ := strconv.ParseFloat(d[2], 64)
			items = append(items, outlineItem{decodeTitle(t, o), depth, f.pageOf(pg), top})
			kids := walk(it, depth+1)
			if kids > 0 && !strings.Contains(o, fmt.Sprintf("/Count %d", kids)) {
				t.Errorf("bookmark %q should be open on its %d subheadings: %s", items[len(items)-1].title, kids, o)
			}
			count += 1 + kids
			prev = it
		}
		if prev != 0 && f.ref(parent, "/Last") != prev {
			t.Errorf("object %d's /Last isn't its last bookmark", parent)
		}
		return count
	}
	total := walk(root, 0)
	if !strings.Contains(f.objs[root], fmt.Sprintf("/Count %d", total)) {
		t.Errorf("the bookmarks' root should count all %d: %s", total, f.objs[root])
	}
	return items
}

type drawnText struct {
	font       string
	size, x, y float64
	text       string
}

func (f *pdfFile) texts(page int) []drawnText {
	var out []drawnText
	for _, m := range reText.FindAllStringSubmatch(f.content(page), -1) {
		size, _ := strconv.ParseFloat(m[2], 64)
		x, _ := strconv.ParseFloat(m[3], 64)
		y, _ := strconv.ParseFloat(m[4], 64)
		s := strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`).Replace(m[5])
		out = append(out, drawnText{m[1], size, x, y, s})
	}
	return out
}

// tocReport is a report of a few hours with dropouts and enough rows to run
// over several pages.
func tocReport(t *testing.T) *Report {
	t.Helper()
	t.Setenv("DT_LOG_DIR", t.TempDir())
	cfg, _, _ := config.LoadConfig("")
	cfg.Service.ISP = "Fibre Café (NBN)"
	now := time.Now()
	for i := 0; i < 4; i++ {
		writeDropout(t, cfg, now.Add(-time.Duration(i)*20*time.Minute))
	}
	rep := BuildReport(cfg, &logstore.Store{Dir: cfg.LogDir}, now.Add(-2*time.Hour), now.Add(time.Minute), nil)
	for i := 0; i < 120; i++ { // a long "What was measured" pushes the later sections down
		rep.Facts = append(rep.Facts, Fact{Start: now.Add(-time.Duration(i) * time.Minute).Unix(), Lasted: "5s", What: "Internet dropout", Measured: "no internet target answered"})
	}
	return rep
}

// The PDF opens on its bookmarks: every section in order, with their
// subheadings inside, each going to its heading on the right page (#56).
func TestPDFBookmarks(t *testing.T) {
	rep := tocReport(t)
	f := readPDF(t, RenderPDF(rep))
	if len(f.pages) < 4 {
		t.Fatalf("only %d pages: the test wants the sections spread out", len(f.pages))
	}
	items := f.outline(t)
	var sections []string
	for _, it := range items {
		if it.depth == 0 {
			sections = append(sections, it.title)
		}
	}
	want := []string{"1 Service details", "2 How it was tested", "3 Normal for this connection vs what was seen", "4 Fault summary",
		fmt.Sprintf("5 Every incident (%d)", len(reportIncidents(rep))), "6 What was measured", "7 Supporting evidence", "8 Appendix"}
	if strings.Join(sections, "|") != strings.Join(want, "|") {
		t.Errorf("sections:\n%q\nwant\n%q", sections, want)
	}
	lastPage := 0
	for _, it := range items {
		if it.depth > 1 || it.page < lastPage {
			t.Errorf("%q: depth %d, page %d after page %d", it.title, it.depth, it.page+1, lastPage+1)
		}
		lastPage = it.page
		if it.depth == 1 && items[0].title == it.title {
			t.Errorf("a subheading came first")
		}
		// The destination's top is just above a heading drawn on that page.
		size := map[int]float64{0: 13, 1: 9.5}[it.depth]
		found := false
		for _, d := range f.texts(it.page) {
			if d.font == "F2" && d.size == size && it.top-d.y > 0 && it.top-d.y < 30 {
				found = true
				if it.depth == 0 && strings.Join(strings.Fields(d.text), " ") != it.title {
					t.Errorf("bookmark %q goes to the heading %q", it.title, d.text)
				}
			}
		}
		if !found {
			t.Errorf("bookmark %q (page %d, top %.1f) isn't at a heading", it.title, it.page+1, it.top)
		}
	}
	subs := map[string]bool{}
	for _, it := range items {
		subs[it.title] = it.depth == 1
	}
	for _, s := range []string{"Incidents by severity", "Where the pings stopped", "Over time", "Network changes and outages", "Speed tests", "Each target, your router and the route hops"} {
		if !subs[s] {
			t.Errorf("no subheading bookmark %q", s)
		}
	}
}

// Page 1's contents: a line for every bookmark, in order, each linking to the
// same place and showing the page it's on; and the named destinations.
func TestPDFContents(t *testing.T) {
	rep := tocReport(t)
	f := readPDF(t, RenderPDF(rep))
	items := f.outline(t)
	var lines []pdfLinkAt // the contents' lines: a line high (the fault summary's boxes may be on page 1 too)
	for _, l := range f.links(t, 0) {
		if l.y2-l.y1 < 20 {
			lines = append(lines, l)
		}
	}
	if len(lines) != len(items) {
		t.Fatalf("the contents has %d lines for %d headings", len(lines), len(items))
	}
	texts := f.texts(0)
	for i, l := range lines {
		if l.page != items[i].page || l.top != items[i].top {
			t.Errorf("contents line %d goes to page %d at %.1f; its bookmark %q to page %d at %.1f", i, l.page+1, l.top, items[i].title, items[i].page+1, items[i].top)
		}
		var line []string
		for _, tx := range texts {
			if tx.x >= l.x1 && tx.x <= l.x2 && tx.y >= l.y1 && tx.y <= l.y2 {
				line = append(line, tx.text)
			}
		}
		if len(line) != 2 || strings.Join(strings.Fields(line[0]), " ") != items[i].title || line[1] != strconv.Itoa(items[i].page+1) {
			t.Errorf("contents line %d shows %q; want %q and page %d", i, line, items[i].title, items[i].page+1)
		}
	}
	// Named destinations, sorted as a name tree must be, each on a page.
	names := reNameKey.FindAllStringSubmatch(f.objs[1], -1)
	var keys []string
	for _, m := range names {
		keys = append(keys, m[1])
		if pg, _ := strconv.Atoi(m[2]); f.pageOf(pg) < 0 {
			t.Errorf("destination %q isn't on a page", m[1])
		}
	}
	if !sort.StringsAreSorted(keys) || len(keys) != len(items) {
		t.Errorf("named destinations %q: not sorted, or not one per heading (%d)", keys, len(items))
	}
	for _, k := range []string{"service-details", "fault-summary", "what-was-measured", "incidents", "appendix", "speed-tests"} {
		if !regexp.MustCompile(`\(` + k + `\) `).MatchString(f.objs[1]) {
			t.Errorf("no named destination %q", k)
		}
	}
}

// Every link in the report goes to a page of it; the fault summary's counts
// go to their lists.
func TestPDFLinks(t *testing.T) {
	rep := tocReport(t)
	f := readPDF(t, RenderPDF(rep))
	items := f.outline(t)
	at := map[string]outlineItem{}
	for _, it := range items {
		at[it.title] = it
	}
	inc, measured := at[fmt.Sprintf("5 Every incident (%d)", len(reportIncidents(rep)))], at["6 What was measured"]
	var toIncidents, toMeasured bool
	for i := range f.pages {
		for _, l := range f.links(t, i) {
			if l.y2-l.y1 < 50 {
				continue // a contents line
			}
			toIncidents = toIncidents || l.page == inc.page && l.top == inc.top
			toMeasured = toMeasured || l.page == measured.page && l.top == measured.top
		}
	}
	if !toIncidents || !toMeasured {
		t.Errorf("the fault summary's counts should link to the incidents (%v) and what was measured (%v)", toIncidents, toMeasured)
	}
}

// A heading is never left at the foot of a page: the start of its table or
// chart is under it, wherever the page ends (#130, #133).
func TestPDFHeadingsKept(t *testing.T) {
	rep := tocReport(t)
	rep.Unit = UnitDay // a period with a Time of day chart
	under := map[string]*regexp.Regexp{
		"5 Every incident": regexp.MustCompile(`^\d{4}-\d\d-\d\d`), // the first row
		"Time of day":      regexp.MustCompile(`^06:00$`),
		"Time down by":     regexp.MustCompile(`^Red bars: time down in each day`),
		"Over time":        regexp.MustCompile(`^Latency \(average`),
	}
	any := regexp.MustCompile(`.`)
	for n := range 70 { // each entry moves what follows down a little
		rep.Diagnostics = append(rep.Diagnostics, DiagEntry{ID: n + 1, When: rep.From, Notes: "Checked"})
		f := readPDF(t, RenderPDF(rep))
		seen := 0
		for _, it := range f.outline(t) {
			want := any
			for title, re := range under {
				if strings.HasPrefix(it.title, title) {
					want, seen = re, seen+1
				}
			}
			found := false
			for _, tx := range f.texts(it.page) {
				found = found || tx.y < it.top-20 && tx.y > margin && want.MatchString(tx.text)
			}
			if !found {
				t.Errorf("with %d entries, %q is at the foot of page %d", n+1, it.title, it.page+1)
			}
		}
		if seen != len(under) {
			t.Fatalf("%d of the %d headings are in the report", seen, len(under))
		}
	}
}

// Bookmark titles are UTF-16 with a byte order mark, so any heading shows.
func TestPDFText(t *testing.T) {
	if got, want := pdfText("Café → ✓"), "<FEFF00430061006600E90020219200202713>"; got != want {
		t.Errorf("pdfText = %s, want %s", got, want)
	}
	if got := slug("6  Every incident (3)"); got != "6-every-incident-3" {
		t.Errorf("slug = %q", got)
	}
}

// Speed tests: jitter and loss where the provider measured them, a note for
// each kind of test, and Ookla's result pages as links (#54).
func TestPDFSpeedTests(t *testing.T) {
	rep := tocReport(t)
	at := time.Now().Add(-time.Hour).Unix()
	loss := 0.0
	const url = "https://www.speedtest.net/result/c/00000000-0000-4000-8000-000000000001"
	rep.SpeedTests = []*logstore.SpeedResult{
		{At: at, Mode: "full", Provider: "Cloudflare", Server: "SYD", DownMbps: 95, UpMbps: 20, IdleMs: 12, DownLoadMs: 30, UpLoadMs: 25},
		{At: at + 600, Mode: "standard", Provider: "Ookla", Server: "Example Hosting, Sydney (12345)", DownMbps: 805.5, UpMbps: 61.4, IdleMs: 12, DownLoadMs: 13.1, UpLoadMs: 7.8, JitterMs: 1.3, LossPct: &loss, ResultURL: url},
	}
	f := readPDF(t, RenderPDF(rep))
	var all strings.Builder
	found := false
	for i := range f.pages {
		texts := f.texts(i)
		for _, tx := range texts {
			all.WriteString(tx.text + "\n")
		}
		for _, l := range f.webLinks(i) {
			if l.uri != url {
				t.Errorf("page %d: a link to %q", i+1, l.uri)
				continue
			}
			for _, tx := range texts {
				if tx.text == url && tx.x == l.x1 && tx.y > l.y1 && tx.y < l.y2 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Errorf("Ookla's result page isn't drawn as a link")
	}
	text := strings.Join(strings.Fields(all.String()), " ")
	for _, want := range []string{"12 ms / 13 ms, jitter 1.3 ms, loss 0%", "The Cloudflare tests are DropTrace's own", "The Ookla tests ran in Ookla's Speedtest CLI", "Ookla's result pages"} {
		if !strings.Contains(text, want) {
			t.Errorf("the PDF doesn't say %q", want)
		}
	}
	if strings.Contains(text, "12 ms / 30 ms, jitter") {
		t.Errorf("a jitter for the Cloudflare test, which doesn't measure one")
	}
	if got := speedNote(rep.SpeedTests[:1]); strings.Contains(got, "Ookla") {
		t.Errorf("speedNote for Cloudflare alone: %q", got)
	}
}
