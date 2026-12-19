// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// A TLS outage is connections opening with no handshake completing (#105).
// A set where no connection opened is a TCP matter: it neither starts nor
// ends one. It ends when the first handshake completed.
func TestTLSOutage(t *testing.T) {
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var recs []logstore.Rec
	var lines []string
	a := New(cfg, nil, Out{Rec: func(r logstore.Rec) { recs = append(recs, r) }, Line: func(t time.Time, l string) {
		lines = append(lines, l)
	}})
	at := func(i int) time.Time { return time.Unix(vBase+int64(i), 0) }
	stalled := []logstore.TLSCheck{{Label: "1.1.1.1:443", Connected: true, ConnectMs: 9.8, Err: "timed out"}, {Label: "8.8.8.8:443", Connected: true, ConnectMs: 10.1, Err: "connection reset"}}
	noConn := []logstore.TLSCheck{{Label: "1.1.1.1:443", Err: "timed out"}, {Label: "8.8.8.8:443", Err: "timed out"}}
	oneOK := []logstore.TLSCheck{{Label: "1.1.1.1:443", Connected: true, ConnectMs: 9.8, OK: true, Ms: 2400}, {Label: "8.8.8.8:443", Connected: true, ConnectMs: 10.1, Err: "timed out"}}
	a.start(at(0), "test")
	a.tls(at(10), noConn)
	if a.tlsOut.down {
		t.Fatal("no connection opened: a TLS outage started")
	}
	a.tls(at(40), stalled)
	if !a.tlsOut.down || !a.tlsOut.start.Equal(at(40)) {
		t.Fatalf("handshakes failing: outage %+v", a.tlsOut)
	}
	a.tls(at(70), noConn)
	if !a.tlsOut.down {
		t.Fatal("a set with no connection ended the TLS outage")
	}
	a.tls(at(100), oneOK)
	n := 0
	for _, r := range recs {
		if r.Type == "tls" {
			n++
			if r.Start != vBase+40 || r.End != vBase+102 {
				t.Errorf("TLS outage from +%d to +%d, want +40 to +102 (when the handshake completed)", r.Start-vBase, r.End-vBase)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d TLS outage records, want 1", n)
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{"*** TLS FAILING *** connections opened, but no TLS handshake completed", "TLS FAILING ENDED",
		"EVENT medium TLS failing: 2 of 2 TLS checks failed: 1.1.1.1:443 (no connection: timed out)"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if len(a.tlsNow) != 2 || !a.tlsNow[0].OK {
		t.Errorf("the latest checks for the status: %+v", a.tlsNow)
	}
}

// A change in the largest size that got through is an event; a failed test
// isn't, and doesn't count as the size to compare with.
func TestMTUChanged(t *testing.T) {
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var recs []logstore.Rec
	a := New(cfg, nil, Out{Rec: func(r logstore.Rec) { recs = append(recs, r) }})
	at := func(i int) time.Time { return time.Unix(vBase+int64(i), 0) }
	a.start(at(0), "test")
	a.mtu(at(20), netprobe.MTUResult{Dst: "8.8.8.8", Largest: 1500})
	a.mtu(at(3620), netprobe.MTUResult{Dst: "8.8.8.8", Err: "no reply at 576 bytes"})
	a.mtu(at(7220), netprobe.MTUResult{Dst: "8.8.8.8", Largest: 1500})
	a.mtu(at(10820), netprobe.MTUResult{Dst: "8.8.8.8", Largest: 1492, Next: 1493, By: "100.66.12.1", NextHop: 1492})
	var got []logstore.Rec
	for _, r := range recs {
		if r.Type == "mtu" {
			got = append(got, r)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%d path MTU changes, want 1: %+v", len(got), got)
	}
	if got[0].Detail != "from 1500 to 1492 bytes (to 8.8.8.8)" ||
		got[0].Verdict != "The largest ping that got through to 8.8.8.8 with don't-fragment set was 1492 bytes; 100.66.12.1 refused 1493 bytes, giving its next hop's MTU as 1492." {
		t.Errorf("path MTU change: %+v", got[0])
	}
	if a.mtuNow == nil || a.mtuNow.Largest != 1492 || a.mtuNow.At != vBase+10820 {
		t.Errorf("the latest test for the status: %+v", a.mtuNow)
	}
	// The size carries on to the next run of the monitor.
	a.start(at(11000), "test")
	a.mtu(at(11020), netprobe.MTUResult{Dst: "8.8.8.8", Largest: 1492, Next: 1493})
	for _, r := range recs[len(recs)-1:] {
		if r.Type == "mtu" && r.U > vBase+11000 {
			t.Errorf("an unchanged size after a restart was an event: %+v", r)
		}
	}
}
