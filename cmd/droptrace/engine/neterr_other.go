// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package engine

// winsockErr is for Windows: elsewhere the system's own words are used.
func winsockErr(error) string { return "" }
