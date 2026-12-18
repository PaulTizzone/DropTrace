// SPDX-License-Identifier: GPL-3.0-or-later

package about

// HasGUI: on Windows the desktop app (tray icon, dashboard window, Settings
// page) is plain Go calling Windows directly, so it's part of every build:
// the MSI ships droptrace.exe (CLI and service) and droptrace-gui.exe (the
// same program built as a windowed app that opens the tray). The CLI release
// is droptrace.exe on its own.
const HasGUI = true
