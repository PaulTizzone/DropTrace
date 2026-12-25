// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"strings"
	"testing"
	"unsafe"
)

// A message from the page can carry a photo: it isn't cut short.
func TestMessageFromU16ptr(t *testing.T) {
	for _, s := range []string{"", "a", "é€😀", strings.Repeat("x", 200000)} {
		p := U16(s)
		if got := MessageFromU16ptr(uintptr(unsafe.Pointer(p))); got != s {
			t.Errorf("%d characters read as %d", len(s), len(got))
		}
		if got := FromU16(p); len(s) < 32768 && got != s {
			t.Errorf("FromU16: %q read as %q", s, got)
		}
	}
}
