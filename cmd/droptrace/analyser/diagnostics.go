// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The Diagnostics tab (#100): the person's own account of what they tried
// and what was going on (the steps, the weather, what the indicators showed),
// kept as a history in diagnostics.json in the profile's log folder. Only the
// monitor writes it (engine.Monitor.Diagnose); each add, edit and delete is
// also a DIAGNOSTICS line in the raw log, without the entry's text, so the
// evidence shows a change was made and when.
//
// Nothing here is measured, and nothing links an entry to a dropout: the
// report shows an entry beside the incidents it overlaps as "You noted: …".

// DiagFormat is diagnostics.json's own format. From format 2, each entry has
// its layout (diaglayout.go); format 1, without, is read too. A newer one is
// refused.
const DiagFormat = 2

// Limits: what one entry, and the file, may hold.
const (
	DiagMaxEntries = 500
	DiagMaxNotes   = 2000 // notes
	DiagMaxText    = 500  // each other text: an event in their own words, the line test's result, the indicators
	DiagMaxShort   = 200  // other conditions, a step's device or note
	DiagMaxRef     = 100  // the ISP's reference number
)

// DiagChoice is one of a fixed list's choices: its ID and what it says.
type DiagChoice struct{ ID, Label string }

// DiagSteps are the steps an entry of layout 1 could tick, kept to show them.
var DiagSteps = []DiagChoice{
	{"restarted", "Restarted the modem and router"},
	{"other_cable", "Tried another cable"},
	{"wired", "Plugged a computer straight into the router"},
	{"lights", "Checked the lights on the NTD, NTU or modem"},
	{"devices_off", "Turned off the other devices on the network"},
}

// DiagConditions are the conditions an entry can tick.
var DiagConditions = []DiagChoice{
	{"rain", "Rain"},
	{"storm", "Storm"},
	{"wind", "Wind"},
	{"heat", "Heat"},
	{"power_cut", "A power cut"},
	{"works", "Work nearby"},
	{"technician", "A technician's visit"},
}

// DiagAffected are what an entry of layout 1 could say was affected, kept to
// show it.
var DiagAffected = []DiagChoice{
	{"all", "Every device"},
	{"wifi", "Wi-Fi only"},
	{"cabled", "Cabled devices only"},
	{"one", "One device"},
}

// DiagEntry is one entry. Every field but the ID and the times it was added
// and edited is the person's own, and optional.
type DiagEntry struct {
	ID     int   `json:"id"`
	Layout int   `json:"layout,omitempty"` // which fields it has (diaglayout.go); none is layout 1
	When   int64 `json:"when"`             // when it happened (Unix seconds)
	Until  int64 `json:"until,omitempty"`  // the end of a period, if it was one

	By    string      `json:"by,omitempty"`    // who did it: DiagTechnician, or none for the person
	Tried []DiagTried `json:"tried,omitempty"` // the steps tried, or the technician's work: a device and an event each

	// Layout 1 only, until the person upgrades the entry.
	Steps      []string `json:"steps,omitempty"`       // IDs of DiagSteps
	StepsOther string   `json:"steps_other,omitempty"` // other steps, in their words
	Affected   string   `json:"affected,omitempty"`    // an ID of DiagAffected
	Lights     string   `json:"lights,omitempty"`      // what the lights on the NTD, NTU or modem showed

	Conditions      []string `json:"conditions,omitempty"`       // IDs of DiagConditions
	ConditionsOther string   `json:"conditions_other,omitempty"` // other conditions

	ISPReported   bool   `json:"isp_reported,omitempty"`    // reported it to the ISP
	ISPRef        string `json:"isp_ref,omitempty"`         // the ISP's reference or ticket number
	LineTest      bool   `json:"line_test,omitempty"`       // a line test was run (in layout 1, by the ISP)
	LineTestNotes string `json:"line_test_notes,omitempty"` // who ran it and what it found, in their words

	Indicators string `json:"indicators,omitempty"` // what the lights or screens showed
	Notes      string `json:"notes,omitempty"`

	// Show what was measured before and since it (#138, beforesince.go).
	Compare bool `json:"compare,omitempty"`

	Photos []DiagPhoto `json:"photos,omitempty"` // at most DiagMaxPhotos (#106, diagphotos.go)

	Added  int64 `json:"added"`            // when it was saved
	Edited int64 `json:"edited,omitempty"` // when it was last changed
}

