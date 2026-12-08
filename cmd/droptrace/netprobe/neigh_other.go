//go:build !linux && !windows

package netprobe

import (
	"net"
)

// RouterMAC: the programs don't run here, so there's no network to check.
func RouterMAC(net.IP) string { return "" }
