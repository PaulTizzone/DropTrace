// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"encoding/binary"
	"syscall"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Windows' side of the adapter watcher (linkwatch.go): the adapters from
// GetAdaptersAddresses, and the Wi-Fi from the WLAN API.

// ipAdapterAddresses matches IP_ADAPTER_ADDRESSES (the first part of it).
type ipAdapterAddresses struct {
	Length                 uint32
	IfIndex                uint32
	Next                   *ipAdapterAddresses
	AdapterName            *byte
	FirstUnicastAddress    uintptr
	FirstAnycastAddress    uintptr
	FirstMulticastAddress  uintptr
	FirstDnsServerAddress  uintptr
	DnsSuffix              *uint16
	Description            *uint16
	FriendlyName           *uint16
	PhysicalAddress        [8]byte
	PhysicalAddressLength  uint32
	Flags                  uint32
	Mtu                    uint32
	IfType                 uint32
	OperStatus             uint32
	Ipv6IfIndex            uint32
	ZoneIndices            [16]uint32
	FirstPrefix            uintptr
	TransmitLinkSpeed      uint64
	ReceiveLinkSpeed       uint64
	FirstWinsServerAddress uintptr
	FirstGatewayAddress    uintptr
}

const (
	ifTypeEthernet = 6
	ifTypeWifi     = 71
	ifTypeVirtual  = 53
	ifTypeTunnel   = 131
	ifTypeLoopback = 24
	operUp         = 1
)

func readAdapters() []adapterState {
	size := uint32(16 * 1024)
	for tries := 0; tries < 3; tries++ {
		buf := make([]byte, size)
		r, _, _ := platform.ProcGetAdaptersAddresses.Call(0, 0x80|0x2|0x4|0x8, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
		if r == 111 { // ERROR_BUFFER_OVERFLOW
			continue
		}
		if r != 0 {
			return nil
		}
		var out []adapterState
		for a := (*ipAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
			switch a.IfType {
			case ifTypeLoopback, ifTypeTunnel, ifTypeVirtual:
				continue
			}
			name := platform.FromU16(a.FriendlyName)
			desc := platform.FromU16(a.Description)
			if isVPNAdapter(name + " " + desc) {
				continue
			}
			kind := "adapter"
			if a.IfType == ifTypeWifi {
				kind = "wifi"
			}
			out = append(out, adapterState{name: name, desc: desc, kind: kind, up: a.OperStatus == operUp, gateway: a.FirstGatewayAddress != 0, index: a.IfIndex})
		}
		return out
	}
	return nil
}

// MIB_IF_ROW2 (netioapi.h) is 1352 bytes; these are the offsets of the
// fields read from it. Read by offset, so Go's own layout doesn't matter.
const (
	ifRow2Size       = 1352
	ifRow2Index      = 8    // InterfaceIndex
	ifRow2Flags      = 1152 // InterfaceAndOperStatusFlags: bit 0 HardwareInterface
	ifRow2Speed      = 1192 // TransmitLinkSpeed, bits a second
	ifRow2InOctets   = 1208
	ifRow2InErrors   = 1240
	ifRow2OutOctets  = 1280
	ifRow2OutErrors  = 1312
	ifRow2BufU64     = ifRow2Size / 8
	ifRow2SpeedLimit = 10_000_000 // Mbps; above it, the speed isn't known
)

// readStats reads an adapter's counters with GetIfEntry2. Windows counts
// no CRC errors or carrier changes on their own, and doesn't say the duplex.
func readStats(a adapterState) adapterStats {
	s := adapterStats{crc: -1, carrierChanges: -1}
	if a.index == 0 || platform.ProcGetIfEntry2.Find() != nil {
		return s
	}
	var row [ifRow2BufU64]uint64 // 8-byte aligned, as MIB_IF_ROW2 is
	b := unsafe.Slice((*byte)(unsafe.Pointer(&row[0])), ifRow2Size)
	binary.LittleEndian.PutUint32(b[ifRow2Index:], a.index)
	if r, _, _ := platform.ProcGetIfEntry2.Call(uintptr(unsafe.Pointer(&row[0]))); r != 0 {
		return s
	}
	u := func(off int) uint64 { return binary.LittleEndian.Uint64(b[off:]) }
	s.ok = true
	s.rxBytes, s.txBytes, s.rxErr, s.txErr = u(ifRow2InOctets), u(ifRow2OutOctets), u(ifRow2InErrors), u(ifRow2OutErrors)
	if b[ifRow2Flags]&1 != 0 {
		if v := u(ifRow2Speed) / 1_000_000; v > 0 && v < ifRow2SpeedLimit {
			s.mbps = int(v)
		}
	}
	return s
}

func ListAdaptersPlatform() []AdapterInfo {
	var out []AdapterInfo
	for _, a := range readAdapters() {
		k := "ethernet"
		if a.kind == "wifi" {
			k = "wifi"
		}
		out = append(out, AdapterInfo{Name: a.name, Kind: k, Up: a.up, Desc: a.desc})
	}
	return out
}

// ---- Wi-Fi details from the WLAN API ----
// These are best-effort: on servers without the WLAN service, or if Windows
// doesn't let the service account ask, Wi-Fi just shows without a signal.

type wlanIface struct {
	guid  [16]byte
	desc  string
	state uint32
}

func wlanInterfaces() (uintptr, []wlanIface) {
	var ver uint32
	var h uintptr
	if platform.ProcWlanOpenHandle.Find() != nil {
		return 0, nil
	}
	if r, _, _ := platform.ProcWlanOpenHandle.Call(2, 0, uintptr(unsafe.Pointer(&ver)), uintptr(unsafe.Pointer(&h))); r != 0 {
		return 0, nil
	}
	// Windows writes the list's address into an unsafe.Pointer, so reading
	// it needs no uintptr-to-pointer conversion (memory Windows owns, freed below).
	var list unsafe.Pointer
	if r, _, _ := platform.ProcWlanEnumInterfaces.Call(h, 0, uintptr(unsafe.Pointer(&list))); r != 0 || list == nil {
		platform.ProcWlanCloseHandle.Call(h, 0)
		return 0, nil
	}
	defer platform.ProcWlanFreeMemory.Call(uintptr(list))
	n := *(*uint32)(list)
	var out []wlanIface
	const itemSize = 16 + 512 + 4 // GUID, WCHAR[256], state
	for i := uint32(0); i < n && i < 16; i++ {
		item := unsafe.Add(list, 8+uintptr(i)*itemSize)
		var w wlanIface
		copy(w.guid[:], unsafe.Slice((*byte)(item), 16))
		w.desc = syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Add(item, 16)), 256))
		w.state = *(*uint32)(unsafe.Add(item, 16+512))
		out = append(out, w)
	}
	return h, out
}

