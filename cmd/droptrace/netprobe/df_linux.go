// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package netprobe

import (
	"net"
	"syscall"
)

// Don't-fragment pings for the path MTU test (#105).

const canSetNoFragment = true

// setNoFragment sets an IPv4 socket's don't-fragment mode: IP_PMTUDISC_PROBE
// (set the flag, ignore the path MTU the system has learnt, refuse to send
// what's too big for the adapter) when mode is -1, or back to mode. It
// returns the mode it replaced (-1 when it couldn't be read).
func setNoFragment(conn net.PacketConn, mode int) int {
	was := -1
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return was
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return was
	}
	rc.Control(func(fd uintptr) {
		if mode < 0 {
			if v, err := syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MTU_DISCOVER); err == nil {
				was = v
			}
			mode = syscall.IP_PMTUDISC_PROBE
		}
		syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MTU_DISCOVER, mode)
	})
	return was
}
