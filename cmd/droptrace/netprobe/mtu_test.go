// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"errors"
	"net"
	"testing"
)

// fakePath answers don't-fragment pings like a path: sizes up to mtu get
// through; bigger ones are refused by router (giving its MTU when tell is
// set), refused here when over here, or get no reply when router is "".
type fakePath struct {
	mtu, here int
	router    string
	tell      bool
	lose      map[int]int // sizes whose first n pings are lost
	sent      []int
}

func (f *fakePath) probe(size int) (icmpReply, bool, error) {
	f.sent = append(f.sent, size)
	if f.lose[size] > 0 {
		f.lose[size]--
		return icmpReply{}, false, nil
	}
	switch {
	case f.here > 0 && size > f.here:
		return icmpReply{}, false, errTooBigHere
	case size <= f.mtu:
		return icmpReply{Kind: KindEcho}, true, nil
	case f.router == "":
		return icmpReply{}, false, nil
	}
	r := icmpReply{Kind: KindTooBig, From: net.ParseIP(f.router)}
	if f.tell {
		r.MTU = f.mtu
	}
	return r, true, nil
}

func TestPathMTU(t *testing.T) {
	for name, c := range map[string]struct {
		path     fakePath
		want     MTUResult
		maxPings int
	}{
		"full":        {fakePath{mtu: 1500}, MTUResult{Largest: 1500}, 1},
		"pppoe told":  {fakePath{mtu: 1492, router: "100.66.12.1", tell: true}, MTUResult{Largest: 1492, Next: 1493, By: "100.66.12.1", NextHop: 1492}, 4},
		"pppoe quiet": {fakePath{mtu: 1492, router: "100.66.12.1"}, MTUResult{Largest: 1492, Next: 1493, By: "100.66.12.1"}, 12},
		"silent":      {fakePath{mtu: 1400}, MTUResult{Largest: 1400, Next: 1401}, 24},
		"here":        {fakePath{mtu: 9000, here: 1420}, MTUResult{Largest: 1420, Next: 1421, By: MTUHere}, 12},
		"blocked":     {fakePath{mtu: 0}, MTUResult{Err: "no reply at 576 bytes"}, 4},
		"lost once":   {fakePath{mtu: 1500, lose: map[int]int{1500: 1}}, MTUResult{Largest: 1500}, 2},
	} {
		got := pathMTU("1.1.1.1", c.path.probe)
		c.want.Dst = "1.1.1.1"
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
		if len(c.path.sent) > c.maxPings {
			t.Errorf("%s: %d pings, at most %d expected: %v", name, len(c.path.sent), c.maxPings, c.path.sent)
		}
	}
	// A ping that can't be sent stops the test, saying why.
	got := pathMTU("1.1.1.1", func(int) (icmpReply, bool, error) {
		return icmpReply{}, false, errors.New("sendto: network is unreachable")
	})
	if got.Err != "network is unreachable" || got.Largest != 0 {
		t.Errorf("send error: %+v", got)
	}
}
