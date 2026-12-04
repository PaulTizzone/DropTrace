package main

import (
	"net"
	"sync"
	"time"
)

// What the ping engine needs from the operating system is in icmp_windows.go
// (the IP Helper API) and icmp_other.go (raw sockets on Linux, or unprivileged
// ping sockets in user mode).
// Everything here is shared.

type replyKind int

const (
	kindEcho        replyKind = iota // the target answered
	kindTimeExceed                   // a router on the way answered (traceroute)
	kindUnreachable                  // a router said the target is unreachable
)

type icmpReply struct {
	From net.IP
	RTT  time.Duration
	Kind replyKind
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
	if p.Unprivileged() {
		return nil // ping sockets never see "time exceeded" replies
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
				hops[i].RTTms = round1(float64(r.RTT.Microseconds()) / 1000)
				hops[i].Reached = r.Kind == kindEcho
				hops[i].Unreach = r.Kind == kindUnreachable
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

func round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }

// hasGlobalIPv6 reports whether any interface has a public IPv6 address.
func hasGlobalIPv6() bool {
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

func isCGNAT(ip string) bool {
	p := net.ParseIP(ip)
	return p != nil && p.To4() != nil && cgnatNet.Contains(p.To4())
}

func isPrivateOrCGNAT(ip string) bool {
	p := net.ParseIP(ip)
	return p != nil && (p.IsPrivate() || p.IsLoopback() || p.IsLinkLocalUnicast() || isCGNAT(ip))
}
