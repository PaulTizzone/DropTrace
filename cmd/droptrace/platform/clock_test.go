// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "testing"

func TestW32ConfirmNotSynced(t *testing.T) {
	for _, c := range []struct{ prev, ok, want int }{
		{-1, 0, -1}, // just started, or the first check: not believed yet
		{1, 0, -1},
		{0, 0, 0}, // twice in a row: not synchronised
		{0, 1, 1},
		{0, -1, -1},
		{-1, 1, 1},
	} {
		got, why := W32ConfirmNotSynced(c.prev, c.ok, "Windows Time says it isn't synchronised")
		if got != c.want || (got == -1 && c.ok == 0 && why == "") {
			t.Errorf("prev %d, now %d: got %d (%q), want %d", c.prev, c.ok, got, why, c.want)
		}
	}
}
