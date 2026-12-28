// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package netprobe

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestIPNetTableMAC(t *testing.T) {
	row := func(ip string, mac []byte, typ uint32) []byte {
		r := make([]byte, 24)
		binary.LittleEndian.PutUint32(r[4:], uint32(len(mac)))
		copy(r[8:], mac)
		copy(r[16:], net.ParseIP(ip).To4())
		binary.LittleEndian.PutUint32(r[20:], typ)
		return r
	}
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, 3)
	b = append(b, row("192.168.1.9", []byte{1, 2, 3, 4, 5, 6}, 2)...) // invalid
	b = append(b, row("10.0.0.1", []byte{9, 9, 9, 9, 9, 9}, 3)...)
	b = append(b, row("192.168.1.1", []byte{0xaa, 0xbb, 0xcc, 0, 0x11, 0x22}, 3)...)
	if got := ipNetTableMAC(b, net.ParseIP("192.168.1.1").To4()); got != "aa:bb:cc:00:11:22" {
		t.Errorf("router: got %q", got)
	}
	if got := ipNetTableMAC(b, net.ParseIP("192.168.1.9").To4()); got != "" {
		t.Errorf("an invalid entry should give nothing, got %q", got)
	}
	if got := ipNetTableMAC(b[:30], net.ParseIP("192.168.1.1").To4()); got != "" {
		t.Errorf("a short table should give nothing, got %q", got)
	}
}
