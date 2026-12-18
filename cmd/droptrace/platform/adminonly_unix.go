// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !js

package platform

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

// CheckAdminOnly checks that only root can change the program at path: the
// file it leads to (links followed) and every folder above that are owned by
// root and writable by no group or other user. It returns that real path.
func CheckAdminOnly(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if real, err = filepath.Abs(real); err != nil {
		return "", err
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return "", &NotAdminOnlyError{real, "isn't a program file"}
	}
	for p := real; ; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		if err != nil {
			return "", err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		switch {
		case !ok:
			return "", &NotAdminOnlyError{p, "has an owner DropTrace can't read"}
		case st.Uid != 0:
			return "", &NotAdminOnlyError{p, "is owned by " + userName(st.Uid) + ", not root"}
		case fi.Mode().Perm()&0o002 != 0:
			return "", &NotAdminOnlyError{p, "can be changed by any user"}
		case fi.Mode().Perm()&0o020 != 0 && st.Gid != 0:
			return "", &NotAdminOnlyError{p, "can be changed by the group " + groupName(st.Gid)}
		}
		if filepath.Dir(p) == p {
			return real, nil
		}
	}
}

func userName(uid uint32) string {
	id := strconv.FormatUint(uint64(uid), 10)
	if u, err := user.LookupId(id); err == nil {
		return u.Username
	}
	return "user " + id
}

func groupName(gid uint32) string {
	id := strconv.FormatUint(uint64(gid), 10)
	if g, err := user.LookupGroupId(id); err == nil {
		return g.Name
	}
	return id
}
