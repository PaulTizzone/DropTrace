// SPDX-License-Identifier: GPL-3.0-or-later

package human

import "testing"

func TestMsShort(t *testing.T) {
	for v, want := range map[float64]string{0: "?", -1: "?", 0.5: "0.5 ms", 1: "1 ms", 12.4: "12 ms"} {
		if got := MsShort(v); got != want {
			t.Errorf("MsShort(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestLowerFirst(t *testing.T) {
	for in, want := range map[string]string{"Inside the ISP or beyond": "inside the ISP or beyond", "DNS outage": "DNS outage",
		"TCP failing": "TCP failing", "Local network": "local network", "A": "a", "": ""} {
		if got := LowerFirst(in); got != want {
			t.Errorf("LowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}
