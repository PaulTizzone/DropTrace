// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package netprobe

import (
	"encoding/binary"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// cmsg is one control message as the kernel lays it out.
func cmsg(level, typ int32, data []byte) []byte {
	b := make([]byte, syscall.CmsgSpace(len(data)))
	h := (*syscall.Cmsghdr)(unsafe.Pointer(&b[0]))
	h.Level, h.Type = level, typ
	h.SetLen(syscall.CmsgLen(len(data)))
	copy(b[syscall.CmsgLen(0):], data)
	return b
}

// extErr is a sock_extended_err with its offender's address.
func extErr(origin, typ byte, from net.IP) []byte {
	d := make([]byte, extErrLen)
	binary.NativeEndian.PutUint32(d[0:4], uint32(syscall.EHOSTUNREACH))
	d[4], d[5] = origin, typ
	if ip4 := from.To4(); ip4 != nil {
		sa := make([]byte, 16)
		binary.NativeEndian.PutUint16(sa[0:2], syscall.AF_INET)
		copy(sa[4:8], ip4)
		return append(d, sa...)
	}
	sa := make([]byte, 28)
	binary.NativeEndian.PutUint16(sa[0:2], syscall.AF_INET6)
	copy(sa[8:24], from.To16())
	return append(d, sa...)
}

func echoRequest(v6 bool, seq uint16) []byte {
	b := make([]byte, 8)
	b[0] = 8
	if v6 {
		b[0] = 128
	}
	binary.BigEndian.PutUint16(b[4:6], 4242) // the kernel's ID for a ping socket
	binary.BigEndian.PutUint16(b[6:8], seq)
	return b
}

// An error queue entry: the router that answered, and what it said.
func TestParseErrQueue(t *testing.T) {
	dst, router := net.ParseIP("1.1.1.1").To4(), net.ParseIP("192.168.1.1")
	q, ok := parseErrQueue(echoRequest(false, 7), cmsg(syscall.IPPROTO_IP, syscall.IP_RECVERR, extErr(eeOriginICMP, 11, router)), dst, false)
	if !ok || q.kind != KindTimeExceeded || !q.from.Equal(router) || !q.dst.Equal(dst) || binary.BigEndian.Uint16(q.inner[6:]) != 7 {
		t.Fatalf("time exceeded: %+v ok %v", q, ok)
	}
	if q, ok := parseErrQueue(echoRequest(false, 7), cmsg(syscall.IPPROTO_IP, syscall.IP_RECVERR, extErr(eeOriginICMP, 3, router)), dst, false); !ok || q.kind != KindUnreachable {
		t.Errorf("unreachable: %+v ok %v", q, ok)
	}
	tooBig := extErr(eeOriginICMP, 3, router)
	tooBig[6] = 4 // fragmentation needed
	binary.NativeEndian.PutUint32(tooBig[8:12], 1492)
	if q, ok := parseErrQueue(echoRequest(false, 7), cmsg(syscall.IPPROTO_IP, syscall.IP_RECVERR, tooBig), dst, false); !ok || q.kind != KindTooBig || q.mtu != 1492 || !q.from.Equal(router) {
		t.Errorf("fragmentation needed: %+v ok %v", q, ok)
	}
	dst6, router6 := net.ParseIP("2606:4700:4700::1111"), net.ParseIP("2001:db8::1")
	if q, ok := parseErrQueue(echoRequest(true, 9), cmsg(syscall.IPPROTO_IPV6, syscall.IPV6_RECVERR, extErr(eeOriginICMPv6, 3, router6)), dst6, true); !ok || q.kind != KindTimeExceeded || !q.from.Equal(router6) {
		t.Errorf("IPv6 time exceeded: %+v ok %v", q, ok)
	}
	// Not answers: a local error, an IPv6 message on an IPv4 socket, too
	// short a quote, nothing at all, and damaged control messages.
	for name, c := range map[string]struct {
		payload, oob []byte
		v6           bool
	}{
		"local":     {echoRequest(false, 1), cmsg(syscall.IPPROTO_IP, syscall.IP_RECVERR, extErr(1, 0, router)), false},
		"family":    {echoRequest(false, 1), cmsg(syscall.IPPROTO_IPV6, syscall.IPV6_RECVERR, extErr(eeOriginICMPv6, 3, router6)), false},
		"short":     {[]byte{8, 0, 0}, cmsg(syscall.IPPROTO_IP, syscall.IP_RECVERR, extErr(eeOriginICMP, 11, router)), false},
		"none":      {echoRequest(false, 1), nil, false},
		"damaged":   {echoRequest(false, 1), []byte{1, 2, 3, 4, 5}, false},
		"truncated": {echoRequest(false, 1), cmsg(syscall.IPPROTO_IP, syscall.IP_RECVERR, extErr(eeOriginICMP, 11, router)[:18]), false},
	} {
		if q, ok := parseErrQueue(c.payload, c.oob, dst, c.v6); ok {
			t.Errorf("%s: read as an answer: %+v", name, q)
		}
	}
}

// A queued "time exceeded" reaches the probe it answers, and only one sent
// to the address it quotes.
func TestErrQueueDelivers(t *testing.T) {
	p := &Pinger{dgram: true, traces: true, pending: map[pendingKey]*pendingProbe{}}
	dst := net.ParseIP("1.1.1.1")
	pp := &pendingProbe{dst: dst, sent: time.Now(), ch: make(chan icmpReply, 1)}
	p.pending[pendingKey{false, 7}] = pp
	router := net.ParseIP("192.168.1.1")
	p.deliver(false, KindTimeExceeded, router, net.ParseIP("8.8.8.8"), echoRequest(false, 7), 0, time.Now())
	select {
	case r := <-pp.ch:
		t.Fatalf("an answer about another address was taken: %+v", r)
	default:
	}
	p.deliver(false, KindTimeExceeded, router, dst, echoRequest(false, 7), 0, time.Now())
	select {
	case r := <-pp.ch:
		if r.Kind != KindTimeExceeded || !r.From.Equal(router) {
			t.Errorf("got %+v", r)
		}
	default:
		t.Fatal("the answer didn't reach the probe")
	}
}

// A live traceroute's first hop through a ping socket. Run it as a user
// without CAP_NET_RAW whose group is in net.ipv4.ping_group_range, with
// DT_LIVE_TRACE=1 (it needs a router that answers).
func TestPingSocketTraceLive(t *testing.T) {
	if os.Getenv("DT_LIVE_TRACE") != "1" {
		t.Skip("DT_LIVE_TRACE=1 runs it")
	}
	p, err := NewPinger("", false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if !p.dgram || !p.CanTrace() {
		t.Fatalf("want a ping socket that can trace (dgram %v, traces %v): run it without CAP_NET_RAW", p.dgram, p.traces)
	}
	r, ok, err := p.Probe(net.ParseIP("1.1.1.1"), 1, 2*time.Second)
	if err != nil || !ok || r.Kind != KindTimeExceeded {
		t.Fatalf("TTL 1: %+v ok %v err %v", r, ok, err)
	}
	t.Logf("hop 1: %s in %v", r.From, r.RTT)
	hops := p.Traceroute(net.ParseIP("1.1.1.1"), 12)
	for _, h := range hops {
		t.Logf("%2d %-16s %.1f ms reached %v", h.TTL, h.IP, h.RTTms, h.Reached)
	}
	if len(hops) == 0 || hops[0].IP == "" {
		t.Errorf("no first hop")
	}
	if r, ok, _ := p.Probe(net.ParseIP("1.1.1.1"), 0, 2*time.Second); !ok || r.Kind != KindEcho {
		t.Errorf("a normal ping after the trace: %+v %v", r, ok)
	}
}
