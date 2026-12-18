// SPDX-License-Identifier: GPL-3.0-or-later

package about

import "testing"

// The editions are one program told apart by how it was started.
func TestEdition(t *testing.T) {
	defer func(d string, s bool) { DefaultCommand, Service = d, s }(DefaultCommand, Service)
	for _, c := range []struct {
		cmd     string
		service bool
		want    string
	}{
		{"", false, "cli"},
		{"", true, "server"},
		{"viewer", false, "viewer"},
	} {
		DefaultCommand, Service = c.cmd, c.service
		if got := Edition(); got != c.want {
			t.Errorf("DefaultCommand %q, Service %v: %q, want %q", c.cmd, c.service, got, c.want)
		}
	}
	DefaultCommand, Service = "tray", false
	if want := map[bool]string{true: "gui", false: "cli"}[HasGUI]; Edition() != want {
		t.Errorf("the tray build: %q, want %q", Edition(), want)
	}
}
