// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows

package main

// Automatic updates work on Linux and Windows only (update_auto.go).
func syncAutoUpdate() {}
