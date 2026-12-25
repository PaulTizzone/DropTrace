// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package netprobe

import (
	"encoding/binary"
	"net"
	"syscall"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

var (
	procGetIpNetTable  = platform.ModIphlpapi.NewProc("GetIpNetTable")
	procGetIpNetTable2 = platform.ModIphlpapi.NewProc("GetIpNetTable2")
	procFreeMibTable   = platform.ModIphlpapi.NewProc("FreeMibTable")
)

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

// FreshRouterMAC is RouterMAC, but only while Windows counts the entry as
// confirmed: the router answered for it in the last minute or so, whether or
// not it answers pings. An older entry may be from the network the computer
// was on before (#118). known is false when Windows can't be asked, and then
// the caller needs another sign that the router is there.
func FreshRouterMAC(ip net.IP) (mac string, known bool) {
	ip4 := ip.To4()
	if ip4 == nil {
		return "", true
	}
	var table *byte
	if r, _, _ := procGetIpNetTable2.Call(syscall.AF_INET, uintptr(unsafe.Pointer(&table))); r != 0 || table == nil {
		return "", false
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(table)))
	n := int(*(*uint32)(unsafe.Pointer(table)))
	if n > 1<<16 {
		return "", false
	}
	return neighTable2MAC(unsafe.Slice(table, 8+n*netRow2), ip4), true
}

// netRow2 is a MIB_IPNET_ROW2's size.
const netRow2 = 88

// neighTable2MAC reads a MIB_IPNET_TABLE2: a count (padded to 8 bytes), then
// rows of the address (a SOCKADDR_INET, 28 bytes: IPv4 at 4), the
// interface's index and LUID, the MAC address (32 bytes at 40), its length
// (at 72) and the state (at 76: 5 reachable, 6 permanent).
func neighTable2MAC(b []byte, ip4 net.IP) string {
	if len(b) < 8 {
		return ""
	}
	for b = b[8:]; len(b) >= netRow2; b = b[netRow2:] {
		row := b[:netRow2]
		alen, state := binary.LittleEndian.Uint32(row[72:]), binary.LittleEndian.Uint32(row[76:])
		if state != 5 && state != 6 || alen < 1 || alen > 32 || !net.IP(row[4:8]).Equal(ip4) {
			continue
		}
		if mac := NormalMAC(net.HardwareAddr(row[40 : 40+alen]).String()); mac != "" {
			return mac
		}
	}
	return ""
}
