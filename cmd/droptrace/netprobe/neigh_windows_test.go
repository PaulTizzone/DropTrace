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

// Windows' newer table: an entry counts only while it's confirmed.
func TestNeighTable2MAC(t *testing.T) {
	row := func(ip string, mac []byte, state uint32) []byte {
		r := make([]byte, netRow2)
		binary.LittleEndian.PutUint16(r, 2) // AF_INET
		copy(r[4:], net.ParseIP(ip).To4())
		copy(r[40:], mac)
		binary.LittleEndian.PutUint32(r[72:], uint32(len(mac)))
		binary.LittleEndian.PutUint32(r[76:], state)
		return r
	}
	mac, ip := []byte{0xaa, 0xbb, 0xcc, 0, 0x11, 0x22}, net.ParseIP("192.168.1.1").To4()
	for state, want := range map[uint32]string{5: "aa:bb:cc:00:11:22", 6: "aa:bb:cc:00:11:22", 4: "", 3: "", 2: "", 1: "", 0: ""} {
		b := append(make([]byte, 8), row("10.0.0.1", mac, 5)...)
		if got := neighTable2MAC(append(b, row("192.168.1.1", mac, state)...), ip); got != want {
			t.Errorf("state %d: got %q, want %q", state, got, want)
		}
	}
	if got := neighTable2MAC(make([]byte, 50), ip); got != "" {
		t.Errorf("a short table gave %q", got)
	}
	// The real table: this machine's router, once something has talked to it.
	gw := DefaultGateway("")
	if gw == nil {
		t.Skip("no router here")
	}
	if c, err := net.Dial("udp", gw.String()+":9"); err == nil {
		c.Write([]byte{0})
		c.Close()
	}
	fresh, known := FreshRouterMAC(gw)
	if !known {
		t.Fatal("Windows couldn't be asked")
	}
	if old := RouterMAC(gw); fresh != "" && fresh != old {
		t.Errorf("the two tables differ: %q and %q", fresh, old)
	}
	t.Logf("router %s: %q", gw, fresh)
}
