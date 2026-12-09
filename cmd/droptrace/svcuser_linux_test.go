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
