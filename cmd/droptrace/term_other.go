//go:build !linux && !windows

package main

import (
	"io"
	"os"
)

// withoutEcho: the programs don't run here (only the scripts do), so the
// typed password is read as it is.
func withoutEcho(read func() (string, error)) (string, error) { return read() }

func withoutEchoOn(_ *os.File, _ io.Writer, read func() (string, error)) (string, error) {
	return read()
}

// openTerminal: nothing is installed here, so there's nothing to ask.
func openTerminal() (in *os.File, out io.Writer, closeIt func(), ok bool) {
	return nil, nil, nil, false
}
