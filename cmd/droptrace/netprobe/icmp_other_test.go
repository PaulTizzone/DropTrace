// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package netprobe

import (
	"net"
	"testing"
	"time"
)

// The raw-socket pinger gets replies from loopback, and only from the address
// it pinged. Skipped without the rights to open a raw socket.
func TestPingerLoopback(t *testing.T) {
	p, err := NewPinger("", false)
	if err != nil {
		t.Skip(err)
	}
	defer p.Close()
	r, ok, err := p.Probe(net.ParseIP("127.0.0.1"), 0, time.Second)
	if err != nil || !ok || r.Kind != KindEcho || !r.From.Equal(net.ParseIP("127.0.0.1")) {
		t.Fatalf("loopback ping: %+v ok %v err %v", r, ok, err)
	}
	// 127.0.0.2 answers from 127.0.0.2 on Linux; the reply must match the
	// address pinged, so a reply from anywhere else would be dropped.
	r, ok, _ = p.Probe(net.ParseIP("127.0.0.2"), 0, time.Second)
	if ok && !r.From.Equal(net.ParseIP("127.0.0.2")) {
		t.Errorf("reply for 127.0.0.2 came from %s", r.From)
	}
}
