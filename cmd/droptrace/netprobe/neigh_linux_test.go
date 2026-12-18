// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package netprobe

import (
	"net"
	"testing"
)

func TestRouterMACParsing(t *testing.T) {
	table := `IP address       HW type     Flags       HW address            Mask     Device
192.168.1.50     0x1         0x0         00:00:00:00:00:00     *        wlan0
192.168.1.1      0x1         0x2         AA:BB:CC:00:11:22     *        wlan0
10.0.0.1         0x1         0x2         11:22:33:44:55:66     *        eth0
`
	if got := arpTableMAC(table, net.ParseIP("192.168.1.1")); got != "aa:bb:cc:00:11:22" {
		t.Errorf("router: got %q", got)
	}
	if got := arpTableMAC(table, net.ParseIP("192.168.1.50")); got != "" {
		t.Errorf("an incomplete entry should give nothing, got %q", got)
	}
	if got := arpTableMAC(table, net.ParseIP("192.168.1.9")); got != "" {
		t.Errorf("a missing entry should give nothing, got %q", got)
	}
	for in, want := range map[string]string{"AA-BB-CC-DD-EE-FF": "aa:bb:cc:dd:ee:ff", "00:00:00:00:00:00": "", "ff:ff:ff:ff:ff:ff": "", "nope": "", "00:11:22:33:44:55:66:77": ""} {
		if got := NormalMAC(in); got != want {
			t.Errorf("normalMAC(%q) = %q, want %q", in, got, want)
		}
	}
}
