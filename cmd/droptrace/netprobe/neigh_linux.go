// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package netprobe

import (
	"net"
	"os"
	"strings"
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
