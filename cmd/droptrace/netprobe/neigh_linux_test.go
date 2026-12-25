// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package netprobe

import (
	"encoding/binary"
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

// The kernel's own answer: an entry counts only while it's confirmed.
func TestNeighMAC(t *testing.T) {
	msg := func(state uint16, ip string, mac []byte) []byte {
		b := make([]byte, 12)
		b[0] = 2 // AF_INET
		binary.NativeEndian.PutUint16(b[8:], state)
		attr := func(typ uint16, v []byte) {
			h := make([]byte, 4)
			binary.NativeEndian.PutUint16(h, uint16(4+len(v)))
			binary.NativeEndian.PutUint16(h[2:], typ)
			b = append(append(b, h...), v...)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		}
		attr(1, net.ParseIP(ip).To4())
		attr(2, mac)
		return b
	}
	mac, ip := []byte{0xaa, 0xbb, 0xcc, 0, 0x11, 0x22}, net.ParseIP("192.168.1.1").To4()
	for state, want := range map[uint16]string{0x02: "aa:bb:cc:00:11:22", 0x80: "aa:bb:cc:00:11:22", 0x04: "", 0x08: "", 0x10: "", 0x20: "", 0x01: ""} {
		if got := neighMAC(msg(state, "192.168.1.1", mac), ip); got != want {
			t.Errorf("state %#x: got %q, want %q", state, got, want)
		}
	}
	if got := neighMAC(msg(2, "192.168.1.9", mac), ip); got != "" {
		t.Errorf("another address gave %q", got)
	}
	whole := msg(2, "192.168.1.1", mac)
	for n := range whole {
		neighMAC(whole[:n], ip) // cut short: nothing, and no panic
	}
	if _, known := FreshRouterMAC(ip); !known {
		t.Error("the kernel couldn't be asked")
	}
}
