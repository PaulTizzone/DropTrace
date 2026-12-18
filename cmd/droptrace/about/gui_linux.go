// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && gui && cgo

package about

// HasGUI: the Linux desktop app is built with -tags gui (CGO_ENABLED=1) on a
// machine with the development packages for GTK 3, WebKitGTK 4.1 and Ayatana
// AppIndicator (docs/building.md).
const HasGUI = true
