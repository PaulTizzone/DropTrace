// SPDX-License-Identifier: GPL-3.0-or-later

package netprobe

import (
	"net"
	"syscall"
	"time"
)

// bindToInterface makes a socket send only through one interface (INTERFACE=).
func bindToInterface(fd int, iface string) error {
	return syscall.SetsockoptString(fd, syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
}

// IfaceDialer is a dialer for the DNS, TCP and public IP checks that goes out
// through INTERFACE, like the pings, so a verdict never compares two
// different connections. Empty iface: the default route.
func IfaceDialer(iface, network string, timeout time.Duration) *net.Dialer {
	d := &net.Dialer{Timeout: timeout}
	if iface != "" {
		d.Control = func(_, _ string, c syscall.RawConn) error {
			var err error
			if cerr := c.Control(func(fd uintptr) { err = bindToInterface(int(fd), iface) }); cerr != nil {
				return cerr
			}
			return err
		}
	}
	return d
}
