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

// A don't-fragment ping of the largest size tested gets through loopback,
// and a router's "fragmentation needed" is read with its MTU.
func TestPingerDF(t *testing.T) {
	p, err := NewPinger("", false)
	if err != nil {
		t.Skip(err)
	}
	defer p.Close()
	if !canSetNoFragment {
		t.Skip("no don't-fragment pings here")
	}
	if r := p.PathMTU(net.ParseIP("127.0.0.1"), time.Second); r.Largest != MTUMax || r.Err != "" {
		t.Errorf("loopback path MTU: %+v", r)
	}
}

func TestPacketTooBig(t *testing.T) {
	p := &Pinger{pending: map[pendingKey]*pendingProbe{}}
	dst, router := net.ParseIP("1.1.1.1").To4(), net.ParseIP("100.66.12.1").To4()
	pp := &pendingProbe{dst: dst, sent: time.Now(), ch: make(chan icmpReply, 1)}
	p.pending[pendingKey{false, 5}] = pp
	p.id = 77
	// type 3 code 4, next-hop MTU 1492; then the quoted IPv4 header and echo.
	b := []byte{3, 4, 0, 0, 0, 0, 0x05, 0xd4}
	ip := make([]byte, 20)
	ip[0] = 0x45
	copy(ip[16:20], dst)
	echo := []byte{8, 0, 0, 0, 0, 77, 0, 5}
	b = append(append(b, ip...), echo...)
	p.packet(b, router, false, time.Now())
	select {
	case r := <-pp.ch:
		if r.Kind != KindTooBig || r.MTU != 1492 || !r.From.Equal(router) {
			t.Errorf("fragmentation needed read as %+v", r)
		}
	default:
		t.Fatal("fragmentation needed not delivered")
	}
}
