// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"os"
	"strings"
	"testing"
	"time"
)

// #100: every field is checked against its list or its length, and control
// characters are taken out.
func TestCleanDiagEntry(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.Local)
	ok := func(e DiagEntry) DiagEntry {
		t.Helper()
		out, err := CleanDiagEntry(e, now)
		if err != nil {
			t.Fatalf("%+v: %v", e, err)
		}
		return out
	}
	bad := func(e DiagEntry, want string) {
		t.Helper()
		if _, err := CleanDiagEntry(e, now); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", e, err, want)
		}
	}
	e := ok(DiagEntry{ID: 9, Added: 5, Steps: []string{"wired", "restarted", "wired"}, Notes: " a\x00b\x1b[31m \r\n\r\n\r\n\r\nc\u202e "})
	if e.ID != 0 || e.Added != 0 || e.When != now.Unix() {
		t.Errorf("the ID, added and when: %+v", e)
	}
	if strings.Join(e.Steps, ",") != "restarted,wired" {
		t.Errorf("steps: %v", e.Steps)
	}
	if e.Notes != "ab[31m\n\nc" {
		t.Errorf("notes: %q", e.Notes)
	}
	if e := ok(DiagEntry{Lights: "red\nlight\tflashing"}); e.Lights != "red light flashing" {
		t.Errorf("one-line text: %q", e.Lights)
	}
	if e := ok(DiagEntry{ISPRef: "ABC-123"}); !e.ISPReported {
		t.Error("a reference means it was reported")
	}
	if e := ok(DiagEntry{LineTestNotes: "passed"}); !e.LineTest {
		t.Error("a line test's result means one ran")
	}
	if e := ok(DiagEntry{Notes: "x", When: now.Add(-time.Hour).Unix(), Until: now.Add(-time.Hour).Unix()}); e.Until != 0 {
		t.Error("an Until equal to When is no period")
	}
	bad(DiagEntry{}, "empty")
	bad(DiagEntry{When: now.Add(-time.Hour).Unix()}, "empty")
	bad(DiagEntry{Steps: []string{"hacked"}}, "unknown choice")
	bad(DiagEntry{Conditions: []string{"rain", "meteor"}}, "unknown choice")
	bad(DiagEntry{Affected: "everyone"}, "unknown choice")
	bad(DiagEntry{Notes: strings.Repeat("n", DiagMaxNotes+1)}, "longer than")
	bad(DiagEntry{ISPRef: strings.Repeat("r", DiagMaxRef+1)}, "longer than")
	bad(DiagEntry{Notes: "x", When: now.Add(time.Hour).Unix()}, "future")
	bad(DiagEntry{Notes: "x", When: now.Add(-time.Hour).Unix(), Until: now.Add(time.Hour).Unix()}, "future")
	bad(DiagEntry{Notes: "x", When: now.Add(-time.Hour).Unix(), Until: now.Add(-2 * time.Hour).Unix()}, "before the start")
	bad(DiagEntry{Notes: "x", When: 100}, "too early")
	// A long note counts characters, not bytes.
	ok(DiagEntry{Notes: strings.Repeat("é", DiagMaxNotes)})
}

func TestParseDiagChange(t *testing.T) {
	if _, err := ParseDiagChange([]byte(`{"op":"add","entry":{"notes":"x"}}`)); err != nil {
		t.Error(err)
	}
	for _, b := range []string{`{"op":"add","entry":{"notes":"x","html":"<b>"}}`, `{"op":"add","sneaky":1}`, `{"op":"add"} {"op":"add"}`, `[1]`} {
		if _, err := ParseDiagChange([]byte(b)); err == nil {
			t.Errorf("%s should be refused", b)
		}
	}
}

