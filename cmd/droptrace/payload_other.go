//go:build !windows

package main

import "errors"

// readPending is Windows only: the Linux app sends its payloads on stdin.
func readPending(string) ([]byte, error) {
	return nil, errors.New("payload files are only used on Windows")
}
