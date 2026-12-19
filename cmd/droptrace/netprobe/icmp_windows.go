// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sort"
	"syscall"
	"time"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Ping and traceroute through the Windows IP Helper API (IcmpSendEcho2Ex and
// Icmp6SendEcho2), the same thing ping.exe and tracert.exe use. It needs no
// administrator rights and no raw sockets, and Windows Firewall lets the
// replies through because Windows itself sent the requests.

const (
	ipSuccess             = 0
	ipDestNetUnreachable  = 11002
	ipDestHostUnreachable = 11003
	ipDestProtUnreachable = 11004
	ipDestPortUnreachable = 11005
	ipPacketTooBig        = 11009 // a don't-fragment packet: "fragmentation needed"
	ipReqTimedOut         = 11010
	ipTTLExpiredTransit   = 11013 // also IPv6 "hop limit exceeded"
	ipTTLExpiredReassem   = 11014
	ipDestUnreachable     = 11040 // IPv6
	ipTimeExceeded        = 11041 // IPv6
)

type ipOptionInformation struct {
	TTL         uint8
	TOS         uint8
	Flags       uint8
	OptionsSize uint8
	OptionsData uintptr
}

type sockaddrIn6 struct {
	Family   uint16
	Port     uint16
	Flowinfo uint32
	Addr     [16]byte
	ScopeID  uint32
}

type Pinger struct {
	src4 uint32      // source address when INTERFACE is set (network byte order)
	src6 sockaddrIn6 // IPv6 source (all zero = any)
	has6 bool
}

var icmpPayload = []byte("droptrace-probe-payload!")

func NewPinger(iface string, want6 bool) (*Pinger, error) {
	p := &Pinger{src6: sockaddrIn6{Family: syscall.AF_INET6}}
	h, _, err := platform.ProcIcmpCreateFile.Call()
	if h == 0 || h == uintptr(syscall.InvalidHandle) {
		return nil, fmt.Errorf("can't use the Windows ping API (IcmpCreateFile): %v", err)
	}
	platform.ProcIcmpCloseHandle.Call(h)
	if iface != "" {
		ifc, err := net.InterfaceByName(iface)
		if err != nil {
			return nil, fmt.Errorf("no network adapter called %q", iface)
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if v4 := n.IP.To4(); v4 != nil && p.src4 == 0 {
				p.src4 = binary.LittleEndian.Uint32(v4)
			} else if v4 == nil && n.IP.IsGlobalUnicast() {
				copy(p.src6.Addr[:], n.IP.To16())
			}
		}
		if p.src4 == 0 {
			return nil, fmt.Errorf("network adapter %q has no IPv4 address right now", iface)
		}
	}
	if want6 {
		h6, _, _ := platform.ProcIcmp6CreateFile.Call()
		if h6 != 0 && h6 != uintptr(syscall.InvalidHandle) {
			platform.ProcIcmpCloseHandle.Call(h6)
			p.has6 = true
		}
	}
	return p, nil
}

func (p *Pinger) Has6() bool { return p.has6 }

func (p *Pinger) Close() {}

// Probe sends one echo request to ip with the given TTL (0 = normal) and waits
// up to timeout for the answer: from the target, or from a router on the way
// saying the TTL ran out (traceroute) or the target is unreachable.
//
// Each probe opens its own ICMP handle, so any number can run at once.
func (p *Pinger) Probe(ip net.IP, ttl int, timeout time.Duration) (icmpReply, bool, error) {
	if ip.To4() != nil {
		return p.probe4(ip.To4(), ttl, timeout)
	}
	if !p.has6 {
		return icmpReply{}, false, errors.New("IPv6 isn't available on this machine")
	}
	return p.probe6(ip.To16(), ttl, timeout)
}

// ProbeDF sends one IPv4 echo request of size bytes (the whole packet, as an
// MTU is counted) with don't-fragment set, for the path MTU test. Windows
// doesn't pass on the MTU a router gives with its refusal.
func (p *Pinger) ProbeDF(ip net.IP, size int, timeout time.Duration) (icmpReply, bool, error) {
	if ip.To4() == nil {
		return icmpReply{}, false, errors.New("the path MTU test is IPv4 only")
	}
	payload := make([]byte, max(size-28, len(icmpPayload)))
	for i := 0; i < len(payload); {
		i += copy(payload[i:], icmpPayload)
	}
	opts := icmpOptions(0)
	opts.Flags = ipFlagDF
	r, ok, err := p.send4(ip.To4(), opts, payload, timeout)
	if ok && r.Kind == KindTooBig && (r.From.Equal(net.IPv4zero) || isLocalAddr(r.From)) {
		return icmpReply{}, false, errTooBigHere
	}
	return r, ok, err
}

// isLocalAddr says ip is one of this computer's own addresses: Windows names
// one as the sender when the packet was too big for its own adapter.
func isLocalAddr(ip net.IP) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// ipFlagDF is IP_FLAG_DF, don't fragment, in IP_OPTION_INFORMATION's Flags.
const ipFlagDF = 0x2

func icmpOptions(ttl int) ipOptionInformation {
	if ttl <= 0 || ttl > 255 {
		ttl = 128
	}
	return ipOptionInformation{TTL: uint8(ttl)}
}

func kindFor(status uint32) (ReplyKind, bool) {
	switch status {
	case ipSuccess:
		return KindEcho, true
	case ipTTLExpiredTransit, ipTTLExpiredReassem, ipTimeExceeded:
		return KindTimeExceeded, true
	case ipDestNetUnreachable, ipDestHostUnreachable, ipDestProtUnreachable, ipDestPortUnreachable, ipDestUnreachable:
		return KindUnreachable, true
	case ipPacketTooBig:
		return KindTooBig, true
	}
	return 0, false
}

func (p *Pinger) probe4(ip net.IP, ttl int, timeout time.Duration) (icmpReply, bool, error) {
	return p.send4(ip, icmpOptions(ttl), icmpPayload, timeout)
}

func (p *Pinger) send4(ip net.IP, opts ipOptionInformation, payload []byte, timeout time.Duration) (icmpReply, bool, error) {
	h, _, err := platform.ProcIcmpCreateFile.Call()
	if h == 0 || h == uintptr(syscall.InvalidHandle) {
		return icmpReply{}, false, err
	}
	defer platform.ProcIcmpCloseHandle.Call(h)
	reply := make([]byte, 256+len(payload))
	dst := binary.LittleEndian.Uint32(ip)
	ms := uint32(timeout / time.Millisecond) // #nosec G115 -- PING_TIMEOUT, at most 10 s
	start := time.Now()
	n, _, callErr := platform.ProcIcmpSendEcho2Ex.Call(h, 0, 0, 0,
		uintptr(p.src4), uintptr(dst),
		uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)),
		uintptr(unsafe.Pointer(&opts)),
		uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), uintptr(ms))
	rtt := time.Since(start)
	// ICMP_ECHO_REPLY starts: Address (4 bytes), Status (4), RoundTripTime (4).
	status := binary.LittleEndian.Uint32(reply[4:8])
	if n == 0 {
		// Some Windows versions report "TTL expired" and "unreachable" as a
		// failed call, with the router's answer still in the buffer.
		if errno, ok := callErr.(syscall.Errno); ok && errno != 0 {
			status = uint32(errno) // #nosec G115 -- a Windows error code, 32 bits
		}
		if _, known := kindFor(status); !known || status == ipSuccess {
			return icmpReply{}, false, nil
		}
	}
	kind, ok := kindFor(status)
	if !ok {
		return icmpReply{}, false, nil
	}
	from := make(net.IP, 4)
	copy(from, reply[0:4])
	if from.Equal(net.IPv4zero) && kind != KindTooBig { // too big for this computer's adapter: no sender
		return icmpReply{}, false, nil
	}
	if kind == KindEcho && !from.Equal(ip) {
		return icmpReply{}, false, nil
	}
	return icmpReply{From: from, RTT: rtt, Kind: kind}, true, nil
}

