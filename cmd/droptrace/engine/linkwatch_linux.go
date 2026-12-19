// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Linux's side of the adapter watcher (linkwatch.go, #21): the adapters from
// /sys/class/net, the default routes from /proc/net, and the Wi-Fi from
// nl80211 (nl80211_linux.go). None of it needs special rights.

// Where they're read from; tests point them at a folder of their own.
var (
	sysClassNet = "/sys/class/net"
	procNet     = "/proc/net"
)

const arphrdEther = "1" // /sys/class/net/<name>/type of an Ethernet or Wi-Fi adapter

// readAdapters lists the Ethernet and Wi-Fi adapters, leaving out loopback,
// tunnels (VPNs, WireGuard: other types) and adapters named like a VPN.
func readAdapters() []adapterState {
	entries, err := os.ReadDir(sysClassNet)
	if err != nil {
		return nil
	}
	gw := defaultRouteAdapters()
	var out []adapterState
	for _, e := range entries {
		name := e.Name()
		dir := filepath.Join(sysClassNet, name)
		if readSys(dir, "type") != arphrdEther || isVPNAdapter(name) {
			continue
		}
		kind := "adapter"
		if isWireless(dir) {
			kind = "wifi"
		}
		out = append(out, adapterState{name: name, kind: kind, up: linkUp(dir), gateway: gw[name]})
	}
	return out
}

func readSys(dir, file string) string {
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func isWireless(dir string) bool {
	for _, f := range []string{"wireless", "phy80211"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return true
		}
	}
	return false
}

// linkUp says whether the adapter is up and connected: its operstate, or
// for drivers that don't report one, its carrier.
func linkUp(dir string) bool {
	switch readSys(dir, "operstate") {
	case "up":
		return true
	case "unknown":
		return readSys(dir, "carrier") == "1"
	}
	return false
}

// readStats reads an adapter's counters from /sys/class/net/<name>: its
// statistics, carrier changes, and for a network card (not a virtual
// adapter), its speed and duplex (-1 and "unknown" when the driver can't
// say, or the link is down).
func readStats(a adapterState) adapterStats {
	dir := filepath.Join(sysClassNet, a.name)
	u := func(f string) (uint64, bool) {
		v, err := strconv.ParseUint(readSys(dir, f), 10, 64)
		return v, err == nil
	}
	i := func(f string) int64 {
		v, err := strconv.ParseInt(readSys(dir, f), 10, 64)
		if err != nil || v < 0 {
			return -1
		}
		return v
	}
	var s adapterStats
	var ok [4]bool
	s.rxBytes, ok[0] = u("statistics/rx_bytes")
	s.txBytes, ok[1] = u("statistics/tx_bytes")
	s.rxErr, ok[2] = u("statistics/rx_errors")
	s.txErr, ok[3] = u("statistics/tx_errors")
	s.ok = ok[0] && ok[1] && ok[2] && ok[3]
	s.crc, s.carrierChanges = i("statistics/rx_crc_errors"), i("carrier_changes")
	if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
		return s
	}
	if v := i("speed"); v > 0 && v < 10_000_000 {
		s.mbps = int(v)
	}
	if d := readSys(dir, "duplex"); d == "full" || d == "half" {
		s.duplex = d
	}
	return s
}

// defaultRouteAdapters are the adapters with a default route, IPv4 or IPv6.
func defaultRouteAdapters() map[string]bool {
	out := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(procNet, "route")); err == nil {
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		for _, l := range strings.Split(string(b), "\n")[1:] {
			if f := strings.Fields(l); len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" {
				out[f[0]] = true
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(procNet, "ipv6_route")); err == nil {
		// dest plen src splen nexthop metric refcnt use flags iface
		zero := strings.Repeat("0", 32)
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) == 10 && f[0] == zero && f[1] == "00" && f[4] != zero && f[9] != "lo" {
				out[f[9]] = true
			}
		}
	}
	return out
}

// wifiInfo is the Wi-Fi adapter's network and signal, from nl80211.
func wifiInfo(a adapterState) WifiLive {
	w := WifiLive{Adapter: a.name}
	i, err := net.InterfaceByName(a.name)
	if err != nil || !a.up {
		return w
	}
	ssid, dBm, ok := nl80211Link(i.Index)
	w.Connected, w.SSID = ssid != "", ssid
	if w.Connected && ok {
		w.Quality = wifiQuality(dBm)
	}
	return w
}

// wifiDownDetail is the Wi-Fi network an adapter that went down was on:
// nothing on Linux, where it's gone with the connection.
func wifiDownDetail(adapterState) string { return "" }

// PlatformAdapters lists the adapters for the Settings page, telling Wi-Fi
// from Ethernet by what the kernel says rather than by name.
func PlatformAdapters() []AdapterInfo {
	ads := listAdapters()
	for i := range ads {
		dir := filepath.Join(sysClassNet, ads[i].Name)
		switch {
		case isWireless(dir):
			ads[i].Kind = "wifi"
		case readSys(dir, "type") == arphrdEther:
			if _, err := os.Stat(filepath.Join(dir, "device")); err == nil {
				ads[i].Kind = "ethernet"
			}
		}
	}
	return ads
}
