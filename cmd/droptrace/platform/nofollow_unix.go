// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !js

package platform

import (
	"errors"
	"os"
	"syscall"
)

// OpenNoFollow opens path like os.OpenFile, but refuses a symbolic link, a
// FIFO or anything else that isn't a plain file, and a file with more than one
// hard link (nofollow.go). O_NONBLOCK keeps a planted FIFO from hanging it.
func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, perm)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) {
			return nil, &LinkError{path}
		}
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.Mode().IsRegular() || (ok && st.Nlink > 1) {
		f.Close()
		return nil, &LinkError{path}
	}
	return f, nil
}

// CheckLogFolder refuses a logs folder that's a symbolic link owned by anyone
// but root. Root's own link (an administrator's choice of where the logs go)
// is fine: the service's user can replace it, but only with a link of its
// own, which this refuses.
func CheckLogFolder(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == 0 {
		return nil
	}
	return &LinkError{dir}
}

// MadeByAdmin says whether an open file is root's.
func MadeByAdmin(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}
