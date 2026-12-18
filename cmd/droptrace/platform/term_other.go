// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows

package platform

import (
	"io"
	"os"
)

// WithoutEchoOn: the programs don't run here (only the scripts do), so the
// typed password is read as it is.
func WithoutEchoOn(_ *os.File, _ io.Writer, read func() (string, error)) (string, error) {
	return read()
}

// OpenTerminal: nothing is installed here, so there's nothing to ask.
func OpenTerminal() (in *os.File, out io.Writer, closeIt func(), ok bool) {
	return nil, nil, nil, false
}
