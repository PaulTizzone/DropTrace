// SPDX-License-Identifier: GPL-3.0-or-later

// Package platform is the operating system's side of what doesn't need the
// settings: the system log, secret files and their permissions, user mode
// (the Flatpak), the service's state, terminals, and the Windows calls the
// other packages use. Each system's code is in its own files.
package platform
