//go:build !linux && !windows

package main

import "net"

// routerMAC: the programs don't run here, so there's no network to check.
func routerMAC(net.IP) string { return "" }
