// SPDX-License-Identifier: GPL-3.0-or-later

//go:build js

// The browser build: only the configurator runs there (../configurator_js.go),
// so the parts that need the operating system are stand-ins that say so.

package platform

import (
	"errors"
)

var ErrBrowser = errors.New("not available in the browser")

func DiskSpace(dir string) (free, total int64, err error) { return 0, 0, ErrBrowser }
