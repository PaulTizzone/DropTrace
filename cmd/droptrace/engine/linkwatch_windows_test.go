// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"net/http"
	"testing"
	"time"
)

// #102, #103: GetIfEntry2's counters for the adapters that are up, read at
// MIB_IF_ROW2's offsets, count bytes as they go by.
func TestReadStatsWindows(t *testing.T) {
	n := 0
	for _, a := range readAdapters() {
		if !a.up || !a.gateway {
			continue
		}
		n++
		before := readStats(a)
		if !before.ok || before.rxBytes == 0 || before.txBytes == 0 || before.crc != -1 || before.carrierChanges != -1 {
			t.Fatalf("%s: %+v", a.name, before)
		}
		if r, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://www.msftconnecttest.com/connecttest.txt"); err == nil {
			r.Body.Close()
		}
		after := readStats(a)
		if after.rxBytes <= before.rxBytes || after.txBytes <= before.txBytes {
			t.Errorf("%s: counters didn't move: %+v then %+v", a.name, before, after)
		}
		t.Logf("%s (%s): %+v", a.name, a.kind, after)
	}
	if n == 0 {
		t.Skip("no adapter carrying the internet")
	}
}
