// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

import (
	"os"
)

// WriteSecretFile creates path (which mustn't exist) readable by its owner
// only from the start, then gives it to the service (protectSecretFile).
func WriteSecretFile(path string, data []byte) error {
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
	return ProtectSecretFile(path)
}

// ClockAdvice is what the "clock not synchronised" event says.
func ClockAdvice(why string) string {
	return "The system clock isn't synchronised: " + why + ". Turn on time sync (systemd-timesyncd, chrony or ntpd; timedatectl set-ntp true on systemd), so the timestamps can be trusted."
}
