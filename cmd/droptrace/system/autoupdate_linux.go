// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package system

import (
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The updater's timer (#148): droptrace-update.timer wakes
// droptrace-update.service every hour, which runs `droptrace update --auto`
// as root. They're there only while UPDATE_AUTO is on.
var (
	updateTimerUnit   = "/etc/systemd/system/" + about.Name + "-update.timer"
	updateServiceUnit = "/etc/systemd/system/" + about.Name + "-update.service"
)

// updateTimerText wakes the updater at a random minute of each hour's first
// half, so installs everywhere don't all ask GitHub at once, and soon after
// starting for a time that was missed.
const updateTimerText = `[Unit]
Description=DropTrace: automatic updates

[Timer]
OnCalendar=hourly
RandomizedDelaySec=30min
Persistent=true

[Install]
WantedBy=timers.target
`

// updateServiceText is the updater. It runs as root, since installing
// replaces the program, the systemd units and the desktop app's files; the
// rest of the system's programs are read-only to it, and it has none of the
// kernel's own controls. An install runs the new program from here, so what
// that needs (systemctl, the firewall's tools, a log folder in someone's home
// folder) has to work too.
func updateServiceText(cfgArg string) string {
	return `[Unit]
Description=DropTrace: check for an update and install it (UPDATE_AUTO)
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=` + platform.BinPath + ` update --auto` + cfgArg + `
TimeoutStartSec=1h
NoNewPrivileges=yes
ProtectSystem=yes
ReadWritePaths=-/usr/local -/usr/share/applications -/usr/share/icons -/usr/share/polkit-1
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectHostname=yes
ProtectClock=yes
CapabilityBoundingSet=~CAP_SYS_ADMIN CAP_SYS_MODULE CAP_SYS_RAWIO CAP_SYS_BOOT CAP_SYS_TIME CAP_MKNOD CAP_MAC_ADMIN CAP_MAC_OVERRIDE
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallArchitectures=native
UMask=0022
`
}

// SyncAutoUpdate makes the updater's timer while automatic updates are on,
// and takes it away when they aren't. cfgArg is the service's own --config,
// with a space before it, or "". It says whether anything changed.
func SyncAutoUpdate(on bool, cfgArg string) (bool, error) {
	if !on {
		return removeAutoUpdate()
	}
	changed := false
	for p, text := range map[string]string{updateTimerUnit: updateTimerText, updateServiceUnit: updateServiceText(cfgArg)} {
		if b, err := os.ReadFile(p); err == nil && string(b) == text {
			continue
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			return changed, err
		}
		changed = true
	}
	if changed {
		if err := platform.RunQuiet("systemctl", "daemon-reload"); err != nil {
			return true, err
		}
	}
	return changed, platform.RunQuiet("systemctl", "enable", "--now", about.Name+"-update.timer")
}

func removeAutoUpdate() (bool, error) {
	if !human.FileExists(updateTimerUnit) && !human.FileExists(updateServiceUnit) {
		return false, nil
	}
	err := platform.RunQuiet("systemctl", "disable", "--now", about.Name+"-update.timer")
	os.Remove(updateTimerUnit)
	os.Remove(updateServiceUnit)
	if e := platform.RunQuiet("systemctl", "daemon-reload"); err == nil {
		err = e
	}
	return true, err
}
