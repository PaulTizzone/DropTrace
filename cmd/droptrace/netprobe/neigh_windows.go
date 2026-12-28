// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package netprobe

import (
	"encoding/binary"
	"net"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

var procGetIpNetTable = platform.ModIphlpapi.NewProc("GetIpNetTable")

// RouterMAC is the hardware (MAC) address Windows' ARP table holds for ip,
// or "" when it has none (no reply yet, a VPN or PPP link with no ARP).
func RouterMAC(ip net.IP) string {
	ip4 := ip.To4()
	if ip4 == nil {
		return ""
	}
	var size uint32
	procGetIpNetTable.Call(0, uintptr(unsafe.Pointer(&size)), 0)
	if size == 0 || size > 1<<22 {
		return ""
	}
	buf := make([]byte, size)
	if r, _, _ := procGetIpNetTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0); r != 0 {
		return ""
	}
	return ipNetTableMAC(buf[:size], ip4)
}

// ipNetTableMAC reads a MIB_IPNETTABLE: a count, then 24-byte rows of
// index, address length, 8 address bytes, IPv4 address, type.
func ipNetTableMAC(b []byte, ip4 net.IP) string {
	if len(b) < 4 {
		return ""
	}
	n := int(binary.LittleEndian.Uint32(b))
	for i := 0; i < n; i++ {
		off := 4 + i*24
		if off+24 > len(b) {
			break
		}
		row := b[off : off+24]
		alen := int(binary.LittleEndian.Uint32(row[4:]))
		typ := binary.LittleEndian.Uint32(row[20:])
		if alen < 1 || alen > 8 || typ == 2 { // 2: invalid
			continue
		}
		if !net.IP(row[16:20]).Equal(ip4) {
			continue
		}
		if mac := NormalMAC(net.HardwareAddr(row[8 : 8+alen]).String()); mac != "" {
			return mac
		}
	}
	return ""
}
