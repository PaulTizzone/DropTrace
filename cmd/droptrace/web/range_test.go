// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// A custom range with times covers exactly that stretch, in the logs' time
// zone, not the browser's (#53); a blank time is the whole day, as before.
func TestParseRangeTimes(t *testing.T) {
	keepZone(t)
	time.Local = time.FixedZone("AEDT", 11*3600)
	d := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, time.Local) }
	cases := []struct {
		qs       string
		from, to time.Time
	}{
		{"from=2026-12-10T14:00&to=2026-12-10T16:30", d(10, 14, 0), d(10, 16, 30)},
		{"from=2026-12-09T22:00&to=2026-12-10T06:00", d(9, 22, 0), d(10, 6, 0)},
		{"from=2026-12-09&to=2026-12-10", d(9, 0, 0), d(11, 0, 0)},
		{"from=2026-12-09T18:00&to=2026-12-10", d(9, 18, 0), d(11, 0, 0)}, // a time at one end only
		{"from=2026-12-09&to=2026-12-09T09:15", d(9, 0, 0), d(9, 9, 15)},
	}
	for _, c := range cases {
		from, to, err := parseRange(httptest.NewRequest("GET", "/api/report?"+c.qs, nil))
		if err != nil || !from.Equal(c.from) || !to.Equal(c.to) {
			t.Errorf("%s: %v to %v, %v; want %v to %v", c.qs, from, to, err, c.from, c.to)
		}
	}
	for _, qs := range []string{
		"from=2026-12-10T16:30&to=2026-12-10T14:00", // the end before the start
		"from=2026-12-10T14:00&to=2026-12-10T14:00",
		"from=2026-12-10T14:60&to=2026-12-10",
	} {
		if _, _, err := parseRange(httptest.NewRequest("GET", "/api/report?"+qs, nil)); err == nil {
			t.Errorf("%s: read it", qs)
		}
	}
}

// In the Viewer, the status gives the logs' last day for the pickers, and a
// stretch of a day covers only that stretch, stated in the logs' time zone.
func TestViewerCustomTimes(t *testing.T) {
	keepZone(t)
	dir := t.TempDir()
	writeTwoDropouts(t, dir) // dropouts at 10:10 (11s) and 10:30 (33s) on 4 December
	src, err := analyser.OpenViewerSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	old := human.ClockNow
	human.ClockNow = func() time.Time { return src.AsAt }
	defer func() { human.ClockNow = old }()
	h := (&App{Fixed: true, ReadOnly: true, Viewer: src}).Routes()

	_, _, body := ServeInProcess(h, "GET", "/api/status", nil)
	var st engine.StatusSnapshot
	if err := json.Unmarshal(body, &st); err != nil || st.Day != "2026-12-04" {
		t.Errorf("the status's day is %q, want 2026-12-04 (%v)", st.Day, err)
	}
	zone, _ := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local).Zone()
	for _, c := range []struct {
		qs, period string
		dropouts   int
	}{
		{"from=2026-12-04T10:20&to=2026-12-04T10:45", "Fri 4 Dec 2026 10:20 to Fri 4 Dec 2026 10:45 " + zone, 1},
		{"from=2026-12-04T10:00&to=2026-12-04T10:20", "Fri 4 Dec 2026 10:00 to Fri 4 Dec 2026 10:20 " + zone, 1},
		{"from=2026-12-04T10:40&to=2026-12-04T10:55", "Fri 4 Dec 2026 10:40 to Fri 4 Dec 2026 10:55 " + zone, 0},
	} {
		status, _, body := ServeInProcess(h, "GET", "/api/report?"+c.qs, nil)
		var rep analyser.Report
		if status != 200 || json.Unmarshal(body, &rep) != nil {
			t.Fatalf("%s: %d %.200s", c.qs, status, body)
		}
		if rep.Period != c.period || rep.Totals.Dropouts != c.dropouts {
			t.Errorf("%s: %q with %d dropouts, want %q with %d", c.qs, rep.Period, rep.Totals.Dropouts, c.period, c.dropouts)
		}
	}
}

// The page shows times with these offsets (#119).
func TestZoneOffsets(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	fixed := zoneOffsets(time.FixedZone("AEDT", 11*3600), now)
	if len(fixed) != 1 || fixed[0][1] != 11*3600 {
		t.Fatalf("a zone with only an offset: %v", fixed)
	}
	loc, err := time.LoadLocation("Australia/Melbourne")
	if err != nil {
		t.Skip(err)
	}
	zs := zoneOffsets(loc, now)
	at := func(u int64) int64 {
		off := zs[0][1]
		for _, z := range zs {
			if u >= z[0] {
				off = z[1]
			}
		}
		return off
	}
	for u := zonesFrom.Unix(); u < now.AddDate(1, 0, 0).Unix(); u += 1800 {
		if _, off := time.Unix(u, 0).In(loc).Zone(); at(u) != int64(off) {
			t.Fatalf("offset at %d: %d, want %d", u, at(u), off)
		}
	}
}
