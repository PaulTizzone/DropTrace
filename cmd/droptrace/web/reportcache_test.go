// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// A report is kept for its few seconds and then let go of, and a download
// lets go of what's kept first: a long period's held on to, one more at every
// refresh, ran a container out of memory (#141).
func TestReportsLetGo(t *testing.T) {
	m, _, _, _ := engine.FakeMonitor(t)
	store, err := logstore.NewStore(m.Cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m.Store = store
	a := NewApp("")
	a.mon = m
	kept := func() int { a.Mu.Lock(); defer a.Mu.Unlock(); return len(a.cache) }
	now := time.Now()
	from := now.AddDate(0, 0, -2)

	first := a.report(from, now, time.Minute, nil)
	if a.report(from, now, time.Minute, nil) != first {
		t.Error("the report wasn't kept for its time")
	}
	a.report(from.Add(-time.Hour), now, time.Nanosecond, nil)
	if n := kept(); n != 2 {
		t.Errorf("%d reports kept, want 2", n)
	}
	a.report(from.Add(-2*time.Hour), now, time.Minute, nil)
	if n := kept(); n != 2 {
		t.Errorf("%d reports kept, want 2: the one past its time should be gone", n)
	}
	cfg, store := a.Config()
	if a.forDownload(cfg, store, from, now, nil) == nil || kept() != 0 {
		t.Errorf("%d reports kept during a download, want none", kept())
	}

	a.report(from, now, time.Millisecond, nil) // nothing asked for after it
	for end := time.Now().Add(5 * time.Second); kept() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a report past its time stays until the next one is asked for")
		}
	}
}
