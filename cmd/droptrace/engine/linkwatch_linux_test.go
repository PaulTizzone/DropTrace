// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// fakeNet makes a /sys/class/net and /proc/net for the adapter watcher.
func fakeNet(t *testing.T) (sys, proc string) {
	t.Helper()
	base := t.TempDir()
	sys, proc = filepath.Join(base, "sys"), filepath.Join(base, "proc")
	add := func(name, typ, oper string, extra ...string) {
		dir := filepath.Join(sys, name)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "type"), []byte(typ+"\n"), 0o644)
		os.WriteFile(filepath.Join(dir, "operstate"), []byte(oper+"\n"), 0o644)
		for _, e := range extra {
			os.MkdirAll(filepath.Join(dir, e), 0o755)
		}
	}
	add("lo", "772", "unknown")
	add("enp3s0", "1", "up", "device")
	add("wlp2s0", "1", "up", "device", "phy80211")
	add("wg0", "65534", "unknown")
	add("tailscale0", "1", "unknown")
	os.MkdirAll(proc, 0o755)
	os.WriteFile(filepath.Join(proc, "route"), []byte(
		"Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"+
			"enp3s0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"+
			"enp3s0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"), 0o644)
	os.WriteFile(filepath.Join(proc, "ipv6_route"), []byte(
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000064 00000001 00000000 00000003   wlp2s0\n"+
			"00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 ffffffff 00000001 00000000 00200200       lo\n"), 0o644)
	old1, old2 := sysClassNet, procNet
	sysClassNet, procNet = sys, proc
	t.Cleanup(func() { sysClassNet, procNet = old1, old2 })
	return sys, proc
}

// #21: Linux reads its adapters like Windows does.
func TestReadAdaptersLinux(t *testing.T) {
	sys, _ := fakeNet(t)
	ads := readAdapters()
	got := map[string]adapterState{}
	for _, a := range ads {
		got[a.name] = a
	}
	if len(got) != 2 {
		t.Fatalf("want enp3s0 and wlp2s0 only (no loopback, tunnel or VPN): %+v", ads)
	}
	if a := got["enp3s0"]; a.kind != "adapter" || !a.up || !a.gateway {
		t.Errorf("enp3s0: %+v", a)
	}
	if a := got["wlp2s0"]; a.kind != "wifi" || !a.up || !a.gateway { // its default route is IPv6
		t.Errorf("wlp2s0: %+v", a)
	}

	// A driver that doesn't report operstate: its carrier says.
	os.WriteFile(filepath.Join(sys, "enp3s0", "operstate"), []byte("unknown\n"), 0o644)
	os.WriteFile(filepath.Join(sys, "enp3s0", "carrier"), []byte("0\n"), 0o644)
	for _, a := range readAdapters() {
		if a.name == "enp3s0" && a.up {
			t.Error("carrier 0 counted as up")
		}
	}

	PlatformAdapters() // this machine's own adapters, against the fake folder: it runs
}

// The watcher's loop is the same on Windows and Linux.
func TestLinkTracker(t *testing.T) {
	lt := newLinkTracker(&config.Config{})
	eth := adapterState{name: "eth0", kind: "adapter", up: true}
	wifi := adapterState{name: "wlan0", kind: "wifi", up: true, gateway: true}

	// Not tracked until it has carried the internet; first looks are only noted.
	if ch := lt.step([]adapterState{eth, wifi}); len(ch) != 0 {
		t.Fatalf("first look reported %+v", ch)
	}
	eth.up, wifi.up, wifi.gateway = false, false, false
	ch := lt.step([]adapterState{eth, wifi})
	if len(ch) != 1 || ch[0].name != "wlan0" || ch[0].up {
		t.Fatalf("want wlan0 down only (eth0 never carried the internet): %+v", ch)
	}
	if a, ok := lt.wifiToWatch([]adapterState{eth, wifi}); !ok || a.name != "wlan0" {
		t.Fatal("the tracked Wi-Fi isn't watched")
	}
	wifi.up = true
	if ch := lt.step([]adapterState{eth, wifi}); len(ch) != 1 || !ch[0].up {
		t.Fatalf("want wlan0 up: %+v", ch)
	}

	// INTERFACE set: only that one.
	lt = newLinkTracker(&config.Config{Interface: "ETH0"})
	eth.up, eth.gateway = true, true
	lt.step([]adapterState{eth, wifi})
	wifi.up, eth.up = false, false
	if ch := lt.step([]adapterState{eth, wifi}); len(ch) != 1 || ch[0].name != "eth0" {
		t.Fatalf("INTERFACE=eth0: %+v", ch)
	}
}

func TestWifiQuality(t *testing.T) {
	for dBm, want := range map[int]int{-30: 100, -50: 100, -60: 80, -75: 50, -100: 0, -110: 0} {
		if got := wifiQuality(dBm); got != want {
			t.Errorf("%d dBm: %d%%, want %d%%", dBm, got, want)
		}
	}
}

