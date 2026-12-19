// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows && !js

package netprobe

import "net"

// Ping sockets elsewhere (macOS) have no error queue: no traceroutes
// without rights.

func setRecvErr(int, bool) bool { return false }

type queuedError struct {
	kind  ReplyKind
	from  net.IP
	dst   net.IP
	inner []byte
	mtu   int
}

func recvErrQueue(int, []byte, []byte, bool) (q queuedError, ok, empty bool) { return q, false, true }
