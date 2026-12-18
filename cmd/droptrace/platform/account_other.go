// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

import (
	"os"
	"os/user"
)

// SystemAccount says whether this runs as an account that isn't a person:
// root.
func SystemAccount() bool { return os.Geteuid() == 0 }

// AdminAccount says whether this account can administer the computer: root,
// or a member of wheel, sudo or admin (the groups sudo and polkit take as
// administrators on Linux, and admin on macOS). When it can't tell, it says
// yes.
func AdminAccount() bool {
	if os.Geteuid() == 0 {
		return true
	}
	u, err := user.Current()
	if err != nil {
		return true
	}
	ids, err := u.GroupIds()
	if err != nil {
		return true
	}
	for _, id := range ids {
		if g, err := user.LookupGroupId(id); err == nil && adminGroups[g.Name] {
			return true
		}
	}
	return false
}

var adminGroups = map[string]bool{"wheel": true, "sudo": true, "admin": true}
