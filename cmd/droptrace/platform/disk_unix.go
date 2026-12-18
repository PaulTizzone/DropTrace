// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !js

package platform

import (
	"syscall"
)

func DiskSpace(dir string) (free, total int64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize), nil // #nosec G115 -- disk sizes are far below 2^63 bytes
}
