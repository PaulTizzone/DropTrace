//go:build !windows

package main

import (
	"os"
	"syscall"
)

// writeSecretFile creates path (which mustn't exist) readable by its owner
// only from the start, then gives it to the service (protectSecretFile).
func writeSecretFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return protectSecretFile(path)
}

func diskSpace(dir string) (free, total int64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize), nil // #nosec G115 -- disk sizes are far below 2^63 bytes
}

// clockAdvice is what the "clock not synchronised" event says.
func clockAdvice(why string) string {
	return "The system clock isn't synchronised: " + why + ". Turn on time sync (systemd-timesyncd, chrony or ntpd; timedatectl set-ntp true on systemd), so the timestamps can be trusted."
}
