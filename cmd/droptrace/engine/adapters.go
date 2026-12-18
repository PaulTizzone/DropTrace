// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"net"
	"sort"
	"strings"
)

// AdapterInfo is a network adapter, for the Settings page's list.
type AdapterInfo struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // ethernet, wifi, other
	Up   bool   `json:"up"`
	Desc string `json:"desc,omitempty"`
}

// listAdapters names the network adapters for the Settings page's adapter list.
func listAdapters() []AdapterInfo {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []AdapterInfo
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		kind := adapterKind(i.Name)
		out = append(out, AdapterInfo{Name: i.Name, Kind: kind, Up: i.Flags&net.FlagUp != 0})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Up && !out[b].Up })
	return out
}

func adapterKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "wi-fi"), strings.Contains(n, "wifi"), strings.Contains(n, "wireless"), strings.Contains(n, "wlan"):
		return "wifi"
	case strings.Contains(n, "ethernet"), strings.HasPrefix(n, "eth"), strings.HasPrefix(n, "en"):
		return "ethernet"
	}
	return "other"
}
