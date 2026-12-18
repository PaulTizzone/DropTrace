// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"net"
	"strings"
	"time"
)

// IfaceDialer is a dialer for the DNS, TCP and public IP checks that goes out
// through INTERFACE, like the pings (which use the adapter's address as their
// source), so a verdict never compares two different connections. Windows
// picks the adapter from the source address. Empty iface: the default route.
func IfaceDialer(iface, network string, timeout time.Duration) *net.Dialer {
	d := &net.Dialer{Timeout: timeout}
	if iface == "" {
		return d
	}
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return d
	}
	addrs, _ := ifc.Addrs()
	want6 := strings.HasSuffix(network, "6")
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || (n.IP.To4() == nil) != want6 || (want6 && !n.IP.IsGlobalUnicast()) {
			continue
		}
		if strings.HasPrefix(network, "udp") {
			d.LocalAddr = &net.UDPAddr{IP: n.IP}
		} else {
			d.LocalAddr = &net.TCPAddr{IP: n.IP}
		}
		break
	}
	return d
}
