// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && cgo && (gui || viewergui)

package main

import "runtime"

// GTK must stay on the main thread: the desktop app (-tags gui) and the
// Viewer's own window (-tags viewergui).
func init() { runtime.LockOSThread() }