// DiagFile is diagnostics.json.
type DiagFile struct {
	Format  int         `json:"format"` // DiagFormat
	Next    int         `json:"next"`   // the next entry's ID: IDs are never used again
	Entries []DiagEntry `json:"entries"`
}

// DiagChange is an add, edit, upgrade or delete, as the front ends and the requests
// folder hand it to the monitor.
type DiagChange struct {
	Op    string     `json:"op"`              // add, edit, upgrade, delete or photo (a photo added to entry ID)
	ID    int        `json:"id,omitempty"`    // edit, upgrade, delete, photo
	Entry *DiagEntry `json:"entry,omitempty"` // add, edit, upgrade: the whole entry as it should be

	// A photo (#106), on an add or a photo change: as it was sent (JPEG or
	// PNG; base64 in JSON), with its caption. One a change: the requests
	// folder takes one photo a file. An edit's entry lists the photos it
	// keeps, and may change their captions, but can't add one.
	Photo   []byte `json:"photo,omitempty"`
	Caption string `json:"caption,omitempty"`
	// PhotoHash is the photo once the monitor has kept it (PreparePhoto,
	// SaveDiagPhoto): never taken from outside.
	PhotoHash string `json:"-"`

	// The entry's When and Until as the form and the command line give
	// them, "YYYY-MM-DD HH:MM" in the logs' time zone: the monitor reads
	// them (ResolveTimes), so they mean the same wherever they were typed.
	WhenAt  string `json:"when_at,omitempty"`
	UntilAt string `json:"until_at,omitempty"`
}

// ResolveTimes sets the entry's When and Until from WhenAt and UntilAt, in
// this process's time zone (the logs').
func (c *DiagChange) ResolveTimes() error {
	if c.WhenAt == "" && c.UntilAt == "" {
		return nil
	}
	if c.Entry == nil {
		return errors.New("a time was given with no entry")
	}
	for _, f := range []struct {
		s   string
		set *int64
		n   string
	}{{c.WhenAt, &c.Entry.When, "When"}, {c.UntilAt, &c.Entry.Until, "Until"}} {
		if f.s == "" {
			continue
		}
		t, err := ParseWhen(f.s, false)
		if err != nil {
			return fmt.Errorf("%s: %v", f.n, err)
		}
		*f.set = t.Unix()
	}
	c.WhenAt, c.UntilAt = "", ""
	return nil
}

// DiagnosticsPath is diagnostics.json in a log folder.
func DiagnosticsPath(logDir string) string { return filepath.Join(logDir, config.DiagnosticsFile) }

// ReadDiagnostics reads diagnostics.json: no file is an empty history. One
// in another format, or one that can't be read, is an error (and is never
// written over).
func ReadDiagnostics(logDir string) (*DiagFile, error) {
	p := DiagnosticsPath(logDir)
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return &DiagFile{Format: DiagFormat, Next: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	var f DiagFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s can't be read: %v", p, err)
	}
	if f.Format < 1 || f.Format > DiagFormat {
		return nil, fmt.Errorf("%s is in format %d, from a newer DropTrace, and this version reads up to format %d: it isn't used", p, f.Format, DiagFormat)
	}
	if err := checkLayouts(&f); err != nil {
		return nil, fmt.Errorf("%s isn't used: %v", p, err)
	}
	if f.Next < 1 {
		f.Next = 1
	}
	for _, e := range f.Entries {
		if e.ID >= f.Next {
			f.Next = e.ID + 1
		}
	}
	SortDiagnostics(f.Entries)
	return &f, nil
}

// LoadDiagnostics is the entries, newest first by when they happened, or
// none when the file can't be used.
func LoadDiagnostics(logDir string) []DiagEntry {
	f, err := ReadDiagnostics(logDir)
	if err != nil {
		return nil
	}
	return f.Entries
}

// SortDiagnostics puts the newest first, by when it happened (then the one
// added last).
func SortDiagnostics(es []DiagEntry) {
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].When != es[j].When {
			return es[i].When > es[j].When
		}
		return es[i].ID > es[j].ID
	})
}

