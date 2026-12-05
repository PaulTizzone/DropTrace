//go:build linux

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// withoutEcho runs read with the terminal's echo off (for typing a password),
// or just runs it when standard input isn't a terminal.
func withoutEcho(read func() (string, error)) (string, error) {
	fd := os.Stdin.Fd()
	var t syscall.Termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&t))); e != 0 {
		return read()
	}
	off := t
	off.Lflag &^= syscall.ECHO
	off.Lflag |= syscall.ICANON | syscall.ECHONL
	syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&off)))
	defer syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&t)))
	return read()
}
