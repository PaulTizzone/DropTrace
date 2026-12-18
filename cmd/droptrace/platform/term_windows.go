// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

var procSetConsoleMode = ModKernel32.NewProc("SetConsoleMode")

// WithoutEchoOn runs read with the console input in's echo off (for typing a
// password), writing the Enter that wasn't echoed to out, or just runs it
// when in isn't a console.
func WithoutEchoOn(in *os.File, out io.Writer, read func() (string, error)) (string, error) {
	h := syscall.Handle(in.Fd())
	var mode uint32
	if err := syscall.GetConsoleMode(h, &mode); err != nil {
		return read()
	}
	procSetConsoleMode.Call(uintptr(h), uintptr(mode&^0x4)) // ENABLE_ECHO_INPUT off
	defer procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	s, err := read()
	fmt.Fprintln(out) // the Enter that wasn't echoed
	return s, err
}

// OpenTerminal opens the console, so install can ask a question when
// someone's at one. With no console (RMM, a scheduled task), or standard
// input not the console (ssh without -t gives a hidden console nobody can
// type in, #84), it says so with ok false.
func OpenTerminal() (in *os.File, out io.Writer, closeIt func(), ok bool) {
	var stdinMode uint32
	if syscall.GetConsoleMode(syscall.Handle(os.Stdin.Fd()), &stdinMode) != nil {
		return nil, nil, nil, false
	}
	ci, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, nil, false
	}
	var mode uint32
	if syscall.GetConsoleMode(syscall.Handle(ci.Fd()), &mode) != nil {
		ci.Close()
		return nil, nil, nil, false
	}
	co, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		ci.Close()
		return nil, nil, nil, false
	}
	return ci, co, func() { ci.Close(); co.Close() }, true
}