// SaveDiagnostics writes diagnostics.json (the monitor only).
func SaveDiagnostics(logDir string, f *DiagFile) error {
	f.Format = DiagFormat
	SortDiagnostics(f.Entries)
	if f.Entries == nil {
		f.Entries = []DiagEntry{}
	}
	b, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	return platform.WriteNewThenReplace(DiagnosticsPath(logDir), append(b, '\n'), 0o640)
}

// ParseDiagChange reads a change from JSON: unknown fields are refused.
func ParseDiagChange(b []byte) (DiagChange, error) {
	var c DiagChange
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("the entry can't be read: %v", err)
	}
	if d.More() {
		return c, errors.New("the entry can't be read: more follows it")
	}
	return c, nil
}

// ApplyDiagChange makes a change to f at now, checking the entry first. It
// returns the entry's ID.
func ApplyDiagChange(f *DiagFile, c DiagChange, now time.Time) (int, error) {
	find := func(id int) int {
		for i, e := range f.Entries {
			if e.ID == id {
				return i
			}
		}
		return -1
	}
	if err := c.ResolveTimes(); err != nil {
		return 0, err
	}
	var added []DiagPhoto // the photo the change adds, once kept
	if c.Op == "add" || c.Op == "photo" {
		switch {
		case c.PhotoHash != "":
			added = []DiagPhoto{{SHA256: c.PhotoHash, Caption: c.Caption}}
		case len(c.Photo) > 0:
			return 0, errors.New("the photo wasn't kept") // the monitor keeps it first
		case c.Op == "photo":
			return 0, errors.New("there's no photo to add")
		}
	}
	if c.Op != "add" && c.Op != "photo" && (len(c.Photo) > 0 || c.Caption != "") {
		return 0, errors.New("only adding an entry or a photo takes a photo")
	}
	switch c.Op {
	case "add":
		if c.Entry == nil {
			return 0, errors.New("there's no entry to add")
		}
		if len(f.Entries) >= DiagMaxEntries {
			return 0, fmt.Errorf("there are already %d entries, the most kept: delete some first", DiagMaxEntries)
		}
		if len(c.Entry.Photos) > 0 {
			return 0, errors.New("a new entry's photo is added with it, one at a time")
		}
		in := *c.Entry
		in.Photos = added
		e, err := CleanDiagEntry(in, now)
		if err != nil {
			return 0, err
		}
		if f.Next < 1 {
			f.Next = 1
		}
		e.ID, e.Added, e.Edited = f.Next, now.Unix(), 0
		f.Next++
		f.Entries = append(f.Entries, e)
		SortDiagnostics(f.Entries)
		return e.ID, nil
	case "edit", "upgrade":
		// An upgrade is an edit that also brings an old entry into the
		// current layout, as the person checked it.
		i := find(c.ID)
		if i < 0 {
			return 0, fmt.Errorf("there's no entry %d", c.ID)
		}
		if c.Entry == nil {
			return 0, errors.New("there's no entry to save")
		}
		if old := f.Entries[i].Old(); old && c.Op == "edit" {
			return 0, errDiagOld
		} else if !old && c.Op == "upgrade" {
			return 0, fmt.Errorf("entry %d is already in the current layout", c.ID)
		}
		e, err := CleanDiagEntry(*c.Entry, now)
		if err != nil {
			return 0, err
		}
		for _, p := range e.Photos {
			if photoIndex(f.Entries[i].Photos, p.SHA256) < 0 {
				return 0, fmt.Errorf("photo %.12s… isn't on entry %d: add a photo on its own", p.SHA256, c.ID)
			}
		}
		e.ID, e.Added, e.Edited = c.ID, f.Entries[i].Added, now.Unix()
		f.Entries[i] = e
		SortDiagnostics(f.Entries)
		return e.ID, nil
	case "photo":
		i := find(c.ID)
		if i < 0 {
			return 0, fmt.Errorf("there's no entry %d", c.ID)
		}
		if c.Entry != nil {
			return 0, errors.New("adding a photo takes no entry")
		}
		e := f.Entries[i]
		if photoIndex(e.Photos, c.PhotoHash) >= 0 {
			return 0, fmt.Errorf("that photo is already on entry %d", c.ID)
		}
		if len(e.Photos) >= DiagMaxPhotos {
			return 0, fmt.Errorf("entry %d already has %d photos, the most an entry takes", c.ID, DiagMaxPhotos)
		}
		// The rest stays as it is, in whatever layout.
		var err error
		if added[0].Caption, err = CleanCaption(added[0].Caption); err != nil {
			return 0, err
		}
		if !ValidPhotoHash(added[0].SHA256) {
			return 0, errors.New("a photo has no SHA-256")
		}
		e.Photos = append(append([]DiagPhoto(nil), e.Photos...), added...)
		e.Edited = now.Unix()
		f.Entries[i] = e
		return e.ID, nil
	case "delete":
		i := find(c.ID)
		if i < 0 {
			return 0, fmt.Errorf("there's no entry %d", c.ID)
		}
		if c.Entry != nil {
			return 0, errors.New("a delete takes no entry")
		}
		f.Entries = append(f.Entries[:i], f.Entries[i+1:]...)
		return c.ID, nil
	}
	return 0, errors.New("the change is not add, edit, upgrade, delete or photo")
}

