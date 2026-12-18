// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The requests folder, /var/lib/droptrace/requests: where the desktop app
// asks the service to run a speed test (engine/speedservice.go).
//
//	/var/lib/droptrace   root's, 0755
//	requests             the service's user, group droptrace-logs, 1730:
//	                     the group may add files but not list the folder; the
//	                     sticky bit keeps them from deleting each other's; the
//	                     service lists, reads and deletes them. With
//	                     LOGS_READABLE_BY=admins, 0700: only the service (and
//	                     root).
//
// The folder sits in one of root's, so the service's user can't swap it for
// a link.
func prepareRequests(uid, logGID, svcGID int, adminOnly bool) error {
	dir := config.RequestsDir()
	if dir == "" {
		return nil
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	if fi, err := os.Lstat(parent); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s isn't a folder", parent)
	} else if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
		return fmt.Errorf("%s isn't root's", parent)
	}
	if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
		if err := os.Remove(dir); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	gid, mode := logGID, uint32(0o1730)
	if adminOnly {
		gid, mode = svcGID, 0o700
	}
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: dir, Err: err}
	}
	defer syscall.Close(fd)
	if err := syscall.Fchown(fd, uid, gid); err != nil {
		return &os.PathError{Op: "chown", Path: dir, Err: err}
	}
	if err := syscall.Fchmod(fd, mode); err != nil {
		return &os.PathError{Op: "chmod", Path: dir, Err: err}
	}
	return nil
}

// RemoveRequests deletes the requests folder (uninstall).
func RemoveRequests() {
	if dir := config.RequestsDir(); dir != "" {
		os.RemoveAll(dir)
		os.Remove(filepath.Dir(dir)) // only if it's now empty
	}
}
