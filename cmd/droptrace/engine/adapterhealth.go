// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows || linux

package engine

import (
	"math"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// What the adapter carrying the internet says about itself, beside the
// watcher's up and down (linkwatch.go): its traffic (TRAFFIC, #102), its link
// speed, errors and drops too brief for a 3-second look (ADAPTER, #103), and
// its addresses (ADDRESS, #104). Each platform reads its counters its own way
// (readStats); the rest is here, shared.

// adapterStats is an adapter's counters at one look.
type adapterStats struct {
	ok               bool
	rxBytes, txBytes uint64
	rxErr, txErr     uint64
	crc              int64  // receive errors that failed their checksum; -1 when not known
	carrierChanges   int64  // times the link went up or down; -1 when not known
	mbps             int    // a network card's link speed; 0 when not known, or a virtual adapter
	duplex           string // "full" or "half"; "" when not known
}

// ---- Traffic (#102) ----

// trafficEvery is how often a TRAFFIC line is written.
const trafficEvery = 10 * time.Second

type trafficSum struct {
	prevIn, prevOut uint64
	prevAt          time.Time
	in, out         uint64  // bytes in the window
	secs            float64 // the time the window's samples cover
	peakIn, peakOut float64 // Mbps
}

// trafficTracker takes the adapters' byte counters every second, and every
// 10 seconds says each one's average and busiest second.
type trafficTracker struct {
	start time.Time
	sums  map[string]*trafficSum
}

func mbps(bytes uint64, secs float64) float64 {
	if secs <= 0 {
		return 0
	}
	return math.Round(float64(bytes)*8/secs/1e4) / 100
}

// sample takes one look at an adapter's counters.
func (tt *trafficTracker) sample(now time.Time, name string, s adapterStats) {
	if tt.sums == nil {
		tt.sums, tt.start = map[string]*trafficSum{}, now
	}
	sum := tt.sums[name]
	if sum == nil {
		sum = &trafficSum{}
		tt.sums[name] = sum
	}
	// A sample counts when the last was about a second ago and the counters
	// only went up (they start again when an adapter is reset).
	if dt := now.Sub(sum.prevAt).Seconds(); !sum.prevAt.IsZero() && dt >= 0.5 && dt <= 3 && s.rxBytes >= sum.prevIn && s.txBytes >= sum.prevOut {
		in, out := s.rxBytes-sum.prevIn, s.txBytes-sum.prevOut
		sum.in, sum.out, sum.secs = sum.in+in, sum.out+out, sum.secs+dt
		sum.peakIn, sum.peakOut = max(sum.peakIn, mbps(in, dt)), max(sum.peakOut, mbps(out, dt))
	}
	sum.prevIn, sum.prevOut, sum.prevAt = s.rxBytes, s.txBytes, now
}

// due returns the window's lines once it's 10 seconds long, and starts the
// next. An adapter whose samples cover less than half the window has none.
func (tt *trafficTracker) due(now time.Time) []logstore.Traffic {
	// Half a second's slack: the ticks don't land exactly a second apart.
	if tt.sums == nil || now.Sub(tt.start) < trafficEvery-500*time.Millisecond {
		return nil
	}
	var out []logstore.Traffic
	for name, s := range tt.sums {
		if s.secs >= trafficEvery.Seconds()/2 {
			out = append(out, logstore.Traffic{Adapter: name, In: mbps(s.in, s.secs), Out: mbps(s.out, s.secs), PeakIn: s.peakIn, PeakOut: s.peakOut})
		}
		if now.Sub(s.prevAt) > 3*time.Second {
			delete(tt.sums, name) // not looked at this window: gone or down
			continue
		}
		s.in, s.out, s.secs, s.peakIn, s.peakOut = 0, 0, 0, 0, 0
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Adapter < out[j].Adapter })
	tt.start = now
	return out
}

// ---- Health (#103) ----

// errorsEvery is how often the error counters are checked.
const errorsEvery = time.Minute

type healthLast struct {
	up             bool
	carrierChanges int64
	mbps           int
	duplex         string
	errAt          time.Time
	rxErr, txErr   uint64
	crc            int64
}

// healthTracker follows each adapter's link speed, errors and link drops.
type healthTracker struct{ last map[string]*healthLast }

// step takes a look at an adapter (every 3 seconds) and returns the ADAPTER
// lines it calls for: its link speed at the first look and when it changes
// (wired network cards), the drops between this look and the last, and
// its errors once a minute, when there were any.
func (ht *healthTracker) step(now time.Time, a adapterState, s adapterStats) []logstore.AdapterHealth {
	if !s.ok {
		return nil
	}
	if ht.last == nil {
		ht.last = map[string]*healthLast{}
	}
	l, seen := ht.last[a.name]
	if !seen {
		l = &healthLast{up: a.up, carrierChanges: s.carrierChanges, errAt: now, rxErr: s.rxErr, txErr: s.txErr, crc: s.crc}
		ht.last[a.name] = l
	}
	var out []logstore.AdapterHealth
	if a.up && a.kind == "adapter" && s.mbps > 0 && (s.mbps != l.mbps || s.duplex != l.duplex) {
		out = append(out, logstore.AdapterHealth{Adapter: a.name, What: "link", Mbps: s.mbps, Duplex: s.duplex, WasMbps: l.mbps, WasDuplex: l.duplex})
		l.mbps, l.duplex = s.mbps, s.duplex
	}
	// Each drop is two carrier changes, down and up; a change the watcher
	// saw itself (up to down, or back) isn't one.
	if seen && s.carrierChanges >= 0 && l.carrierChanges >= 0 && s.carrierChanges > l.carrierChanges {
		n := s.carrierChanges - l.carrierChanges
		if a.up != l.up {
			n--
		}
		if n >= 2 {
			out = append(out, logstore.AdapterHealth{Adapter: a.name, What: "dropped", Drops: int(n / 2)})
		}
	}
	l.up, l.carrierChanges = a.up, s.carrierChanges
	if now.Sub(l.errAt) >= errorsEvery {
		if s.rxErr >= l.rxErr && s.txErr >= l.txErr && (s.rxErr > l.rxErr || s.txErr > l.txErr) {
			h := logstore.AdapterHealth{Adapter: a.name, What: "errors", Secs: int(now.Sub(l.errAt).Round(time.Second).Seconds()),
				Receive: count(s.rxErr - l.rxErr), Send: count(s.txErr - l.txErr), CRC: -1}
			if s.crc >= 0 && l.crc >= 0 && s.crc >= l.crc {
				h.CRC = s.crc - l.crc
			}
			out = append(out, h)
		}
		l.errAt, l.rxErr, l.txErr, l.crc = now, s.rxErr, s.txErr, s.crc
	}
	return out
}

