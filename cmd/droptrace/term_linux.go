//go:build linux

package main

import (
	"io"
	"os"
	"syscall"
	"unsafe"
)

// withoutEcho runs read with the terminal's echo off (for typing a password),
// or just runs it when standard input isn't a terminal.
func withoutEcho(read func() (string, error)) (string, error) {
	return withoutEchoOn(os.Stdin, os.Stdout, read)
}

// withoutEchoOn is withoutEcho for the terminal in (out isn't needed here:
// ECHONL still shows the Enter).
func withoutEchoOn(in *os.File, _ io.Writer, read func() (string, error)) (string, error) {
	fd := in.Fd()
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

func isTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&t)))
	return e == 0
}

// openTerminal opens the controlling terminal, so install can ask a question
// even when its standard input is the script (`curl ... | sh`). With no
// terminal (RMM, cloud-init, Ansible, a container) it says so with ok false.
func openTerminal() (in *os.File, out io.Writer, closeIt func(), ok bool) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, nil, false
	}
	if !isTerminal(f) {
		f.Close()
		return nil, nil, nil, false
	}
	return f, f, func() { f.Close() }, true
}
