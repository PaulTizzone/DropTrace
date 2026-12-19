// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"errors"
	"syscall"
)

// winsockErr is a few words for the Winsock errors a check meets, by number:
// Windows words its own messages in the system's language.
func winsockErr(err error) string {
	var no syscall.Errno
	if !errors.As(err, &no) {
		return ""
	}
	switch no {
	case 10061: // WSAECONNREFUSED
		return "connection refused"
	case 10054: // WSAECONNRESET
		return "connection reset"
	case 10053: // WSAECONNABORTED
		return "connection aborted"
	case 10060: // WSAETIMEDOUT
		return "timed out"
	case 10051: // WSAENETUNREACH
		return "network unreachable"
	case 10065: // WSAEHOSTUNREACH
		return "host unreachable"
	}
	return ""
}
