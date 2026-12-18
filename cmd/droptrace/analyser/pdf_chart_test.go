// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"testing"
	"time"
)

func TestChartTimeFormat(t *testing.T) {
	day := time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local).Unix()
	cases := []struct {
		span, first, last int64
		want              string
	}{
		{6 * 3600, day, day + 6*3600, "15:04"},
		{24 * 3600, day, day + 24*3600, "Jan 2 15:04"},
		{36 * 3600, day, day + 36*3600, "Jan 2 15:04"},
		{3 * 86400, day, day + 3*86400, "Jan 2"},
	}
	for _, c := range cases {
		if got := chartTimeFormat(c.span, c.first, c.last); got != c.want {
			t.Errorf("chartTimeFormat(%d, …) = %q, want %q", c.span, got, c.want)
		}
	}
}