func (p *Pinger) probe6(ip net.IP, ttl int, timeout time.Duration) (icmpReply, bool, error) {
	h, _, err := platform.ProcIcmp6CreateFile.Call()
	if h == 0 || h == uintptr(syscall.InvalidHandle) {
		return icmpReply{}, false, err
	}
	defer platform.ProcIcmpCloseHandle.Call(h)
	opts := icmpOptions(ttl)
	reply := make([]byte, 256+len(icmpPayload))
	src := p.src6
	dst := sockaddrIn6{Family: syscall.AF_INET6}
	copy(dst.Addr[:], ip)
	ms := uint32(timeout / time.Millisecond) // #nosec G115 -- PING_TIMEOUT, at most 10 s
	start := time.Now()
	n, _, callErr := platform.ProcIcmp6SendEcho2.Call(h, 0, 0, 0,
		uintptr(unsafe.Pointer(&src)), uintptr(unsafe.Pointer(&dst)),
		uintptr(unsafe.Pointer(&icmpPayload[0])), uintptr(len(icmpPayload)),
		uintptr(unsafe.Pointer(&opts)),
		uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), uintptr(ms))
	rtt := time.Since(start)
	// ICMPV6_ECHO_REPLY: a packed IPV6_ADDRESS_EX (port 2, flowinfo 4,
	// address 16 at offset 6, scope 4 = 26 bytes), then Status aligned to
	// offset 28, then RoundTripTime. (.NET's Ping reads it the same way.)
	status := binary.LittleEndian.Uint32(reply[28:32])
	if n == 0 {
		if errno, ok := callErr.(syscall.Errno); ok && errno != 0 {
			status = uint32(errno) // #nosec G115 -- a Windows error code, 32 bits
		}
		if _, known := kindFor(status); !known || status == ipSuccess {
			return icmpReply{}, false, nil
		}
	}
	kind, ok := kindFor(status)
	if !ok {
		return icmpReply{}, false, nil
	}
	from := make(net.IP, 16)
	for i := 0; i < 8; i++ { // sin6_addr is eight USHORTs in network order
		copy(from[2*i:2*i+2], reply[6+2*i:8+2*i])
	}
	if from.Equal(net.IPv6zero) {
		return icmpReply{}, false, nil
	}
	if kind == KindEcho && !from.Equal(ip) {
		return icmpReply{}, false, nil
	}
	return icmpReply{From: from, RTT: rtt, Kind: kind}, true, nil
}

