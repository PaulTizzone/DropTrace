//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

var procSetConsoleMode = modKernel32.NewProc("SetConsoleMode")

// withoutEcho runs read with the console's echo off (for typing a password),
// or just runs it when standard input isn't a console.
func withoutEcho(read func() (string, error)) (string, error) {
	h := syscall.Handle(os.Stdin.Fd())
	var mode uint32
	if err := syscall.GetConsoleMode(h, &mode); err != nil {
		return read()
	}
	procSetConsoleMode.Call(uintptr(h), uintptr(mode&^0x4)) // ENABLE_ECHO_INPUT off
	defer procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	s, err := read()
	fmt.Println() // the Enter that wasn't echoed
	return s, err
}
