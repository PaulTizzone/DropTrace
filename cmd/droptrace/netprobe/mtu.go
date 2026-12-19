// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// The path MTU test (#105): IPv4 pings with don't-fragment set, searching for
// the largest packet that gets through to a target. Sizes are whole IP
// packets, as an MTU is counted: a ping's data plus 28 bytes of headers.

// The sizes the test searches between: 576 bytes every IPv4 path must carry,
// and 1500, Ethernet's MTU.
const (
	MTUMin = 576
	MTUMax = 1500
)

// errTooBigHere is a don't-fragment packet too big for this computer's own
// adapter: the system refused to send it.
var errTooBigHere = errors.New("too big for this computer's adapter")

// MTUResult is one path MTU test.
type MTUResult struct {
	Dst     string `json:"dst"`
	Largest int    `json:"largest,omitempty"`  // the largest size that got through; 0 when the test failed
	Next    int    `json:"next,omitempty"`     // the size above Largest that didn't (0 when Largest is MTUMax)
	By      string `json:"by,omitempty"`       // who refused Next: a router's address, MTUHere for this computer, "" when nothing answered
	NextHop int    `json:"next_hop,omitempty"` // the MTU the router gave with its refusal, when it gave one
	Err     string `json:"err,omitempty"`      // why the test failed: no MTUMin ping got through, or it couldn't send
}

// MTUHere marks a size refused by this computer: too big for its adapter.
const MTUHere = "here"

// sizeResult is what happened to one size: it got through, a router (or this
// computer) refused it, or nothing answered.
type sizeResult struct {
	ok      bool
	by      string
	nextHop int
}

// PathMTU tests the path MTU to dst, waiting up to timeout for each ping.
func (p *Pinger) PathMTU(dst net.IP, timeout time.Duration) MTUResult {
	return pathMTU(dst.String(), func(size int) (icmpReply, bool, error) {
		return p.ProbeDF(dst, size, timeout)
	})
}

// pathMTU searches for the largest size that gets through: MTUMax first
// (most paths carry it, so one ping is usually enough), then MTUMin, then
// halving the gap between them. Each size gets a second ping when nothing
// answers the first, so one lost ping doesn't count as too big; about 11
// sizes in all.
func pathMTU(dst string, probe func(size int) (icmpReply, bool, error)) MTUResult {
	res := MTUResult{Dst: dst}
	try := func(size int) (sizeResult, error) {
		for range 2 {
			r, got, err := probe(size)
			switch {
			case errors.Is(err, errTooBigHere):
				return sizeResult{by: MTUHere}, nil
			case err != nil:
				return sizeResult{}, err
			case got && r.Kind == KindEcho:
				return sizeResult{ok: true}, nil
			case got && r.Kind == KindTooBig:
				return sizeResult{by: r.From.String(), nextHop: r.MTU}, nil
			}
		}
		return sizeResult{}, nil
	}
	top, err := try(MTUMax)
	if err != nil {
		res.Err = shortSendErr(err)
		return res
	}
	if top.ok {
		res.Largest = MTUMax
		return res
	}
	low, err := try(MTUMin)
	switch {
	case err != nil:
		res.Err = shortSendErr(err)
		return res
	case !low.ok:
		res.Err = "no reply at " + strconv.Itoa(MTUMin) + " bytes"
		return res
	}
	lo, hi, refused := MTUMin, MTUMax, top
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		// A router's own figure is the likely answer: try it next, and
		// once it's got through, the size above it.
		switch {
		case refused.nextHop > lo && refused.nextHop < hi:
			mid = refused.nextHop
		case refused.nextHop == lo:
			mid = lo + 1
		}
		r, err := try(mid)
		if err != nil {
			res.Err = shortSendErr(err)
			return res
		}
		if r.ok {
			lo = mid
		} else {
			hi, refused = mid, r
		}
	}
	res.Largest, res.Next, res.By, res.NextHop = lo, hi, refused.by, refused.nextHop
	return res
}

// shortSendErr is why a ping couldn't be sent, without the socket's details.
func shortSendErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		return s[i+2:]
	}
	return s
}
