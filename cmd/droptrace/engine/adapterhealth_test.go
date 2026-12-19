// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows || linux

package engine

import (
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// #102: every 10 seconds, the average each way and the busiest second.
func TestTrafficTracker(t *testing.T) {
	var tt trafficTracker
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	var in, out uint64 = 5000, 9000
	for i := 0; i <= 10; i++ {
		now := at.Add(time.Duration(i) * time.Second)
		tt.sample(now, "eth0", adapterStats{ok: true, rxBytes: in, txBytes: out})
		if got := tt.due(now); i < 10 && got != nil {
			t.Fatalf("a line after %ds: %+v", i, got)
		} else if i == 10 {
			// 9 seconds at 125,000 bytes (1 Mbps) in, one at 1,250,000 (10 Mbps).
			want := []logstore.Traffic{{Adapter: "eth0", In: 1.9, Out: 0.5, PeakIn: 10, PeakOut: 0.5}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		}
		in += 125_000
		if i == 4 {
			in += 1_125_000
		}
		out += 62_500
	}
	// A counter that starts again isn't counted, and a window with too
	// little in it writes nothing for that adapter.
	tt.sample(at.Add(11*time.Second), "eth0", adapterStats{ok: true, rxBytes: 10, txBytes: 10})
	if got := tt.due(at.Add(20 * time.Second)); len(got) != 0 {
		t.Errorf("a window of no samples wrote %+v", got)
	}
}

// #103: the link speed at the start and when it changes, drops between
// looks, and errors once a minute.
func TestHealthTracker(t *testing.T) {
	var ht healthTracker
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	eth := adapterState{name: "eth0", kind: "adapter", up: true}
	s := adapterStats{ok: true, crc: 0, carrierChanges: 4, mbps: 1000, duplex: "full"}
	step := func(secs int, a adapterState, s adapterStats) []logstore.AdapterHealth {
		return ht.step(at.Add(time.Duration(secs)*time.Second), a, s)
	}
	if got := step(0, eth, s); !reflect.DeepEqual(got, []logstore.AdapterHealth{{Adapter: "eth0", What: "link", Mbps: 1000, Duplex: "full"}}) {
		t.Errorf("first look: %+v", got)
	}
	if got := step(3, eth, s); got != nil {
		t.Errorf("nothing changed: %+v", got)
	}
	s.carrierChanges = 8 // down and up twice between looks
	s.mbps, s.duplex = 100, "half"
	got := step(6, eth, s)
	want := []logstore.AdapterHealth{{Adapter: "eth0", What: "link", Mbps: 100, Duplex: "half", WasMbps: 1000, WasDuplex: "full"}, {Adapter: "eth0", What: "dropped", Drops: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("speed change and drops: %+v", got)
	}
	// A drop the watcher saw itself isn't a short one.
	down := eth
	down.up = false
	s.carrierChanges = 9
	if got := step(9, down, s); got != nil {
		t.Errorf("seen going down: %+v", got)
	}
	s.carrierChanges = 10
	if got := step(12, eth, s); got != nil {
		t.Errorf("seen coming back: %+v", got)
	}
	// Errors are checked a minute after the first look.
	s.rxErr, s.crc, s.txErr = 12, 3, 1
	if got := step(30, eth, s); got != nil {
		t.Errorf("errors before a minute: %+v", got)
	}
	if got := step(60, eth, s); !reflect.DeepEqual(got, []logstore.AdapterHealth{{Adapter: "eth0", What: "errors", Secs: 60, Receive: 12, CRC: 3, Send: 1}}) {
		t.Errorf("errors: %+v", got)
	}
	if got := step(120, eth, s); got != nil {
		t.Errorf("no new errors: %+v", got)
	}
	// Wi-Fi, and an adapter Windows can't say the speed of: no link line.
	wifi := adapterState{name: "wlan0", kind: "wifi", up: true}
	if got := step(0, wifi, adapterStats{ok: true, mbps: 866, carrierChanges: -1, crc: -1}); got != nil {
		t.Errorf("Wi-Fi: %+v", got)
	}
}

// #104: addresses that hold for two looks are written, then their changes.
func TestAddrTracker(t *testing.T) {
	var at addrTracker
	look := func(v6 bool, now ...string) (logstore.Address, bool) { return at.step("eth0", v6, now) }
	if _, ok := look(false, "192.168.1.40/24"); ok {
		t.Error("written after one look")
	}
	if a, ok := look(false, "192.168.1.40/24"); !ok || a.Changed || !reflect.DeepEqual(a.Now, []string{"192.168.1.40/24"}) {
		t.Errorf("first: %+v %v", a, ok)
	}
	if _, ok := look(false, "192.168.1.40/24"); ok {
		t.Error("written again with no change")
	}
	// A moment with none, then back: no change.
	look(false)
	if _, ok := look(false, "192.168.1.40/24"); ok {
		t.Error("a moment with none was a change")
	}
	look(false, "192.168.1.23/24")
	if a, ok := look(false, "192.168.1.23/24"); !ok || !a.Changed || !reflect.DeepEqual(a.Was, []string{"192.168.1.40/24"}) {
		t.Errorf("change: %+v %v", a, ok)
	}
	// No IPv6 prefix at the start isn't written; one appearing is.
	look(true)
	if _, ok := look(true); ok {
		t.Error("no IPv6 at the start was written")
	}
	look(true, "2001:db8:1:5600::/64")
	if a, ok := look(true, "2001:db8:1:5600::/64"); !ok || !a.Changed || a.Was != nil {
		t.Errorf("IPv6 prefix appearing: %+v %v", a, ok)
	}
}

func TestSplitAddrs(t *testing.T) {
	n := func(s string) net.Addr {
		ip, nw, _ := net.ParseCIDR(s)
		nw.IP = ip
		return nw
	}
	addrs := []net.Addr{n("192.168.1.40/24"), n("127.0.0.1/8"), n("fe80::1/64"), n("fd00::5/64"),
		n("2001:db8:1:5600:aaaa::1/64"), n("2001:db8:1:5600:bbbb::2/64"), n("2001:db8:2::3/128")}
	if got := splitAddrs(addrs); !reflect.DeepEqual(got, []string{"192.168.1.40/24"}) {
		t.Errorf("IPv4: %v", got)
	}
	if got := splitAddrs6(addrs); !reflect.DeepEqual(got, []string{"2001:db8:1:5600::/64", "2001:db8:2::/64"}) {
		t.Errorf("IPv6 prefixes: %v", got)
	}
}
