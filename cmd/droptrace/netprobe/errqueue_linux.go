// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package netprobe

import (
	"encoding/binary"
	"net"
	"syscall"
)

// Traceroutes through unprivileged ping sockets (#110). A ping socket never
// reads the "time exceeded" and "unreachable" replies itself, but with
// IP_RECVERR (IPV6_RECVERR) on, the kernel queues each one that answers its
// echoes on the socket's error queue, with the router that sent it (the
// "offender"): how iputils' ping reports them without rights. So
// traceroutes and hop monitoring work in user mode and in a container
// that doesn't run as root.

// setRecvErr turns the error queue on for a ping socket.
func setRecvErr(fd int, v6 bool) bool {
	if v6 {
		return syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_RECVERR, 1) == nil
	}
	return syscall.SetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_RECVERR, 1) == nil
}

// queuedError is one ICMP error from a socket's error queue.
type queuedError struct {
	kind  ReplyKind
	from  net.IP // the router that answered
	dst   net.IP // where the echo it answers was sent
	inner []byte // that echo, as quoted back: type, code, checksum, ID, sequence...
	mtu   int    // the next hop's MTU, from a "fragmentation needed" answer
}

// recvErrQueue takes one entry off fd's error queue. empty says there was
// none; ok says it was an ICMP error this package reads.
func recvErrQueue(fd int, buf, oob []byte, v6 bool) (q queuedError, ok, empty bool) {
	n, oobn, _, name, err := syscall.Recvmsg(fd, buf, oob, syscall.MSG_ERRQUEUE|syscall.MSG_DONTWAIT)
	if err != nil {
		return q, false, true
	}
	var dst net.IP
	switch a := name.(type) {
	case *syscall.SockaddrInet4:
		dst = net.IP(append([]byte(nil), a.Addr[:]...))
	case *syscall.SockaddrInet6:
		dst = net.IP(append([]byte(nil), a.Addr[:]...))
	}
	q, ok = parseErrQueue(buf[:n], oob[:oobn], dst, v6)
	return q, ok, false
}

// sock_extended_err: errno (4), origin, type, code, pad (1 each), info,
// data (4 each); then the offender's sockaddr.
const (
	extErrLen      = 16
	eeOriginICMP   = 2
	eeOriginICMPv6 = 3
)

// parseErrQueue reads an error queue entry: the quoted echo (payload), its
// control messages and where it was sent.
func parseErrQueue(payload, oob []byte, dst net.IP, v6 bool) (queuedError, bool) {
	q := queuedError{dst: dst, inner: append([]byte(nil), payload...)}
	if dst == nil || len(q.inner) < 8 {
		return q, false
	}
	cmsgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return q, false
	}
	for _, m := range cmsgs {
		d := m.Data
		switch {
		case !v6 && m.Header.Level == syscall.IPPROTO_IP && m.Header.Type == syscall.IP_RECVERR:
		case v6 && m.Header.Level == syscall.IPPROTO_IPV6 && m.Header.Type == syscall.IPV6_RECVERR:
		default:
			continue
		}
		if len(d) < extErrLen+4 {
			continue
		}
		origin, typ, code := d[4], d[5], d[6]
		switch {
		case !v6 && origin == eeOriginICMP && typ == 11, v6 && origin == eeOriginICMPv6 && typ == 3:
			q.kind = KindTimeExceeded
		case !v6 && origin == eeOriginICMP && typ == 3 && code == 4: // fragmentation needed: ee_info is the MTU
			q.kind, q.mtu = KindTooBig, int(binary.NativeEndian.Uint32(d[8:12]))
		case !v6 && origin == eeOriginICMP && typ == 3, v6 && origin == eeOriginICMPv6 && typ == 1:
			q.kind = KindUnreachable
		default:
			continue // a local error (a full send buffer, a packet too big), not an answer
		}
		sa := d[extErrLen:]
		switch fam := binary.NativeEndian.Uint16(sa[0:2]); {
		case fam == syscall.AF_INET && !v6 && len(sa) >= 8:
			q.from = net.IP(append([]byte(nil), sa[4:8]...))
		case fam == syscall.AF_INET6 && v6 && len(sa) >= 24:
			q.from = net.IP(append([]byte(nil), sa[8:24]...))
		default:
			continue
		}
		return q, true
	}
	return q, false
}
