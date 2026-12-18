// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// inZone runs f with time.Local set to loc, as TIMEZONE or a Viewer export sets it.
func inZone(t *testing.T, loc *time.Location, f func()) {
	t.Helper()
	old := time.Local
	time.Local = loc
	defer func() { time.Local = old }()
	f()
}

// A custom range's ends: a day, or a day and a time, in the logs' time zone (#53).
func TestParseWhenTimes(t *testing.T) {
	inZone(t, time.FixedZone("AEDT", 11*3600), func() {
		day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.Local)
		cases := []struct {
			in   string
			end  bool
			want time.Time
		}{
			{"2026-12-10", false, day},
			{"2026-12-10", true, day.AddDate(0, 0, 1)}, // To a day: to its end
			{"2026-12-10T14:00", false, day.Add(14 * time.Hour)},
			{"2026-12-10T16:30", true, day.Add(16*time.Hour + 30*time.Minute)}, // a time is exact, end or not
			{"2026-12-10 22:05", false, day.Add(22*time.Hour + 5*time.Minute)}, // as typed on a command line
			{" 2026-12-10T06:00 ", true, day.Add(6 * time.Hour)},
			{"1765335600", false, time.Unix(1765335600, 0)},
		}
		for _, c := range cases {
			got, err := ParseWhen(c.in, c.end)
			if err != nil || !got.Equal(c.want) {
				t.Errorf("ParseWhen(%q, %v) = %v, %v; want %v", c.in, c.end, got, err, c.want)
			}
			if got.Location() != time.Local && c.in != "1765335600" {
				t.Errorf("ParseWhen(%q) is in %v, not the logs' zone", c.in, got.Location())
			}
		}
		for _, bad := range []string{"", "10/12/2026", "2026-12-10T25:00", "2026-12-10T14", "2026-12-10T14:00Z"} {
			if _, err := ParseWhen(bad, false); err == nil {
				t.Errorf("ParseWhen(%q) read it", bad)
			}
		}
	})
}

// Files are named by their days for whole days, and to the minute for a
// stretch of a day.
func TestExportNameTimes(t *testing.T) {
	inZone(t, time.FixedZone("AEDT", 11*3600), func() {
		now := time.Date(2026, 12, 10, 15, 3, 20, 0, time.Local)
		old := human.ClockNow
		human.ClockNow = func() time.Time { return now }
		defer func() { human.ClockNow = old }()
		d := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, time.Local) }
		cases := []struct {
			from, to time.Time
			want     string
		}{
			{d(4, 0, 0), d(11, 0, 0), "droptrace-report-2026-12-04-to-2026-12-10"}, // whole days
			{d(10, 0, 0), d(11, 0, 0), "droptrace-report-2026-12-10"},
			{d(4, 0, 0), now, "droptrace-report-2026-12-04-to-2026-12-10"}, // 7 days: to now
			{d(10, 14, 0), d(10, 16, 30), "droptrace-report-2026-12-10-1400-to-1630"},
			{d(9, 22, 0), d(10, 6, 0), "droptrace-report-2026-12-09-2200-to-2026-12-10-0600"},
			{d(10, 0, 0), d(10, 12, 0), "droptrace-report-2026-12-10-0000-to-1200"}, // ends before now, mid-day
			{now.Add(-24 * time.Hour), now, "droptrace-report-2026-12-09-1503-to-2026-12-10-1503"},
		}
		for _, c := range cases {
			if got := ExportName("report", c.from, c.to); got != c.want {
				t.Errorf("ExportName(%v, %v) = %q, want %q", c.from, c.to, got, c.want)
			}
		}
	})
}

// The period the page and reports state: to the minute, in the logs' zone,
// ending at now if that's sooner, and with each end's zone across a
// daylight saving change.
func TestPeriodText(t *testing.T) {
	inZone(t, time.FixedZone("AEDT", 11*3600), func() {
		from := time.Date(2026, 12, 9, 22, 0, 0, 0, time.Local)
		to := time.Date(2026, 12, 10, 6, 0, 0, 0, time.Local)
		if got, want := PeriodText(from, to, to.Add(time.Hour)), "Wed 9 Dec 2026 22:00 to Thu 10 Dec 2026 06:00 AEDT"; got != want {
			t.Errorf("PeriodText = %q, want %q", got, want)
		}
		if got, want := PeriodText(from, to, from.Add(90*time.Minute)), "Wed 9 Dec 2026 22:00 to Wed 9 Dec 2026 23:30 AEDT"; got != want {
			t.Errorf("PeriodText ending now = %q, want %q", got, want)
		}
	})
	syd, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	inZone(t, syd, func() {
		from := time.Date(2026, 10, 3, 22, 0, 0, 0, time.Local) // daylight saving starts at 2am on 4 October
		to := time.Date(2026, 10, 4, 6, 0, 0, 0, time.Local)
		if got, want := PeriodText(from, to, to), "Sat 3 Oct 2026 22:00 AEST to Sun 4 Oct 2026 06:00 AEDT"; got != want {
			t.Errorf("PeriodText across the change = %q, want %q", got, want)
		}
	})
}