func TestDiagFile(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.Local)
	f, err := ReadDiagnostics(dir)
	if err != nil || f.Next != 1 || len(f.Entries) != 0 {
		t.Fatalf("no file: %+v %v", f, err)
	}
	ApplyDiagChange(f, DiagChange{Op: "add", Entry: &DiagEntry{Notes: "older", When: now.Add(-2 * time.Hour).Unix()}}, now)
	ApplyDiagChange(f, DiagChange{Op: "add", Entry: &DiagEntry{Notes: "newer", When: now.Add(-time.Hour).Unix()}}, now)
	ApplyDiagChange(f, DiagChange{Op: "add", Entry: &DiagEntry{Notes: "oldest, added last", When: now.Add(-3 * time.Hour).Unix()}}, now)
	if err := SaveDiagnostics(dir, f); err != nil {
		t.Fatal(err)
	}
	es := LoadDiagnostics(dir)
	var order []string
	for _, e := range es {
		order = append(order, e.Notes)
	}
	if strings.Join(order, "|") != "newer|older|oldest, added last" {
		t.Errorf("newest first by when: %v", order)
	}
	if got := DiagForReport(es, now.Add(-90*time.Minute).Unix()); len(got) != 2 || got[0].Notes != "older" {
		t.Errorf("a report ending earlier: %+v", got)
	}
	os.WriteFile(DiagnosticsPath(dir), []byte("{"), 0o640)
	if _, err := ReadDiagnostics(dir); err == nil {
		t.Error("a damaged file should be an error, so it isn't written over")
	}
}

func TestDiagParts(t *testing.T) {
	at := time.Date(2026, 12, 14, 14, 5, 0, 0, time.Local)
	e := DiagEntry{When: at.Unix(), Until: at.Add(2 * time.Hour).Unix(), Steps: []string{"restarted"}, StepsOther: "swapped the power board",
		Conditions: []string{"rain", "storm"}, Affected: "wifi", ISPReported: true, ISPRef: "R-1", LineTest: true, Lights: "DSL light flashing", Notes: "a\nb"}
	if got, want := e.Summary(), "Restarted the modem and router; swapped the power board; Rain; Storm; Wi-Fi only; Reported it to the ISP (reference R-1); The ISP ran a line test; DSL light flashing; a b"; got != want {
		t.Errorf("summary:\n got %q\nwant %q", got, want)
	}
	if got := e.WhenText("Mon 2 Jan 2006 15:04"); got != "Mon 14 Dec 2026 14:05 to 16:05" {
		t.Errorf("when: %q", got)
	}
	for _, c := range []struct {
		from, to time.Time
		want     bool
	}{
		{at.Add(-time.Hour), at.Add(-time.Minute), false},
		{at.Add(-time.Hour), at, true},
		{at.Add(time.Hour), at.Add(3 * time.Hour), true},
		{at.Add(3 * time.Hour), at.Add(4 * time.Hour), false},
	} {
		if got := e.Overlaps(c.from.Unix(), c.to.Unix()); got != c.want {
			t.Errorf("%v–%v: %v", c.from, c.to, got)
		}
	}
	if got := DiagBeside([]DiagEntry{e}, at.Unix(), at.Unix()); len(got) != 1 || !strings.HasPrefix(got[0], "You noted (14 Dec 14:05 to 16:05): Restarted") {
		t.Errorf("beside: %q", got)
	}
}

// The entries are in summary.txt and beside the incidents they overlap,
// always as the person's own account (#100).
func TestDiagInSummary(t *testing.T) {
	at := time.Date(2026, 12, 14, 14, 0, 0, 0, time.Local)
	rep := &Report{Host: "pc", From: at.Add(-time.Hour).Unix(), To: at.Add(time.Hour).Unix(), Generated: at.Add(time.Hour).Unix(),
		Diagnostics: []DiagEntry{
			{ID: 2, When: at.Unix(), Until: at.Add(30 * time.Minute).Unix(), Conditions: []string{"rain"}, Notes: "heavy"},
			{ID: 1, When: at.Add(-50 * time.Minute).Unix(), Steps: []string{"restarted"}}}}
	text := SummaryText(rep)
	for _, want := range []string{"YOUR DIAGNOSTICS", "Latest: 2026-12-14 14:00 to 14:30", "  Conditions: Rain", "  Notes: heavy", "Earlier:\n  2026-12-14 13:10  Restarted the modem and router"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary.txt lacks %q:\n%s", want, text)
		}
	}
	for _, bad := range []string{"because", "likely", "probably"} {
		if strings.Contains(strings.ToLower(text), bad) {
			t.Errorf("summary.txt says %q", bad)
		}
	}
}
