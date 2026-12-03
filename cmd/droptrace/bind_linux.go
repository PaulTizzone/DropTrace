package main

import "syscall"

// bindToInterface makes a socket send only through one interface (INTERFACE=).
func bindToInterface(fd int, iface string) error {
	return syscall.SetsockoptString(fd, syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
}
