// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func dropAt(t time.Time, secs int64) logstore.Rec {
	return logstore.Rec{Type: "dropout", Start: t.Unix(), End: t.Unix() + secs, Dur: float64(secs)}
}

// The patterns state the busy hours against the rest, dropouts starting at
// the same clock time on different days, and the gaps between dropouts (#93).
func TestPatterns(t *testing.T) {
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.FixedZone("AEDT", 11*3600)
	day := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.Local) }

	busy := hourSplit{mon: 4 * 3600 * 7, down: 600}
	busy.b.addStat(&logstore.Stat{Sent: 1000, Recv: 979, Avg: 38})
	rest := hourSplit{mon: 20 * 3600 * 7, down: 120}
	rest.b.addStat(&logstore.Stat{Sent: 1000, Recv: 997, Avg: 14})

	events := []logstore.Rec{
		dropAt(day(5, 3, 2), 60), dropAt(day(6, 3, 9), 60), dropAt(day(8, 2, 58), 60),
		dropAt(day(5, 20, 0), 300), dropAt(day(7, 21, 30), 300),
		{Type: "dns", Start: day(6, 12, 0).Unix()}, // not a dropout
	}
	got := patterns(busy, rest, events, day(9, 0, 0).Unix())
	want := []string{
		"Busy hours (7–11 pm) were 17% of the monitored time and held 2 of the 5 dropouts (40%), and 10m 0s of the 12m 0s down.",
		"Packet loss to the internet targets was 2.10% in busy hours and 0.30% at other times; latency averaged 38.0 ms and 14.0 ms.",
		"3 dropouts began between 02:58 and 03:09, on 3 different days (5 Dec, 6 Dec and 8 Dec).",
	}
	if len(got) != 4 {
		t.Fatalf("got %d lines, want 4: %q", len(got), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("line %d:\n got %q\nwant %q", i, got[i], w)
		}
	}
	if !strings.HasPrefix(got[3], "From the end of one dropout to the start of the next: shortest ") {
		t.Errorf("gaps: %q", got[3])
	}

	// Fewer than three dropouts: nothing.
	if p := patterns(busy, rest, events[:2], day(9, 0, 0).Unix()); p != nil {
		t.Errorf("two dropouts gave patterns: %q", p)
	}
	// Two on the same day don't make three days; over midnight still counts.
	late := []logstore.Rec{dropAt(day(5, 23, 55), 10), dropAt(day(6, 23, 58), 10), dropAt(day(8, 0, 6), 10), dropAt(day(8, 0, 8), 10)}
	p := patterns(hourSplit{}, hourSplit{}, late, day(9, 0, 0).Unix())
	if len(p) < 1 || p[0] != "4 dropouts began between 23:55 and 00:08, on 3 different days (5 Dec, 6 Dec and 8 Dec)." {
		t.Errorf("over midnight: %q", p)
	}
	same := []logstore.Rec{dropAt(day(5, 10, 0), 10), dropAt(day(5, 10, 5), 10), dropAt(day(6, 10, 1), 10)}
	for _, l := range patterns(hourSplit{}, hourSplit{}, same, day(9, 0, 0).Unix()) {
		if strings.Contains(l, "different days") {
			t.Errorf("two days counted as three: %q", l)
		}
	}
}
