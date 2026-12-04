//go:build !windows

package main

import (
	"os"
	"syscall"
)

func diskSpace(dir string) (free, total int64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize), nil
}

// protectSecretFile: secrets.conf is written mode 0600, so only its owner
// (root, for the service's files) can read it.
func protectSecretFile(path string) error { return os.Chmod(path, 0o600) }

// clockAdvice is what the "clock not synchronised" event says.
func clockAdvice(why string) string {
	return "The system clock isn't synchronised: " + why + ". Turn on time sync (systemd-timesyncd, chrony or ntpd; timedatectl set-ntp true on systemd), so the timestamps can be trusted."
}
