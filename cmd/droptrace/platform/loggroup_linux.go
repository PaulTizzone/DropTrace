// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"os"
	"os/user"
	"strconv"
)

// LogGroupMember says whether the account running this is in the
// droptrace-logs group, which reads the logs: listed in it (/etc/group), and
// in effect for this process. A group added since the person logged in only
// takes effect when they log in again (#77).
func LogGroupMember() (listed, effective bool) {
	g, err := user.LookupGroup(LogGroup)
	if err != nil {
		return false, false
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return false, false
	}
	if os.Getegid() == gid {
		effective = true
	}
	if gs, err := os.Getgroups(); err == nil {
		for _, x := range gs {
			if x == gid {
				effective = true
			}
		}
	}
	if u, err := user.Current(); err == nil {
		if ids, err := u.GroupIds(); err == nil {
			for _, id := range ids {
				if id == g.Gid {
					listed = true
				}
			}
		}
	}
	return listed || effective, effective
}