// diagFuture is how far ahead of the clock an entry may be (clocks differ a
// little between a phone and the monitor).
const diagFuture = 10 * time.Minute

// diagEarliest is the earliest an entry may be.
var diagEarliest = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

// CleanDiagEntry checks an entry and tidies it: every choice from its fixed
// list, every text within its length with control characters taken out (a
// line break is kept in the notes), the times in order and not in the
// future. When 0 is now. The ID and the times it was added and edited are
// the monitor's, so they're cleared. Only the current layout is taken.
func CleanDiagEntry(e DiagEntry, now time.Time) (DiagEntry, error) {
	switch {
	case e.Layout != 0 && e.Layout != DiagLayout:
		return e, fmt.Errorf("the entry is in layout %d, and this version saves layout %d", e.Layout, DiagLayout)
	case e.hasLayout1():
		return e, errDiagOld
	}
	e.Layout = DiagLayout
	e.ID, e.Added, e.Edited = 0, 0, 0
	if e.When == 0 {
		e.When = now.Unix()
	}
	latest := now.Add(diagFuture).Unix()
	switch {
	case e.When < diagEarliest:
		return e, errors.New("the date is too early")
	case e.When > latest:
		return e, errors.New("the date is in the future")
	case e.Until != 0 && e.Until < e.When:
		return e, errors.New("the end is before the start")
	case e.Until > latest:
		return e, errors.New("the end is in the future")
	case e.Until == e.When:
		e.Until = 0
	}
	var err error
	pick := func(field string, ids []string, list []DiagChoice) []string {
		var out []string
		for _, id := range ids {
			ok := false
			for _, c := range list {
				ok = ok || c.ID == id
			}
			if !ok && err == nil {
				err = fmt.Errorf("%s has an unknown choice %q", field, id)
			}
			dup := false
			for _, o := range out {
				dup = dup || o == id
			}
			if ok && !dup {
				out = append(out, id)
			}
		}
		// In the list's order, whatever order they came in.
		sort.SliceStable(out, func(i, j int) bool { return diagIndex(list, out[i]) < diagIndex(list, out[j]) })
		return out
	}
	text := func(field, s string, max int, lines bool) string {
		s = cleanDiagText(s, lines)
		if utf8.RuneCountInString(s) > max && err == nil {
			err = fmt.Errorf("%s is longer than %d characters", field, max)
		}
		return s
	}
	if e.Tried, err = cleanTried(e.Tried); err != nil {
		return e, err
	}
	if diagIndex(DiagBy, e.By) < 0 && e.By != "" {
		return e, fmt.Errorf("who did it has an unknown choice %q", e.By)
	}
	if e.By != DiagTechnician {
		e.By = ""
	}
	e.Conditions = pick("Conditions", e.Conditions, DiagConditions)
	e.ConditionsOther = text("Other conditions", e.ConditionsOther, DiagMaxShort, false)
	e.ISPRef = text("The ISP's reference", e.ISPRef, DiagMaxRef, false)
	e.LineTestNotes = text("The line test's result", e.LineTestNotes, DiagMaxText, false)
	e.Indicators = text("Indicator status", e.Indicators, DiagMaxText, false)
	e.Notes = text("Notes", e.Notes, DiagMaxNotes, true)
	var photos []DiagPhoto
	for _, p := range e.Photos {
		var cerr error
		if p.Caption, cerr = CleanCaption(p.Caption); cerr != nil && err == nil {
			err = cerr
		}
		switch {
		case !ValidPhotoHash(p.SHA256):
			if err == nil {
				err = errors.New("a photo has no SHA-256")
			}
		case photoIndex(photos, p.SHA256) < 0:
			photos = append(photos, p)
		}
	}
	e.Photos = photos
	if len(photos) > DiagMaxPhotos && err == nil {
		err = fmt.Errorf("an entry takes %d photos at most", DiagMaxPhotos)
	}
	if err != nil {
		return e, err
	}
	if e.ISPRef != "" {
		e.ISPReported = true
	}
	if e.LineTestNotes != "" {
		e.LineTest = true
	}
	if e.Empty() {
		return e, errors.New("the entry is empty: fill in at least one thing besides the date, or add a photo")
	}
	return e, nil
}

