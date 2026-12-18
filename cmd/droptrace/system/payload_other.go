// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package system

import (
	"errors"
)

// ReadPending is Windows only: the Linux app sends its payloads on stdin.
func ReadPending(string) ([]byte, error) {
	return nil, errors.New("payload files are only used on Windows")
}
