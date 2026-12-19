// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows && !js

package netprobe

import "net"

// No don't-fragment pings here: the path MTU test (#105) is for Linux and
// Windows.

const canSetNoFragment = false

func setNoFragment(net.PacketConn, int) int { return -1 }
