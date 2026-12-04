//go:build !windows && !linux

package main

import (
	"fmt"
	"net"
	"time"
)

// bindToInterface: INTERFACE isn't supported here yet (macOS support is to come).
func bindToInterface(fd int, iface string) error {
	return fmt.Errorf("INTERFACE isn't supported on this system yet")
}

// ifaceDialer: the default route (INTERFACE isn't supported here yet).
func ifaceDialer(iface, network string, timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout}
}
