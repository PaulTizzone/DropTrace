// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !(linux && gui && cgo)

package about

// HasGUI: builds without the desktop app are the CLI and server editions,
// and macOS for now. The Linux desktop app is built with -tags gui.
const HasGUI = false
