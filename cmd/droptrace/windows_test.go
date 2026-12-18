// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/window"
)

// These run on Windows only (GitHub Actions' windows-latest runner).

func TestPingLoopback(t *testing.T) {
	p, err := netprobe.NewPinger("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, ok, err := p.Probe(net.ParseIP("127.0.0.1"), 0, 2*time.Second)
	if err != nil || !ok || r.Kind != netprobe.KindEcho || !r.From.Equal(net.ParseIP("127.0.0.1").To4()) {
		t.Fatalf("ping 127.0.0.1: %+v ok=%v err=%v", r, ok, err)
	}
	// Many at once, as the monitor and traceroute do.
	done := make(chan bool, 20)
	for i := 0; i < 20; i++ {
		go func() {
			_, ok, _ := p.Probe(net.ParseIP("127.0.0.1"), 0, 2*time.Second)
			done <- ok
		}()
	}
	for i := 0; i < 20; i++ {
		if !<-done {
			t.Error("a concurrent ping failed")
		}
	}
	// A TEST-NET address that nothing answers: no reply, no error, no hang.
	start := time.Now()
	if _, ok, _ := p.Probe(net.ParseIP("192.0.2.1"), 0, 500*time.Millisecond); ok {
		t.Error("192.0.2.1 answered")
	}
	if time.Since(start) > 3*time.Second {
		t.Error("the timeout wasn't respected")
	}
}

func TestPingIPv6Loopback(t *testing.T) {
	p, err := netprobe.NewPinger("", true)
	if err != nil || !p.Has6() {
		t.Skip("no IPv6 ICMP on this machine")
	}
	if _, ok, _ := p.Probe(net.ParseIP("::1"), 0, 2*time.Second); !ok {
		t.Error("ping ::1 failed")
	}
}

func TestDefaultGateway(t *testing.T) {
	gw := netprobe.DefaultGateway("")
	t.Logf("gateway: %v", gw)
	if gw == nil {
		t.Skip("no default route on this runner")
	}
	if gw.To4() == nil {
		t.Errorf("gateway %v isn't IPv4", gw)
	}
}

func TestAdaptersAndDisk(t *testing.T) {
	ads := engine.ListAdaptersPlatform()
	if len(ads) == 0 {
		t.Error("no network adapters found")
	}
	for _, a := range ads {
		t.Logf("%+v", a)
	}
	free, total, err := platform.DiskSpace(os.TempDir())
	if err != nil || total == 0 || free > total {
		t.Errorf("diskSpace: %d of %d, %v", free, total, err)
	}
}

func TestW32TimeParsing(t *testing.T) {
	cases := map[string]int{
		"Leap Indicator: 0(no warning)\r\nSource: time.windows.com,0x9\r\n":                1,
		"Leap Indicator: 3(not synchronized)\r\nSource: Local CMOS Clock\r\n":              0,
		"Source: Free-running System Clock\r\n":                                            0,
		"The following error occurred: The service has not been started. (0x80070426)\r\n": -1,
		"Source: VM IC Time Synchronization Provider\r\nLeap Indicator: 0(no warning)":     1,
	}
	for out, want := range cases {
		if got, _ := platform.ParseW32TimeStatus(out, nil); got != want {
			t.Errorf("%q: got %d, want %d", out, got, want)
		}
	}
}

func TestEventLogDoesNotPanic(t *testing.T) {
	platform.LogInfo("droptrace test run: you can ignore this entry.")
}

func TestServiceStateWhenNotInstalled(t *testing.T) {
	if s := platform.ServiceStateText(); s == "" {
		t.Error("empty service state")
	}
}

func TestIconsLoad(t *testing.T) {
	for _, s := range []window.IconState{window.IconApp, window.IconUp, window.IconDegraded, window.IconDown, window.IconStopped} {
		if h := window.MakeIcon(s, 16); h == 0 {
			t.Errorf("icon %d didn't load", s)
		} else {
			platform.ProcDestroyIcon.Call(h)
		}
	}
	ico := filepath.Join(t.TempDir(), "app.ico")
	if cmdIcon("", []string{"--out", ico}) != 0 {
		t.Fatal("icon --out failed")
	}
	if fi, err := os.Stat(ico); err != nil || fi.Size() < 1000 {
		t.Errorf("app.ico: %v", err)
	}
}
