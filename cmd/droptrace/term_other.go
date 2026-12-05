//go:build !linux && !windows

package main

// withoutEcho: the programs don't run here (only the scripts do), so the
// typed password is read as it is.
func withoutEcho(read func() (string, error)) (string, error) { return read() }
