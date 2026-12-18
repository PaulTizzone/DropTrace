// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"testing"
	"time"
)

// With INTERFACE set, the checks' sockets are bound to it; without, nothing changes.
func TestIfaceDialer(t *testing.T) {
	if d := IfaceDialer("", "tcp", time.Second); d.Control != nil || d.Timeout != time.Second {
		t.Errorf("no interface: %+v", d)
	}
	if d := IfaceDialer("lo", "tcp", 0); d.Control == nil {
		t.Error("an interface should bind the socket")
	}
}
