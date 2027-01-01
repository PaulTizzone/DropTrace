// SPDX-License-Identifier: GPL-3.0-or-later

//go:build js

package platform

import "os"

// The browser build writes no logs (platform_js.go).

func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag, perm)
}

func CheckLogFolder(dir string) error { return nil }

// ChangedBy can't tell who's using the browser build.
func ChangedBy() string { return "" }

func MadeByAdmin(*os.File) bool { return false }