// nlMsg is a netlink message as the kernel sends it.
func nlMsg(typ uint16, seq uint32, body []byte) []byte {
	b := make([]byte, syscall.NLMSG_HDRLEN)
	binary.LittleEndian.PutUint32(b[0:4], uint32(syscall.NLMSG_HDRLEN+len(body)))
	binary.LittleEndian.PutUint16(b[4:6], typ)
	binary.LittleEndian.PutUint32(b[8:12], seq)
	b = append(b, body...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func TestNl80211Parse(t *testing.T) {
	genl := []byte{nl80211CmdGetIface, 1, 0, 0}
	iface := append(append(genl, nlAttr(nl80211AttrIfindex, []byte{3, 0, 0, 0})...), nlAttr(nl80211AttrSSID, []byte("HomeNet"))...)
	signal := nlAttr(nl80211StaInfSignal, []byte{0xc3})                                            // -61 as s8
	staInfo := nlAttr(nl80211AttrStaInfo|0x8000, append(nlAttr(1, []byte{1, 2, 3, 4}), signal...)) // NLA_F_NESTED
	station := append([]byte{nl80211CmdGetSta, 1, 0, 0}, staInfo...)
	ack := nlMsg(syscall.NLMSG_ERROR, 5, make([]byte, 20))

	var out [][]byte
	done, err := parseGenl(append(append(nlMsg(0x1c, 4, iface), nlMsg(0x1c, 5, iface)...), ack...), 5, &out)
	if !done || err != nil || len(out) != 1 {
		t.Fatalf("done %v err %v: %d answers (an old sequence's must be skipped)", done, err, len(out))
	}
	if v, ok := nlFind(out[0], nl80211AttrSSID); !ok || string(v) != "HomeNet" {
		t.Fatalf("SSID %q", v)
	}

	out = nil
	if done, _ := parseGenl(nlMsg(0x1c, 6, station), 6, &out); done {
		t.Fatal("a dump ended before NLMSG_DONE")
	}
	if done, err := parseGenl(nlMsg(syscall.NLMSG_DONE, 6, []byte{0, 0, 0, 0}), 6, &out); !done || err != nil {
		t.Fatal("NLMSG_DONE didn't end the dump")
	}
	info, ok := nlFind(out[0], nl80211AttrStaInfo)
	if !ok {
		t.Fatal("no station info (nested flag not masked?)")
	}
	if v, ok := nlFind(info, nl80211StaInfSignal); !ok || int8(v[0]) != -61 {
		t.Fatalf("signal %v", v)
	}

	// An error answer is an error.
	errBody := make([]byte, 20)
	code := -int32(syscall.ENODEV)
	binary.LittleEndian.PutUint32(errBody[0:4], uint32(code))
	if _, err := parseGenl(nlMsg(syscall.NLMSG_ERROR, 7, errBody), 7, &out); err != syscall.ENODEV {
		t.Fatalf("error answer: %v", err)
	}

	// Damaged input never panics.
	parseGenl([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17}, 1, &out)
	nlFind([]byte{0xff, 0xff, 1, 0, 9}, 1)
	nlFind([]byte{2, 0, 1, 0}, 1)
	unpadded := nlMsg(0x1c, 8, []byte{1, 2, 3, 4, 5})
	binary.LittleEndian.PutUint32(unpadded[0:4], uint32(syscall.NLMSG_HDRLEN+5))
	parseGenl(unpadded[:syscall.NLMSG_HDRLEN+5], 8, &out) // a last message without its padding
}

// The real kernel: whatever this machine has (often no Wi-Fi, or no nl80211
// at all in a container), it answers quickly and never panics.
func TestNl80211Live(t *testing.T) {
	start := time.Now()
	nl80211Link(1)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %s", d)
	}
	// Generic netlink's own family is always there: asking for it must work
	// (answers are copied out of the buffer the next read reuses).
	c, err := dialGenl()
	if err != nil {
		t.Skip("no netlink here:", err)
	}
	defer c.close()
	if id, err := c.family("nlctrl"); err != nil || id != genlIDCtrl {
		t.Fatalf("nlctrl: %d, %v", id, err)
	}
}

// #102, #103: an adapter's counters, and a network card's speed and duplex.
func TestReadStatsLinux(t *testing.T) {
	sys, _ := fakeNet(t)
	put := func(name string, files map[string]string) {
		os.MkdirAll(filepath.Join(sys, name, "statistics"), 0o755)
		for f, v := range files {
			os.WriteFile(filepath.Join(sys, name, f), []byte(v+"\n"), 0o644)
		}
	}
	stats := map[string]string{"statistics/rx_bytes": "1000", "statistics/tx_bytes": "2000", "statistics/rx_errors": "3",
		"statistics/tx_errors": "4", "statistics/rx_crc_errors": "1", "carrier_changes": "6", "speed": "1000", "duplex": "full"}
	put("enp3s0", stats)
	put("tailscale0", stats) // no device folder: a virtual adapter
	want := adapterStats{ok: true, rxBytes: 1000, txBytes: 2000, rxErr: 3, txErr: 4, crc: 1, carrierChanges: 6, mbps: 1000, duplex: "full"}
	if got := readStats(adapterState{name: "enp3s0"}); got != want {
		t.Errorf("network card: %+v", got)
	}
	want.mbps, want.duplex = 0, ""
	if got := readStats(adapterState{name: "tailscale0"}); got != want {
		t.Errorf("virtual adapter: %+v", got)
	}
	put("enp3s0", map[string]string{"speed": "-1", "duplex": "unknown", "carrier_changes": "x"})
	if got := readStats(adapterState{name: "enp3s0"}); got.mbps != 0 || got.duplex != "" || got.carrierChanges != -1 || !got.ok {
		t.Errorf("link down: %+v", got)
	}
	if got := readStats(adapterState{name: "wlp2s0"}); got.ok {
		t.Errorf("no statistics: %+v", got)
	}
}
