// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The systemd unit runs the service as the droptrace user with only the two
// capabilities it needs, and doesn't block the clock check (adjtimex).
func TestSystemdUnitIsLockedDown(t *testing.T) {
	u := systemdUnitText(" --config /etc/x/droptrace.conf", true)
	for _, want := range []string{"User=droptrace", "AmbientCapabilities=CAP_NET_RAW CAP_NET_BIND_SERVICE",
		"CapabilityBoundingSet=CAP_NET_RAW CAP_NET_BIND_SERVICE", "NoNewPrivileges=yes", "ProtectSystem=full",
		"ExecStart=/usr/local/bin/droptrace service --config /etc/x/droptrace.conf", "AF_NETLINK"} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q:\n%s", want, u)
		}
	}
	if strings.Contains(u, "ProtectClock") {
		t.Error("ProtectClock blocks adjtimex, which the clock check uses")
	}
	if root := systemdUnitText("", false); strings.Contains(root, "User=") {
		t.Error("the root unit names a user")
	}
	s := sysvScriptText(platform.SvcBinPath, "", true)
	if !strings.Contains(s, platform.SvcBinPath) || !(strings.Contains(s, "--reuid=droptrace") || strings.Contains(s, "su -s /bin/sh")) {
		t.Errorf("SysV script doesn't run as droptrace:\n%s", s)
	}
}

// The web page's settings helper (#80) runs as root, so systemd holds it to
// DropTrace's own folders: the rest of the system is read-only to it, it has
// only the capabilities a save needs, and no network traffic.
func TestSettingsHelperUnitIsConfined(t *testing.T) {
	u := settingsServiceUnitText(" --config /etc/x/droptrace.conf")
	for _, want := range []string{
		"Type=oneshot", "ExecStart=/usr/local/bin/droptrace apply-web-settings --config /etc/x/droptrace.conf",
		"ProtectSystem=strict", "ReadWritePaths=-/etc/droptrace -/var/log/droptrace -/var/lib/droptrace\n",
		"CapabilityBoundingSet=CAP_CHOWN CAP_FOWNER CAP_DAC_OVERRIDE CAP_DAC_READ_SEARCH\n",
		"PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX\n", "RestrictSUIDSGID=yes",
		"NoNewPrivileges=yes", "ProtectHome=yes", "PrivateDevices=yes", "IPAddressDeny=any", "SystemCallFilter=@system-service",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("the helper's unit lacks %q:\n%s", want, u)
		}
	}
	for _, never := range []string{"AmbientCapabilities", "CAP_SYS_ADMIN", "CAP_NET_ADMIN", "ufw"} {
		if strings.Contains(u, never) {
			t.Errorf("the helper's unit has %q", never)
		}
	}
	if !strings.Contains(settingsPathUnitText, "PathExistsGlob=/var/lib/droptrace/web-settings/in/*.req") {
		t.Errorf("the path unit doesn't watch the requests:\n%s", settingsPathUnitText)
	}
}
