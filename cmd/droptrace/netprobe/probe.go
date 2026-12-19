// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"net"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// HomeAddr says whether an address is on the customer's side of the line:
// private (RFC 1918, IPv6 ULA) or link-local. A modem or second router in a
// double-NAT setup has one. CGNAT (100.64.0.0/10) belongs to the ISP.
func HomeAddr(ip net.IP) bool {
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback())
}

// NormalMAC is a MAC address as aa:bb:cc:dd:ee:ff, or "" for one that can't
// be a router's (all zeros, broadcast, or not a MAC address).
func NormalMAC(s string) string {
	hw, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(hw) != 6 {
		return ""
	}
	zero, bcast := true, true
	for _, b := range hw {
		zero = zero && b == 0
		bcast = bcast && b == 0xff
	}
	if zero || bcast {
		return ""
	}
	return strings.ToLower(hw.String())
}

// What the ping engine needs from the operating system is in icmp_windows.go
// (the IP Helper API) and icmp_other.go (raw sockets on Linux, or unprivileged
// ping sockets in user mode, with errqueue_linux.go for their traceroutes).
// Everything here is shared.

// ReplyKind is what answered a probe.
type ReplyKind int

const (
	KindEcho         ReplyKind = iota // the target answered
	KindTimeExceeded                  // a router on the way answered (traceroute)
	KindUnreachable                   // a router said the target is unreachable
	KindTooBig                        // a router said a don't-fragment packet was too big to pass
)

type icmpReply struct {
	From net.IP
	RTT  time.Duration
	Kind ReplyKind
	MTU  int // KindTooBig: the next hop's MTU, when the router gave it
}

type Hop struct {
	TTL     int     `json:"ttl"`
	IP      string  `json:"ip,omitempty"` // empty when nothing answered
	RTTms   float64 `json:"rtt,omitempty"`
	Reached bool    `json:"reached,omitempty"`
	Unreach bool    `json:"unreach,omitempty"`
}

// Traceroute probes every TTL at once (twice for silent hops), which takes a
// couple of seconds instead of the minute a classic traceroute can take.
func (p *Pinger) Traceroute(dst net.IP, maxHops int) []Hop {
	if !p.CanTrace() {
		return nil // the "time exceeded" replies don't reach this pinger
	}
	hops := make([]Hop, maxHops)
	for i := range hops {
		hops[i].TTL = i + 1
	}
	var mu sync.Mutex
	for attempt := 0; attempt < 2; attempt++ {
		var wg sync.WaitGroup
		for i := 0; i < maxHops; i++ {
			mu.Lock()
			done := hops[i].IP != ""
			mu.Unlock()
			if done {
				continue
			}
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				r, ok, _ := p.Probe(dst, i+1, 2*time.Second)
				if !ok {
					return
				}
				mu.Lock()
				hops[i].IP = r.From.String()
				hops[i].RTTms = human.Round1(float64(r.RTT.Microseconds()) / 1000)
				hops[i].Reached = r.Kind == KindEcho
				hops[i].Unreach = r.Kind == KindUnreachable
				mu.Unlock()
			}(i)
			time.Sleep(15 * time.Millisecond)
		}
		wg.Wait()
		if attempt == 0 {
			if last := lastHop(hops); last >= 0 && hops[last].Reached {
				allSeen := true
				for _, h := range hops[:last] {
					if h.IP == "" {
						allSeen = false
					}
				}
				if allSeen {
					break
				}
			}
		}
	}
	if last := lastHop(hops); last >= 0 && (hops[last].Reached || hops[last].Unreach) {
		hops = hops[:last+1]
	} else {
		// Trim trailing silent hops, keeping one so it's clear the route went quiet.
		end := len(hops)
		for end > 1 && hops[end-1].IP == "" && hops[end-2].IP == "" {
			end--
		}
		hops = hops[:end]
	}
	return hops
}

// lastHop returns the index of the first hop that reached the target or said
// it's unreachable (anything past that is the same answer repeated).
func lastHop(hops []Hop) int {
	for i, h := range hops {
		if h.Reached || h.Unreach {
			return i
		}
	}
	return -1
}

// HasGlobalIPv6 reports whether any interface has a public IPv6 address.
func HasGlobalIPv6() bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() == nil && n.IP.IsGlobalUnicast() && !n.IP.IsPrivate() {
			return true
		}
	}
	return false
}

var cgnatNet = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

func IsCGNAT(ip string) bool {
	p := net.ParseIP(ip)
	return p != nil && p.To4() != nil && cgnatNet.Contains(p.To4())
}
