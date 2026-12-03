//go:build !windows && !linux

package main

import "fmt"

// bindToInterface: INTERFACE isn't supported here yet (macOS support is to come).
func bindToInterface(fd int, iface string) error {
	return fmt.Errorf("INTERFACE isn't supported on this system yet")
}