// CleanCaption tidies a photo's caption and checks its length.
func CleanCaption(s string) (string, error) {
	s = cleanDiagText(s, false)
	if utf8.RuneCountInString(s) > DiagMaxCaption {
		return s, fmt.Errorf("a photo's caption is longer than %d characters", DiagMaxCaption)
	}
	return s, nil
}

// Empty says nothing but the date is filled in (a tick to compare what was
// measured either side says nothing by itself).
func (e DiagEntry) Empty() bool {
	return len(e.Tried) == 0 && !e.hasLayout1() && len(e.Conditions) == 0 && e.ConditionsOther == "" &&
		!e.ISPReported && e.ISPRef == "" && !e.LineTest && e.LineTestNotes == "" &&
		e.Indicators == "" && e.Notes == "" && len(e.Photos) == 0
}

func photoIndex(ps []DiagPhoto, hash string) int {
	for i, p := range ps {
		if p.SHA256 == hash {
			return i
		}
	}
	return -1
}

// PhotoHashes are the entry's photos' hashes, in order.
func (e DiagEntry) PhotoHashes() []string {
	var out []string
	for _, p := range e.Photos {
		out = append(out, p.SHA256)
	}
	return out
}

func diagIndex(list []DiagChoice, id string) int {
	for i, c := range list {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// DiagLabel is a choice's label, or the ID itself if it isn't in the list.
func DiagLabel(list []DiagChoice, id string) string {
	if i := diagIndex(list, id); i >= 0 {
		return list[i].Label
	}
	return id
}

// cleanDiagText takes out control characters (and line breaks, unless lines
// is true, when \r\n becomes \n and at most two in a row are kept) and
// trims the ends.
func cleanDiagText(s string, lines bool) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	nl := 0
	for _, r := range s {
		switch {
		case r == '\n' && lines:
			nl++
			if nl <= 2 {
				b.WriteRune(r)
			}
			continue
		case r == '\n' || r == '\r' || r == '\t':
			r = ' '
		case unicode.IsControl(r) || r == ' ' || r == ' ' || unicode.Is(unicode.Cf, r) && r != '‍':
			continue
		}
		nl = 0
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if lines {
		ls := strings.Split(out, "\n")
		for i := range ls {
			ls[i] = strings.TrimSpace(ls[i])
		}
		out = strings.Join(ls, "\n")
	}
	return out
}

// ---- how an entry reads ----

// DiagParts are an entry's filled-in parts as label and text, in order:
// what the report, the summary and the CLI show. Notes keep their line
// breaks. An old entry is shown in its own layout's words.
func (e DiagEntry) DiagParts() [][2]string {
	var out [][2]string
	add := func(k, v string) {
		if v != "" {
			out = append(out, [2]string{k, v})
		}
	}
	var steps []string
	for _, r := range e.Tried {
		steps = append(steps, r.Text())
	}
	for _, s := range e.Steps {
		steps = append(steps, DiagLabel(DiagSteps, s))
	}
	if e.StepsOther != "" {
		steps = append(steps, e.StepsOther)
	}
	switch {
	case e.By != DiagTechnician:
		add("Steps tried", strings.Join(steps, "; "))
	case len(steps) > 0:
		add(diagWorkBy, strings.Join(steps, "; "))
	default:
		add("Done by", DiagLabel(DiagBy, e.By))
	}
	var cond []string
	for _, c := range e.Conditions {
		cond = append(cond, DiagLabel(DiagConditions, c))
	}
	if e.ConditionsOther != "" {
		cond = append(cond, e.ConditionsOther)
	}
	add("Conditions", strings.Join(cond, "; "))
	if e.Affected != "" {
		add("What was affected", DiagLabel(DiagAffected, e.Affected))
	}
	// Layout 1 said the ISP ran the line test: its entries still do.
	heading, test := "Support and tests", "A line test was run"
	if e.Layout < 2 {
		heading, test = "The ISP", "The ISP ran a line test"
	} else if e.LineTestNotes != "" {
		test = "Line test"
	}
	var isp []string
	if e.ISPReported {
		s := "Reported it to the ISP"
		if e.ISPRef != "" {
			s += " (reference " + e.ISPRef + ")"
		}
		isp = append(isp, s)
	}
	if e.LineTest {
		s := test
		if e.LineTestNotes != "" {
			s += ": " + e.LineTestNotes
		}
		isp = append(isp, s)
	}
	add(heading, strings.Join(isp, "; "))
	add("What the lights showed", e.Lights)
	add("Indicator status", e.Indicators)
	add("Notes", e.Notes)
	return out
}

// Summary is the entry in one line: its parts' texts, joined. With no
// headings, a technician's work has to say so itself.
func (e DiagEntry) Summary() string {
	var out []string
	for _, p := range e.DiagParts() {
		s := strings.ReplaceAll(p[1], "\n", " ")
		if p[0] == diagWorkBy || p[0] == "Done by" {
			s = p[0] + ": " + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// WhenText is when it happened, in the logs' time zone: "Mon 14 Dec 2026
// 14:05", or a period "… to 16:30" (the date again when it's another day).
func (e DiagEntry) WhenText(layout string) string {
	w := time.Unix(e.When, 0)
	s := w.Format(layout)
	if e.Until != 0 {
		u := time.Unix(e.Until, 0)
		if u.Format("2006-01-02") == w.Format("2006-01-02") {
			s += " to " + u.Format("15:04")
		} else {
			s += " to " + u.Format(layout)
		}
	}
	return s
}

// Overlaps says the entry falls within from–to: a moment inside it, or a
// period that overlaps it.
func (e DiagEntry) Overlaps(from, to int64) bool {
	end := e.Until
	if end == 0 {
		end = e.When
	}
	return e.When <= to && end >= from
}

// DiagHeading and DiagNote head the entries in the reports: what the person
// says, not what was measured.
const (
	DiagHeading = "Your diagnostics"
	DiagNote    = "As the customer recorded them in DropTrace's Diagnostics tab. DropTrace didn't measure these, and doesn't say they caused anything."
	// DiagNoted starts an entry shown beside an incident.
	DiagNoted = "You noted"
)

// diagEarlierMax is how many earlier entries the PDF and summary.txt list
// (all of them are in diagnostics.json in the evidence pack).
const diagEarlierMax = 30

// DiagForReport is the entries a report shows: those from before its end,
// newest first.
func DiagForReport(es []DiagEntry, to int64) []DiagEntry {
	var out []DiagEntry
	for _, e := range es {
		if e.When <= to {
			out = append(out, e)
		}
	}
	return out
}

// DiagBeside is the entries that overlap from–to, oldest first, each as
// "You noted (14:05): rain; …".
func DiagBeside(es []DiagEntry, from, to int64) []string {
	var out []string
	for i := len(es) - 1; i >= 0; i-- {
		if e := es[i]; e.Overlaps(from, to) {
			out = append(out, fmt.Sprintf("%s (%s): %s", DiagNoted, e.WhenText("2 Jan 15:04"), e.Summary()))
		}
	}
	return out
}
