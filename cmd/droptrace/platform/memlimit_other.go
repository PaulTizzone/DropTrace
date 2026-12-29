// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package platform

// LimitMemory is for Linux containers (memlimit_linux.go).
func LimitMemory() {}
