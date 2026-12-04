package main

import (
	"testing"
	"time"
)

// With INTERFACE set, the checks' sockets are bound to it; without, nothing changes.
func TestIfaceDialer(t *testing.T) {
	if d := ifaceDialer("", "tcp", time.Second); d.Control != nil || d.Timeout != time.Second {
		t.Errorf("no interface: %+v", d)
	}
	if d := ifaceDialer("lo", "tcp", 0); d.Control == nil {
		t.Error("an interface should bind the socket")
	}
}
