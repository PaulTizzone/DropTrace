// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !js

package netprobe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// Raw-socket ping engine for Linux (and, later, macOS). Raw sockets need
// root or the CAP_NET_RAW capability (which Docker and LXC containers give
// root). Without them (user mode, or a container run as another user) it
// falls back to unprivileged "ping sockets" (SOCK_DGRAM ICMP, allowed by
// net.ipv4.ping_group_range on most distros). Those never read the "time
// exceeded" replies themselves; on Linux the kernel queues them on the
// socket's error queue instead (errqueue_linux.go), so traceroutes and hop
// monitoring still work (#110). Windows uses icmp_windows.go.

type pendingKey struct {
	v6  bool
	seq uint16
}

type pendingProbe struct {
	dst   net.IP // where it was sent: a reply must be from it, or quote it
	sent  time.Time
	ch    chan icmpReply
	token [8]byte // random, in the payload: an echo reply must carry it back
}

type Pinger struct {
	conn4, conn6 net.PacketConn
	dgram        bool // unprivileged ping sockets: the kernel picks the echo ID
	traces       bool // "time exceeded" replies reach it: raw sockets, or ping sockets with an error queue
	id           uint16
	sendMu       sync.Mutex
	mu           sync.Mutex
	seq          uint16
	pending      map[pendingKey]*pendingProbe
}

// IsNoRawSocket says NewPinger failed for lack of rights.
func IsNoRawSocket(err error) bool { return errors.Is(err, errNoRawSocket) }

var errNoRawSocket = errors.New("can't open an ICMP socket: run as root or with the CAP_NET_RAW capability (in Docker as root, don't drop NET_RAW), or let this user's group use ping sockets (sysctl net.ipv4.ping_group_range; with Docker's host networking, the host's)")

func NewPinger(iface string, want6 bool) (*Pinger, error) {
	// A random echo ID rather than the PID: in a container the PID is often 1,
	// which another pinger on the host may use too.
	var idb [2]byte
	rand.Read(idb[:])
	p := &Pinger{id: binary.BigEndian.Uint16(idb[:]), pending: map[pendingKey]*pendingProbe{}}
	lc := net.ListenConfig{Control: func(network, address string, c syscall.RawConn) error {
		if iface == "" {
			return nil
		}
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = bindToInterface(int(fd), iface)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	c4, err := lc.ListenPacket(context.Background(), "ip4:icmp", "0.0.0.0")
	p.traces = err == nil
	if err != nil {
		if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EACCES) {
			return nil, fmt.Errorf("opening ICMP socket: %v", err)
		}
		d4, recverr, derr := pingSocket(false, iface)
		if derr != nil {
			return nil, errNoRawSocket
		}
		c4, p.dgram, p.traces = d4, true, recverr
	}
	p.conn4 = c4
	go p.reader(p.conn4, false)
	if want6 {
		var c6 net.PacketConn
		var err error
		if p.dgram {
			c6, _, err = pingSocket(true, iface)
		} else {
			c6, err = lc.ListenPacket(context.Background(), "ip6:ipv6-icmp", "::")
		}
		if err == nil {
			p.conn6 = c6
			go p.reader(p.conn6, true)
		}
	}
	return p, nil
}

// pingSocket opens an unprivileged ICMP "ping socket", with its error queue
// on where the system has one (recverr).
func pingSocket(v6 bool, iface string) (conn net.PacketConn, recverr bool, err error) {
	fam, proto := syscall.AF_INET, syscall.IPPROTO_ICMP
	if v6 {
		fam, proto = syscall.AF_INET6, syscall.IPPROTO_ICMPV6
	}
	fd, err := syscall.Socket(fam, syscall.SOCK_DGRAM, proto)
	if err != nil {
		return nil, false, err
	}
	syscall.CloseOnExec(fd)
	if iface != "" {
		if err := bindToInterface(fd, iface); err != nil {
			syscall.Close(fd)
			return nil, false, err
		}
	}
	recverr = setRecvErr(fd, v6)
	f := os.NewFile(uintptr(fd), "icmp")
	defer f.Close()
	conn, err = net.FilePacketConn(f)
	return conn, recverr, err
}

// CanTrace says traceroutes and hop monitoring work: the "time exceeded"
// replies reach this pinger.
func (p *Pinger) CanTrace() bool { return p.traces }

func (p *Pinger) Has6() bool { return p.conn6 != nil }

func (p *Pinger) Close() {
	if p.conn4 != nil {
		p.conn4.Close()
	}
	if p.conn6 != nil {
		p.conn6.Close()
	}
}

func icmpChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + sum>>16
	}
	return ^uint16(sum)
}

// Probe sends one echo request to ip with the given TTL (0 = normal) and waits
// up to timeout for any answer that matches it.
func (p *Pinger) Probe(ip net.IP, ttl int, timeout time.Duration) (icmpReply, bool, error) {
	return p.probe(ip, ttl, 0, timeout)
}

