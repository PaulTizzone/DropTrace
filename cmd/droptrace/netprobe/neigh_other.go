// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows

package netprobe

import (
	"net"
)

// RouterMAC: the programs don't run here, so there's no network to check.
func RouterMAC(net.IP) string { return "" }

// FreshRouterMAC: the same.
func FreshRouterMAC(net.IP) (mac string, known bool) { return "", true }