// ---- the route to the internet ----

// mibIPForwardRow is MIB_IPFORWARDROW.
type mibIPForwardRow struct {
	Dest, Mask, Policy, NextHop, IfIndex, Type, Proto, Age, NextHopAS uint32
	Metric1, Metric2, Metric3, Metric4, Metric5                       uint32
}

// DefaultGateway asks Windows which router it would use to reach the
// internet. With iface set, it looks for that adapter's default route.
func DefaultGateway(iface string) net.IP {
	if iface == "" {
		var row mibIPForwardRow
		probe := binary.LittleEndian.Uint32(net.IPv4(8, 8, 8, 8).To4())
		r, _, _ := platform.ProcGetBestRoute.Call(uintptr(probe), 0, uintptr(unsafe.Pointer(&row)))
		if r != 0 || row.NextHop == 0 {
			return nil
		}
		ip := make(net.IP, 4)
		binary.LittleEndian.PutUint32(ip, row.NextHop)
		return ip
	}
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return nil
	}
	var size uint32
	platform.ProcGetIpForwardTable.Call(0, uintptr(unsafe.Pointer(&size)), 0)
	if size == 0 {
		return nil
	}
	buf := make([]byte, size+1024)
	size = uint32(len(buf)) // #nosec G115 -- a small fixed buffer
	if r, _, _ := platform.ProcGetIpForwardTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 1); r != 0 {
		return nil
	}
	n := binary.LittleEndian.Uint32(buf[0:4])
	rowSize := unsafe.Sizeof(mibIPForwardRow{})
	var routes []mibIPForwardRow
	for i := uint32(0); i < n; i++ {
		off := 4 + uintptr(i)*rowSize
		if off+rowSize > uintptr(len(buf)) {
			break
		}
		row := *(*mibIPForwardRow)(unsafe.Pointer(&buf[off]))
		if row.Dest == 0 && row.Mask == 0 && row.NextHop != 0 && int(row.IfIndex) == ifc.Index {
			routes = append(routes, row)
		}
	}
	if len(routes) == 0 {
		return nil
	}
	sort.Slice(routes, func(a, b int) bool { return routes[a].Metric1 < routes[b].Metric1 })
	ip := make(net.IP, 4)
	binary.LittleEndian.PutUint32(ip, routes[0].NextHop)
	return ip
}

// IsNoRawSocket: Windows needs no special rights to ping.
func IsNoRawSocket(error) bool { return false }

// CanTrace is true: Windows' ICMP API needs no special rights to trace.
func (p *Pinger) CanTrace() bool { return true }
