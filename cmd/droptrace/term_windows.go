//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

var procSetConsoleMode = modKernel32.NewProc("SetConsoleMode")

// withoutEcho runs read with the console's echo off (for typing a password),
// or just runs it when standard input isn't a console.
func withoutEcho(read func() (string, error)) (string, error) {
	return withoutEchoOn(os.Stdin, os.Stdout, read)
}

// withoutEchoOn is withoutEcho for the console input in, writing the Enter
// that wasn't echoed to out.
func withoutEchoOn(in *os.File, out io.Writer, read func() (string, error)) (string, error) {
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

// openTerminal opens the console, so install can ask a question when
// someone's at one. With no console (RMM, a scheduled task) it says so with
// ok false.
func openTerminal() (in *os.File, out io.Writer, closeIt func(), ok bool) {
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
