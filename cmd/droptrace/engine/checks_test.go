// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"bytes"
	"net"
	"testing"
)

// With INTERFACE set, a DNS server on this computer (systemd-resolved's
// 127.0.0.53) still answers: a lookup sent out through the adapter never
// reached it, and "Your usual DNS server failing" stayed on (#124).
func TestLocalDNSServerWithInterface(t *testing.T) {
	adapter := ""
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if addrs, _ := i.Addrs(); i.Flags&net.FlagUp != 0 && i.Flags&net.FlagLoopback == 0 && len(addrs) > 0 {
			adapter = i.Name
			break
		}
	}
	if adapter == "" {
		t.Skip("no network adapter here")
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		b := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			if n < 17 {
				continue
			}
			end := 12 + bytes.IndexByte(b[12:n], 0) + 5 // the question: its name, type and class
			ans := append([]byte(nil), b[:end]...)
			ans[2], ans[3] = 0x81, 0x80                                // a reply, no error
			copy(ans[4:12], []byte{0, 1, 0, 1, 0, 0, 0, 0})            // one question, one answer
			ans = append(ans, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4) // that name, A, IN, 60 s
			pc.WriteTo(append(ans, 192, 0, 2, 1), from)
		}
	}()
	for _, iface := range []string{"", adapter} {
		if res := runDNSChecks([]string{pc.LocalAddr().String()}, []string{"droptrace.example."}, iface); len(res) != 1 || !res[0].OK {
			t.Errorf("INTERFACE=%q: %+v", iface, res)
		}
	}
}