// ProbeDF sends one IPv4 echo request of size bytes (the whole packet, as an
// MTU is counted) with don't-fragment set, for the path MTU test. A packet
// too big for this computer's own adapter isn't sent: errTooBigHere.
func (p *Pinger) ProbeDF(ip net.IP, size int, timeout time.Duration) (icmpReply, bool, error) {
	if ip.To4() == nil {
		return icmpReply{}, false, errors.New("the path MTU test is IPv4 only")
	}
	if !canSetNoFragment {
		return icmpReply{}, false, errors.New("the path MTU test isn't available on this system")
	}
	return p.probe(ip.To4(), 0, size, timeout)
}

// probe sends an echo request: a small one, or with size set, one of that
// many bytes with don't-fragment set (IPv4 only).
func (p *Pinger) probe(ip net.IP, ttl, size int, timeout time.Duration) (icmpReply, bool, error) {
	v6 := ip.To4() == nil
	conn := p.conn4
	if v6 {
		conn = p.conn6
	}
	if conn == nil {
		return icmpReply{}, false, errors.New("IPv6 isn't available on this machine")
	}
	pp := &pendingProbe{dst: ip, ch: make(chan icmpReply, 1)}
	rand.Read(pp.token[:])
	p.mu.Lock()
	var key pendingKey
	for i := 0; i < 65536; i++ { // find a free sequence number
		p.seq++
		key = pendingKey{v6, p.seq}
		if _, used := p.pending[key]; !used {
			break
		}
	}
	p.pending[key] = pp
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, key)
		p.mu.Unlock()
	}()

	n := 8 + 24
	if size > 0 {
		n = max(size-20, n) // the IPv4 header is 20 bytes
	}
	msg := make([]byte, n)
	if v6 {
		msg[0] = 128
	} else {
		msg[0] = 8
	}
	binary.BigEndian.PutUint16(msg[4:], p.id)
	binary.BigEndian.PutUint16(msg[6:], key.seq)
	copy(msg[8:], pp.token[:])
	for i := 16; i < len(msg); {
		i += copy(msg[i:], "droptrace-probe!")
	}
	if !v6 { // the kernel fills in the ICMPv6 checksum itself
		binary.BigEndian.PutUint16(msg[2:], icmpChecksum(msg))
	}

	p.sendMu.Lock()
	if ttl > 0 {
		setHopLimit(conn, v6, ttl)
	}
	was := -1
	if size > 0 {
		was = setNoFragment(conn, -1)
	}
	p.mu.Lock() // the reader takes the send time under the same lock
	pp.sent = time.Now()
	p.mu.Unlock()
	var to net.Addr = &net.IPAddr{IP: ip}
	if p.dgram {
		to = &net.UDPAddr{IP: ip}
	}
	_, err := conn.WriteTo(msg, to)
	if ttl > 0 {
		setHopLimit(conn, v6, 64)
	}
	if size > 0 {
		setNoFragment(conn, was)
	}
	p.sendMu.Unlock()
	if err != nil {
		if size > 0 && errors.Is(err, syscall.EMSGSIZE) {
			return icmpReply{}, false, errTooBigHere
		}
		return icmpReply{}, false, err
	}
	select {
	case r := <-pp.ch:
		return r, true, nil
	case <-time.After(timeout):
		return icmpReply{}, false, nil
	}
}

func setHopLimit(conn net.PacketConn, v6 bool, ttl int) {
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return
	}
	rc.Control(func(fd uintptr) {
		if v6 {
			syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_UNICAST_HOPS, ttl)
		} else {
			syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TTL, ttl)
		}
	})
}

// reader reads a socket's answers until it's closed: through the error
// queue as well for a ping socket that has one.
func (p *Pinger) reader(conn net.PacketConn, v6 bool) {
	if p.dgram && p.traces {
		if sc, ok := conn.(syscall.Conn); ok {
			if rc, err := sc.SyscallConn(); err == nil {
				p.readDgram(rc, v6)
				return
			}
		}
	}
	p.readLoop(conn, v6)
}

func (p *Pinger) readLoop(conn net.PacketConn, v6 bool) {
	buf := make([]byte, 1600)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		var from net.IP
		switch a := addr.(type) {
		case *net.IPAddr:
			from = a.IP
		case *net.UDPAddr:
			from = a.IP
		}
		p.packet(buf[:n], from, v6, time.Now())
	}
}

