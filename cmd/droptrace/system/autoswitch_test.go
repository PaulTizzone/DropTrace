// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The helper can't change the firewall, so a switch between profiles whose
// web pages need different ports open says so, and no other does.
func TestFirewallLeft(t *testing.T) {
	c := func(port, redirect int, open bool) *config.Config {
		return &config.Config{Profile: "p", WebPort: port, WebRedirect: redirect, WebFirewall: open}
	}
	for _, x := range []struct {
		was, now *config.Config
		says     bool
	}{
		{c(443, 80, true), c(443, 80, true), false},
		{c(443, 80, false), c(8443, 0, false), false}, // the firewall isn't ours
		{c(0, 80, true), c(0, 80, false), false},      // no page either way
		{c(443, 80, true), c(8443, 80, true), true},
		{c(443, 80, true), c(443, 0, true), true},
		{c(443, 80, true), c(0, 80, true), true}, // a port left open
		{c(443, 80, true), c(443, 80, false), true},
		{c(443, 80, false), c(443, 80, true), true}, // one not opened
		{nil, c(443, 80, true), false},
	} {
		if got := firewallLeft(x.was, x.now); (got != "") != x.says {
			t.Errorf("%+v to %+v: %q", x.was, x.now, got)
		}
	}
}
