// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The server's page is the shared dashboard, read-only, fed by the running
// monitor: live status works, the Settings API doesn't exist, and metrics
// show the monitor's numbers.
func TestServerPageIsReadOnlyAndLive(t *testing.T) {
	m, _, _, targets := engine.FakeMonitor(t)
	store, err := logstore.NewStore(m.Cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m.Store = store
	// The status is the analyser's reading of the raw log: one round.
	now := time.Now()
	store.StartRaw(now.Add(-2*time.Second), logstore.SettingsLine(m.Cfg, false))
	m.Mu.Lock()
	m.ProcessRound(now.Add(-time.Second), []engine.PingResult{{P: targets[0], OK: true, RTT: 12.5}, {P: targets[1], OK: true, RTT: 9}})
	m.Mu.Unlock()
	m.Live = analyser.StartLive(m.Cfg, nil, analyser.LiveOut{Events: store.Events, System: store.System})
	defer m.Live.Stop()

	a := NewApp("")
	a.mon, a.ReadOnly = m, true
	srv := httptest.NewServer(a.Routes())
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
	var s engine.StatusSnapshot
	if code != 200 || json.Unmarshal([]byte(body), &s) != nil {
		t.Fatalf("status: %d %s", code, body)
	}
	if s.Service != "running" || s.Stale || !s.WebPage || len(s.Probes) != 2 || s.Probes[0].RTT != 12.5 {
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
	if !strings.Contains(rec.Body.String(), `droptrace_probe_rtt_ms{probe="Google",kind="target",ip="8.8.8.8"} 12.5`) {
		t.Errorf("metrics:\n%s", rec.Body.String())
	}
}

// WEB_USER and WEB_PASSWORD put a login in front of the page.
func TestWebLogin(t *testing.T) {
	ok := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("page")) })
	srv := httptest.NewServer(withLogin("paul", NewWebCredentials("paul", testPasswordHash(t, "s3cret"), ""), nil, ok))
	defer srv.Close()
	try := func(user, pass string, send bool) int {
		req, _ := http.NewRequest("GET", srv.URL+"/api/status", nil)
		if send {
			req.SetBasicAuth(user, pass)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if c := try("", "", false); c != http.StatusUnauthorized {
		t.Errorf("no login: %d", c)
	}
	if c := try("paul", "wrong", true); c != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", c)
	}
	if c := try("paul", "s3cret", true); c != 200 {
		t.Errorf("right login: %d", c)
	}
	if withLogin("", nil, nil, ok) == nil {
		t.Error("no user means no login")
	}
}

// Without a login, the web page's reports leave out the service details.
func TestWebPageHidesServiceWithoutLogin(t *testing.T) {
	m, _, _, _ := engine.FakeMonitor(t)
	store, err := logstore.NewStore(m.Cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m.Store = store
	m.Cfg.Service = config.ServiceDetails{Customer: "Paul", ServiceID: "AVCZQX987654"}
	a := NewApp("")
	a.mon, a.ReadOnly, a.hideService = m, true, true
	now := time.Now()
	rep := a.report(now.Add(-time.Hour), now, time.Second, nil)
	if rep == nil || rep.Service.ServiceID != "" || !rep.ServiceHidden {
		t.Errorf("service should be hidden: %+v", rep)
	}
	// Every download must leave it out too, including the files in the ZIP.
	h := a.Routes()
	for _, path := range []string{"/export/report.pdf", "/export/summary.txt", "/export/table.csv?table=incidents", "/export/table.csv?table=events", "/export/logs.zip"} {
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, httptest.NewRequest("GET", path, nil))
		if rw.Code != 200 {
			t.Fatalf("%s: status %d", path, rw.Code)
		}
		body := rw.Body.Bytes()
		if bytes.Contains(body, []byte("ZQX987")) {
			t.Errorf("%s includes the service number", path)
		}
		if !strings.HasPrefix(path, "/export/logs.zip") {
			continue
		}
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			rc.Close()
			if bytes.Contains(b, []byte("ZQX987")) {
				t.Errorf("%s in the ZIP includes the service number", f.Name)
			}
		}
	}
}

// The web page answers GET and HEAD only, with security headers.
func TestWebGuard(t *testing.T) {
	h := webGuard(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("ok")) }), false)
	for method, want := range map[string]int{"GET": 200, "HEAD": 200, "POST": 405, "DELETE": 405, "PUT": 405} {
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, httptest.NewRequest(method, "/api/status", nil))
		if rw.Code != want {
			t.Errorf("%s: got %d, want %d", method, rw.Code, want)
		}
		if rw.Header().Get("X-Content-Type-Options") != "nosniff" || rw.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: security headers missing", method)
		}
	}
}