// readDgram reads a ping socket with an error queue: the queued "time
// exceeded" and "unreachable" replies first, then the echo replies.
func (p *Pinger) readDgram(rc syscall.RawConn, v6 bool) {
	buf, oob := make([]byte, 1600), make([]byte, 512)
	for {
		err := rc.Read(func(fd uintptr) bool {
			for {
				q, ok, empty := recvErrQueue(int(fd), buf, oob, v6)
				if empty {
					break
				}
				if ok {
					p.deliver(v6, q.kind, q.from, q.dst, q.inner, q.mtu, time.Now())
				}
			}
			n, sa, err := syscall.Recvfrom(int(fd), buf, syscall.MSG_DONTWAIT)
			switch {
			case err == nil:
				var from net.IP
				switch a := sa.(type) {
				case *syscall.SockaddrInet4:
					from = net.IP(append([]byte(nil), a.Addr[:]...))
				case *syscall.SockaddrInet6:
					from = net.IP(append([]byte(nil), a.Addr[:]...))
				}
				p.packet(buf[:n], from, v6, time.Now())
				return true
			case errors.Is(err, syscall.EAGAIN):
				return false // wait for more
			default:
				return true // an error the kernel reports once (its detail is on the queue)
			}
		})
		if err != nil {
			return // closed
		}
	}
}

// packet reads one ICMP message from a socket.
func (p *Pinger) packet(b []byte, from net.IP, v6 bool, now time.Time) {
	if len(b) < 8 {
		return
	}
	// On some systems the IPv4 header is still attached.
	if !v6 && b[0]>>4 == 4 && len(b) >= 20 {
		ihl := int(b[0]&0x0f) * 4
		if len(b) >= ihl+8 {
			b = b[ihl:]
		}
	}
	typ := b[0]
	var inner, quotedDst []byte
	var kind ReplyKind
	mtu := 0
	switch {
	case !v6 && typ == 0, v6 && typ == 129:
		inner, kind = b, KindEcho
	case !v6 && typ == 11, v6 && typ == 3:
		kind = KindTimeExceeded
	case !v6 && typ == 3 && b[1] == 4: // fragmentation needed, with the next hop's MTU
		kind, mtu = KindTooBig, int(binary.BigEndian.Uint16(b[6:8]))
	case !v6 && typ == 3, v6 && typ == 1:
		kind = KindUnreachable
	default:
		return
	}
	if kind != KindEcho { // the original packet's headers are quoted after 8 bytes
		q := b[8:]
		if v6 {
			if len(q) < 48 {
				return
			}
			quotedDst, inner = q[24:40], q[40:]
		} else {
			if len(q) < 28 {
				return
			}
			ihl := int(q[0]&0x0f) * 4
			if ihl < 20 || len(q) < ihl+8 {
				return
			}
			quotedDst, inner = q[16:20], q[ihl:]
		}
	}
	p.deliver(v6, kind, from, quotedDst, inner, mtu, now)
}

// deliver hands an answer to the probe waiting for it. inner is the echo it
// answers (the reply itself, or the request quoted in an error); quotedDst is
// where that request was sent (errors only); mtu is the next hop's MTU a
// "fragmentation needed" answer gave.
func (p *Pinger) deliver(v6 bool, kind ReplyKind, from, quotedDst net.IP, inner []byte, mtu int, now time.Time) {
	if len(inner) < 8 {
		return
	}
	if kind != KindEcho && ((v6 && inner[0] != 128) || (!v6 && inner[0] != 8)) {
		return // an error about something other than an echo request
	}
	if !p.dgram && binary.BigEndian.Uint16(inner[4:]) != p.id { // a ping socket only gets its own
		return
	}
	seq := binary.BigEndian.Uint16(inner[6:])
	p.mu.Lock()
	pp := p.pending[pendingKey{v6, seq}]
	var sent time.Time
	if pp != nil {
		sent = pp.sent
	}
	p.mu.Unlock()
	// The echo reply must come from the address pinged; an error (time
	// exceeded, unreachable) must quote a packet that was sent to it.
	// An echo reply also carries back the random token sent with it, so
	// one can't be forged by guessing the ID and sequence number.
	if pp == nil || sent.IsZero() || (kind == KindEcho && (!from.Equal(pp.dst) || len(inner) < 16 || !bytes.Equal(inner[8:16], pp.token[:]))) ||
		(kind != KindEcho && !quotedDst.Equal(pp.dst)) {
		return
	}
	select {
	case pp.ch <- icmpReply{From: from, RTT: now.Sub(sent), Kind: kind, MTU: mtu}:
	default:
	}
}

// DefaultGateway reads the IPv4 default route from /proc/net/route.
func DefaultGateway(iface string) net.IP {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil
	}
	type route struct {
		gw     net.IP
		metric int
	}
	var routes []route
	for i, line := range human.SplitLines(string(data)) {
		if i == 0 {
			continue
		}
		f := human.FieldsOf(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		if iface != "" && f[0] != iface {
			continue
		}
		var g uint32
		if _, err := fmt.Sscanf(f[2], "%X", &g); err != nil || g == 0 {
			continue
		}
		ip := make(net.IP, 4)
		binary.LittleEndian.PutUint32(ip, g)
		m := 0
		fmt.Sscanf(f[6], "%d", &m)
		routes = append(routes, route{ip, m})
	}
	sort.Slice(routes, func(a, b int) bool { return routes[a].metric < routes[b].metric })
	if len(routes) == 0 {
		return nil
	}
	return routes[0].gw
}
