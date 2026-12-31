// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows || linux

package engine

import (
	"context"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The adapter watcher notices when the adapter carrying the internet goes
// down (cable unplugged, Wi-Fi disconnected, adapter disabled) and records
// the Wi-Fi signal. Desktops and laptops often use Wi-Fi, and a Wi-Fi drop is
// a local problem, not the ISP's: knowing about it sharpens the verdicts.
//
// Windows and Linux (#21) run this same loop and write the same lines; each
// only reads its adapters (readAdapters) and Wi-Fi (wifiInfo) its own way:
// Windows from GetAdaptersAddresses and the WLAN API (linkwatch_windows.go),
// Linux from /sys/class/net, /proc/net/route and nl80211 (linkwatch_linux.go).

type adapterState struct {
	name, desc string
	kind       string // "wifi" or "adapter"
	up         bool
	gateway    bool   // it carries a default route now
	index      uint32 // Windows: its interface index
}

// isVPNAdapter skips VPN adapters: a VPN dropping isn't the local network failing.
func isVPNAdapter(s string) bool {
	s = strings.ToLower(s)
	for _, w := range []string{"vpn", "tap-windows", "wireguard", "tailscale", "zerotier", "openvpn", "wintun", "fortinet", "anyconnect", "globalprotect", "loopback", "bluetooth"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// linkTracker follows the adapters that have carried the internet, and says
// when one goes down or comes back.
type linkTracker struct {
	iface   string          // INTERFACE: only this one, when set
	tracked map[string]bool // adapters that have carried the internet
	last    map[string]bool // each one's state at the last look
}

func newLinkTracker(cfg *config.Config) *linkTracker {
	return &linkTracker{iface: cfg.Interface, tracked: map[string]bool{}, last: map[string]bool{}}
}

// step takes a look at the adapters and returns what changed since the last.
// An adapter's first look is only noted.
func (lt *linkTracker) step(ads []adapterState) []adapterState {
	var out []adapterState
	for _, a := range ads {
		if lt.iface != "" && !strings.EqualFold(a.name, lt.iface) {
			continue
		}
		if a.up && a.gateway {
			lt.tracked[a.name] = true
		}
		if !lt.tracked[a.name] {
			continue
		}
		was, seen := lt.last[a.name]
		lt.last[a.name] = a.up
		if seen && was != a.up {
			out = append(out, a)
		}
	}
	return out
}

// watched are the adapters that have carried the internet, as last seen.
func (lt *linkTracker) watched(ads []adapterState) []adapterState {
	var out []adapterState
	for _, a := range ads {
		if lt.tracked[a.name] {
			out = append(out, a)
		}
	}
	return out
}

// wifiToWatch is the tracked Wi-Fi adapter whose signal is recorded.
func (lt *linkTracker) wifiToWatch(ads []adapterState) (adapterState, bool) {
	for _, a := range ads {
		if a.kind == "wifi" && lt.tracked[a.name] {
			return a, true
		}
	}
	return adapterState{}, false
}

// StartPlatformWatchers watches adapters every 3 seconds and Wi-Fi every 10,
// and their traffic every second (adapterhealth.go).
func StartPlatformWatchers(ctx context.Context, m *Monitor, cfg *config.Config) {
	go func() {
		lt := newLinkTracker(cfg)
		aw := &adapterWatch{traffic: cfg.Traffic, watch: cfg.Traffic || cfg.SpeedSchedule, health: cfg.AdapterHealth, addrs: cfg.AddrChanges}
		if aw.watch {
			go func() {
				var tt trafficTracker
				tk := time.NewTicker(time.Second)
				defer tk.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case now := <-tk.C:
						aw.sampleTraffic(now, m, &tt)
					}
				}
			}()
		}
		tk := time.NewTicker(3 * time.Second)
		defer tk.Stop()
		for n := 0; ; n++ {
			now := time.Now()
			ads := readAdapters()
			for _, a := range lt.step(ads) {
				detail := "disconnected or disabled"
				if a.kind == "wifi" {
					detail = wifiDownDetail(a)
				}
				m.Link(now, LinkEvent{Adapter: a.name, Kind: a.kind, Up: a.up, Detail: detail})
			}
			aw.look(now, m, lt.watched(ads))
			if n%3 == 0 {
				if a, ok := lt.wifiToWatch(ads); ok {
					m.WifiSignal(wifiInfo(a))
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
		}
	}()
}

// wifiQuality is a signal in dBm as a percentage, on Windows' scale
// (WLAN_ASSOCIATION_ATTRIBUTES: -100 dBm is 0%, -50 dBm or better 100%), so
// a reading means the same on every system.
func wifiQuality(dBm int) int {
	q := 2 * (dBm + 100)
	switch {
	case q < 0:
		return 0
	case q > 100:
		return 100
	}
	return q
}