// wifiConnection asks for an interface's current connection: SSID and signal.
func wifiConnection(h uintptr, guid *[16]byte) (ssid string, quality int, ok bool) {
	var size uint32
	var data unsafe.Pointer                                                                    // filled in by Windows, freed below
	if r, _, _ := platform.ProcWlanQueryInterface.Call(h, uintptr(unsafe.Pointer(guid)), 7, 0, // wlan_intf_opcode_current_connection
		uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), 0); r != 0 || data == nil {
		return "", 0, false
	}
	defer platform.ProcWlanFreeMemory.Call(uintptr(data))
	if size < 580 {
		return "", 0, false
	}
	// WLAN_CONNECTION_ATTRIBUTES: state, mode, profile name (WCHAR[256]),
	// then the association: SSID length at 520, SSID at 524, signal at 576.
	n := *(*uint32)(unsafe.Add(data, 520))
	if n > 32 {
		n = 32
	}
	ssid = string(unsafe.Slice((*byte)(unsafe.Add(data, 524)), n))
	quality = int(*(*uint32)(unsafe.Add(data, 576)))
	return ssid, quality, true
}

func wifiInfo(a adapterState) WifiLive {
	w := WifiLive{Adapter: a.name, Connected: a.up}
	h, ifs := wlanInterfaces()
	if h == 0 {
		return w
	}
	defer platform.ProcWlanCloseHandle.Call(h, 0)
	for _, i := range ifs {
		if i.desc != a.desc && len(ifs) > 1 {
			continue
		}
		w.Connected = i.state == 1 // wlan_interface_state_connected
		if w.Connected {
			w.SSID, w.Quality, _ = wifiConnection(h, &i.guid)
		}
		break
	}
	return w
}

// wifiDownDetail is the Wi-Fi network an adapter that went down was on.
func wifiDownDetail(a adapterState) string { return wifiSSID(a.desc) }

func wifiSSID(desc string) string {
	h, ifs := wlanInterfaces()
	if h == 0 {
		return ""
	}
	defer platform.ProcWlanCloseHandle.Call(h, 0)
	for _, i := range ifs {
		if i.desc == desc || len(ifs) == 1 {
			if s, _, ok := wifiConnection(h, &i.guid); ok {
				return s
			}
		}
	}
	return ""
}

func PlatformAdapters() []AdapterInfo { return ListAdaptersPlatform() }
