// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// Before and since (#138), from a raw log: two dropouts in the days before a
// technician's visit, one since, and a dropout during it that's on neither
// side.
func TestBeforeSince(t *testing.T) {
	freshCache(t)
	at := func(day, h, m int) time.Time { return time.Date(2025, 3, day, h, m, 0, 0, time.Local) }
	lg := newLiveLog(t, at(1, 0, 0))
	lg.cfg.PingEvery = 30 * time.Second
	lg.start()
	down := func(day, h, mins int) {
		lg.until(at(day, h, 0), true)
		lg.until(at(day, h, mins), false)
	}
	down(3, 9, 10)
	down(5, 20, 5)
	down(6, 12, 30) // while they worked
	lg.until(at(6, 15, 0), true)
	down(8, 3, 7)
	lg.until(at(20, 0, 0), true)
	lg.store.Close()
	visit := DiagEntry{ID: 4, Layout: DiagLayout, When: at(6, 11, 0).Unix(), Until: at(6, 14, 0).Unix(), By: DiagTechnician, Compare: true, Notes: "New connector"}

	if b := MeasureBeforeSince(lg.cfg, lg.store, visit, at(7, 13, 59), nil); b != nil {
		t.Errorf("shown before a day has passed: %+v", b)
	}
	if got := BeforeSinceReady(visit); !got.Equal(at(7, 14, 0)) {
		t.Errorf("ready at %s", got)
	}
	// Two days and a bit since: two days each side, so only the nearer
	// dropout before it.
	b := MeasureBeforeSince(lg.cfg, lg.store, visit, at(8, 14, 40), nil)
	if b == nil || b.Seconds != 48*3600 || b.Before.From != at(4, 11, 0).Unix() || b.Before.To != visit.When || b.Since.From != visit.Until || b.Since.To != at(8, 14, 0).Unix() {
		t.Fatalf("two days: %+v", b)
	}
	if b.Before.Dropouts != 1 || b.Since.Dropouts != 1 {
		t.Errorf("two days: %d before, %d since", b.Before.Dropouts, b.Since.Dropouts)
	}
	// Long after: a week each side at most. There are only 5 days 11 hours
	// of log before it.
	b = MeasureBeforeSince(lg.cfg, lg.store, visit, at(20, 0, 0), nil)
	if b == nil || b.Seconds != 7*24*3600 || b.Before.Dropouts != 2 || b.Since.Dropouts != 1 {
		t.Fatalf("a week: %+v", b)
	}
	if d := b.Since.DownSec; d < 6*60 || d > 8*60 {
		t.Errorf("time down since: %v", d)
	}
	text := ""
	for _, r := range b.Rows() {
		if len(r) != 3 {
			t.Errorf("row %v", r)
		}
		text += strings.Join(r, " | ") + "\n"
	}
	for _, want := range []string{"Recorded | 5d 11h of 7d 0h | 7d 0h of 7d 0h", "Dropouts | 2 | 1", "Average latency | 12.0 ms | 12.0 ms"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if !strings.Contains(b.Note(), "wasn't recorded") {
		t.Error("the note doesn't say part wasn't recorded")
	}

	// Nothing recorded on a side is no data, never no dropouts.
	early := visit
	early.When, early.Until = at(1, 0, 0).Unix(), 0
	b = MeasureBeforeSince(lg.cfg, lg.store, early, at(3, 0, 0), nil)
	if rows := b.Rows(); rows[1][1] != "none of 2d 0h" || rows[2][1] != "no data" {
		t.Errorf("no data: %v", rows)
	}

	// In the report: only marked entries, and never a judgement.
	old := human.ClockNow
	human.ClockNow = func() time.Time { return at(20, 0, 0) }
	defer func() { human.ClockNow = old }()
	if err := SaveDiagnostics(lg.cfg.LogDir, &DiagFile{Format: DiagFormat, Next: 6, Entries: []DiagEntry{visit, {ID: 5, Layout: DiagLayout, When: at(9, 0, 0).Unix(), Notes: "not marked"}}}); err != nil {
		t.Fatal(err)
	}
	rep := BuildReport(lg.cfg, lg.store, at(1, 0, 0), at(20, 0, 0), nil)
	if len(rep.BeforeSince) != 0 {
		t.Error("BuildReport works them out itself: the dashboard would read two more weeks each time")
	}
	AddBeforeSince(lg.cfg, lg.store, rep, nil)
	if len(rep.BeforeSince) != 1 || rep.BeforeSince[0].Entry != 4 {
		t.Fatalf("the report has %+v", rep.BeforeSince)
	}
	sum := SummaryText(rep)
	if !strings.Contains(sum, "MEASURED BEFORE AND SINCE") || !strings.Contains(sum, "New connector") {
		t.Errorf("summary.txt:\n%s", sum)
	}
	for _, bad := range []string{"fixed", "better", "worse", "improve", "because"} {
		if strings.Contains(strings.ToLower(text+b.Note()+BeforeSinceHeading), bad) {
			t.Errorf("it says %q", bad)
		}
	}
	if pdf := RenderPDF(rep); len(pdf) < 1000 {
		t.Error("no PDF")
	}
	if j, _ := json.Marshal(rep); !strings.Contains(string(j), `"before_since":[{"entry":4,`) {
		t.Error("report.json lacks before_since")
	}
}

// A different dropout count on each side is said: the numbers of dropouts
// can't be compared then.
func TestBeforeSinceDropoutCount(t *testing.T) {
	freshCache(t)
	at := func(day int) time.Time { return time.Date(2025, 3, day, 12, 0, 0, 0, time.Local) }
	lg := newLiveLog(t, at(1))
	lg.cfg.PingEvery = 60 * time.Second
	for _, s := range []struct{ after, to int }{{2, 4}, {3, 8}} {
		lg.cfg.DropAfter = s.after
		lg.store.StartRaw(lg.now, logstore.SettingsLine(lg.cfg, false))
		lg.until(at(s.to), true)
	}
	lg.store.Close()
	b := MeasureBeforeSince(lg.cfg, lg.store, DiagEntry{ID: 1, When: at(4).Unix(), Notes: "x"}, at(7), nil)
	if r := b.Rows()[2]; r[0] != "A dropout is" || r[1] != "missing 2 pings in a row" || r[2] != "missing 3 pings in a row" {
		t.Errorf("rows: %v", b.Rows())
	}
	if !strings.Contains(b.Note(), "can't be compared directly") {
		t.Error("the note doesn't say the counts differ")
	}
}

// The tick alone isn't an entry, and it's kept through a save.
func TestCompareIsKept(t *testing.T) {
	now := time.Now()
	if _, err := CleanDiagEntry(DiagEntry{Compare: true}, now); err == nil {
		t.Error("an entry of only the tick was taken")
	}
	c, err := ParseDiagChange([]byte(`{"op":"add","entry":{"notes":"x","compare":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if e, err := CleanDiagEntry(*c.Entry, now); err != nil || !e.Compare {
		t.Errorf("%+v %v", e, err)
	}
}
