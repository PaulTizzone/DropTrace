// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package netprobe

import (
	"encoding/binary"
	"net"
	"os"
	"strings"
	"syscall"
)

// RouterMAC is the hardware (MAC) address the kernel's ARP table holds for
// ip, or "" when it has none (no reply yet, a VPN or PPP link with no ARP).
func RouterMAC(ip net.IP) string {
	b, err := os.ReadFile("/proc/net/arp")
	if err != nil {
		return ""
	}
	return arpTableMAC(string(b), ip)
}

// arpTableMAC finds ip in /proc/net/arp's text:
// "IP address  HW type  Flags  HW address  Mask  Device".
func arpTableMAC(table string, ip net.IP) string {
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !ip.Equal(net.ParseIP(f[0])) {
			continue
		}
		if f[2] == "0x0" { // incomplete: asked, no answer
			continue
		}
		if mac := NormalMAC(f[3]); mac != "" {
			return mac
		}
	}
	return ""
}

// FreshRouterMAC is RouterMAC, but only while the kernel counts the entry as
// confirmed: the router answered for it in the last minute or so, whether or
// not it answers pings. An older entry may be from the network the computer
// was on before (#118). known is false when the kernel can't be asked, and
// then the caller needs another sign that the router is there.
func FreshRouterMAC(ip net.IP) (mac string, known bool) {
	ip4 := ip.To4()
	if ip4 == nil {
		return "", true
	}
	b, err := syscall.NetlinkRIB(syscall.RTM_GETNEIGH, syscall.AF_INET)
	if err != nil {
		return "", false
	}
	msgs, err := syscall.ParseNetlinkMessage(b)
	if err != nil {
		return "", false
	}
	for _, m := range msgs {
		if m.Header.Type == syscall.RTM_NEWNEIGH {
			if mac := neighMAC(m.Data, ip4); mac != "" {
				return mac, true
			}
		}
	}
	return "", true
}

// Neighbour states that are sure (linux/neighbour.h).
const (
	nudReachable = 0x02
	nudPermanent = 0x80
)

// neighMAC reads one ndmsg and its attributes: the MAC address of ip4, when
// it's this entry and confirmed.
func neighMAC(b []byte, ip4 net.IP) string {
	const ndmsgLen, ndaDst, ndaLladdr = 12, 1, 2
	if len(b) < ndmsgLen || binary.NativeEndian.Uint16(b[8:])&(nudReachable|nudPermanent) == 0 {
		return ""
	}
	match, mac := false, ""
	for b = b[ndmsgLen:]; len(b) >= 4; {
		n, typ := int(binary.NativeEndian.Uint16(b)), binary.NativeEndian.Uint16(b[2:])
		if n < 4 || n > len(b) {
			break
		}
		switch v := b[4:n]; typ {
		case ndaDst:
			match = net.IP(v).Equal(ip4)
		case ndaLladdr:
			mac = NormalMAC(net.HardwareAddr(v).String())
		}
		b = b[min((n+3)&^3, len(b)):]
	}
	if !match {
		return ""
	}
	return mac
}
