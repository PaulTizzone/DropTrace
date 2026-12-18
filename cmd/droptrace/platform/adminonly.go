// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "fmt"

// Another program DropTrace runs (Ookla's Speedtest CLI, #54) runs as
// whoever runs DropTrace: the service's account, root or an administrator.
// So it's run only from a fixed place that only administrators can change:
// CheckAdminOnly (adminonly_unix.go, adminonly_windows.go) checks the
// program and every folder above it, after following links, and gives the
// real path to run, so a link changed after the check changes nothing.

// NotAdminOnlyError is a program, or a folder above it, that someone other
// than an administrator can change.
type NotAdminOnlyError struct {
	Path string // the file or folder
	Why  string // "is owned by …", "can be changed by …"
}

func (e *NotAdminOnlyError) Error() string {
	return fmt.Sprintf("%s %s, so DropTrace won't run a program from there", e.Path, e.Why)
}
