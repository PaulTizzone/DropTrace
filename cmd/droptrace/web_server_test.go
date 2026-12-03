//go:build web

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The server's page is the shared dashboard, read-only, fed by the running
// monitor: live status works, the Settings API doesn't exist, and metrics
// show the monitor's numbers.
func TestServerPageIsReadOnlyAndLive(t *testing.T) {
	m, _, _, targets := fakeMonitor(t)
	store, err := NewStore(m.cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m.store, m.notify = store, NewNotifier(m.cfg)
	targets[0].lastOK, targets[0].lastRTT = true, 12.5

	a := newApp("")
	a.mon, a.readOnly = m, true
	srv := httptest.NewServer(a.routes())
	defer srv.Close()

	get := func(path string) (int, string) {
		r, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	code, body := get("/api/status")
	var s StatusSnapshot
	if code != 200 || json.Unmarshal([]byte(body), &s) != nil {
		t.Fatalf("status: %d %s", code, body)
	}
	if s.Service != "running" || s.Stale || s.Edition != "server" || len(s.Probes) != 5 {
		t.Errorf("status should come live from the monitor: %+v", s)
	}
	if code, _ := get("/app/settings"); code == 200 {
		t.Error("the server's page must not offer the Settings API")
	}
	if code, body := get("/"); code != 200 || !strings.Contains(body, "DropTrace") {
		t.Errorf("page: %d", code)
	}

	rec := httptest.NewRecorder()
	writeMetrics(rec, m)
	if !strings.Contains(rec.Body.String(), `droptrace_probe_rtt_ms{probe="",kind="target",ip="8.8.8.8"} 12.5`) {
		t.Errorf("metrics:\n%s", rec.Body.String())
	}
}
