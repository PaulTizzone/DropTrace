// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !linux

package netprobe

import (
	"fmt"
	"net"
	"time"
)

// bindToInterface: INTERFACE isn't supported here yet (macOS support is to come).
func bindToInterface(fd int, iface string) error {
	return fmt.Errorf("INTERFACE isn't supported on this system yet")
}

// IfaceDialer: the default route (INTERFACE isn't supported here yet).
func IfaceDialer(iface, network string, timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout}
}