// count is a counter's change as an int64, capped.
func count(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// ---- Addresses (#104) ----

// adapterAddrs are an adapter's IPv4 addresses and the /64 prefixes of its
// global IPv6 addresses (temporary addresses share their prefix), sorted.
func adapterAddrs(name string) (v4, v6 []string, ok bool) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return nil, nil, false
	}
	addrs, err := i.Addrs()
	if err != nil {
		return nil, nil, false
	}
	return splitAddrs(addrs), splitAddrs6(addrs), true
}

func splitAddrs(addrs []net.Addr) []string {
	var out []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			out = append(out, n.String())
		}
	}
	sort.Strings(out)
	return out
}

func splitAddrs6(addrs []net.Addr) []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() != nil || !n.IP.IsGlobalUnicast() || n.IP.IsPrivate() {
			continue
		}
		p := (&net.IPNet{IP: n.IP.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}).String()
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

type addrState struct {
	written, pending []string
	known, hasPend   bool
}

// addrTracker writes an adapter's addresses once they've held for two looks
// in a row: an adapter coming up has none for a moment, and that isn't a change.
type addrTracker struct{ m map[string]*addrState }

func (at *addrTracker) step(name string, v6 bool, now []string) (logstore.Address, bool) {
	if at.m == nil {
		at.m = map[string]*addrState{}
	}
	key := name + "|v4"
	if v6 {
		key = name + "|v6"
	}
	s := at.m[key]
	if s == nil {
		s = &addrState{}
		at.m[key] = s
	}
	if s.known && sameList(now, s.written) {
		s.hasPend = false
		return logstore.Address{}, false
	}
	if !s.hasPend || !sameList(now, s.pending) {
		s.pending, s.hasPend = now, true
		return logstore.Address{}, false
	}
	// IPv6 with no prefix at the start says nothing: most connections have none.
	if !s.known && v6 && len(now) == 0 {
		s.written, s.known, s.hasPend = now, true, false
		return logstore.Address{}, false
	}
	a := logstore.Address{Adapter: name, IPv6: v6, Now: now, Was: s.written, Changed: s.known}
	s.written, s.known, s.hasPend = now, true, false
	return a, true
}

// down forgets an adapter's waiting change: its addresses are looked at
// only while it's up.
func (at *addrTracker) down(name string) {
	for _, k := range []string{name + "|v4", name + "|v6"} {
		if s := at.m[k]; s != nil {
			s.hasPend = false
		}
	}
}

func sameList(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

// ---- The watcher ----

// adapterWatch follows the adapters carrying the internet for the traffic,
// health and address lines.
type adapterWatch struct {
	traffic, health, addrs bool // the lines to write
	watch                  bool // sample the traffic: for its lines, or for the scheduled speed tests (#162)

	mu       sync.Mutex
	watching []adapterState // tracked and up: the traffic sampler's adapters

	ht healthTracker
	at addrTracker
}

// look runs with the adapter watcher, every 3 seconds, over the adapters
// that have carried the internet.
func (aw *adapterWatch) look(now time.Time, m *Monitor, tracked []adapterState) {
	var up []adapterState
	var lines []string
	for _, a := range tracked {
		if a.up {
			up = append(up, a)
		}
		if aw.health {
			for _, h := range aw.ht.step(now, a, readStats(a)) {
				lines = append(lines, logstore.AdapterHealthLine(h))
			}
		}
		if !aw.addrs {
			continue
		}
		if !a.up {
			aw.at.down(a.name)
			continue
		}
		if v4, v6, ok := adapterAddrs(a.name); ok {
			if ad, ok := aw.at.step(a.name, false, v4); ok {
				lines = append(lines, logstore.AddressLine(ad))
			}
			if ad, ok := aw.at.step(a.name, true, v6); ok {
				lines = append(lines, logstore.AddressLine(ad))
			}
		}
	}
	aw.mu.Lock()
	aw.watching = up
	aw.mu.Unlock()
	m.RawLines(now, lines)
}

// sampleTraffic runs every second.
func (aw *adapterWatch) sampleTraffic(now time.Time, m *Monitor, tt *trafficTracker) {
	aw.mu.Lock()
	ads := aw.watching
	aw.mu.Unlock()
	for _, a := range ads {
		if s := readStats(a); s.ok {
			tt.sample(now, a.name, s)
		}
	}
	var lines []string
	due := tt.due(now)
	m.noteTraffic(now, due)
	if aw.traffic {
		for _, t := range due {
			lines = append(lines, logstore.TrafficLine(t))
		}
	}
	m.RawLines(now, lines)
}
