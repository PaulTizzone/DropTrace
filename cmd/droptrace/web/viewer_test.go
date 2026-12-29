// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

func TestViewerGuard(t *testing.T) {
	var last atomic.Int64
	ok := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte("page")) })
	h := ViewerGuard(ok, "127.0.0.1:5000", "k123", &last)
	do := func(method, target, host, cookie, ctype string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		r.Host = host
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: localCookie(viewerCookie, "127.0.0.1:5000"), Value: cookie})
		}
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		return rw
	}
	if c := do("GET", "/", "evil.example:5000", "k123", "").Code; c != 403 {
		t.Errorf("other host: %d", c)
	}
	if c := do("GET", "/api/status", "127.0.0.1:5000", "", "").Code; c != 403 {
		t.Errorf("no cookie: %d", c)
	}
	if c := do("GET", "/?key=wrong", "127.0.0.1:5000", "", "").Code; c != 403 {
		t.Errorf("wrong key: %d", c)
	}
	rw := do("GET", "/?key=k123", "127.0.0.1:5000", "", "")
	if rw.Code != 303 || !strings.Contains(rw.Header().Get("Set-Cookie"), "HttpOnly") || !strings.Contains(rw.Header().Get("Set-Cookie"), "SameSite=Strict") {
		t.Errorf("key: %d %v", rw.Code, rw.Header())
	}
	if c := do("GET", "/api/status", "127.0.0.1:5000", "k123", "").Code; c != 200 {
		t.Errorf("with the cookie: %d", c)
	}
	if c := do("POST", "/viewer/open", "127.0.0.1:5000", "k123", "text/plain").Code; c != 405 {
		t.Errorf("form POST: %d", c)
	}
	if c := do("POST", "/viewer/open", "127.0.0.1:5000", "k123", "application/json").Code; c != 200 {
		t.Errorf("JSON POST: %d", c)
	}
	if c := do("POST", "/export/logs.zip", "127.0.0.1:5000", "k123", "application/json").Code; c != 405 {
		t.Errorf("other POST: %d", c)
	}
}

func TestViewerPageStatus(t *testing.T) {
	keepZone(t)
	dir := t.TempDir()
	writeTwoDropouts(t, dir)
	src, err := analyser.OpenViewerSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	old := human.ClockNow
	human.ClockNow = func() time.Time { return src.AsAt }
	defer func() { human.ClockNow = old }()
	a := &App{Fixed: true, ReadOnly: true, Viewer: src}
	h := a.Routes()
	status, _, body := ServeInProcess(h, "GET", "/api/status", nil)
	if status != 200 || !bytes.Contains(body, []byte(`"viewer":{`)) || bytes.Contains(body, []byte(`"web_page":true`)) {
		t.Errorf("status %d %s", status, body)
	}
	// The Overview shows the connection as the logs end.
	var st engine.StatusSnapshot
	if json.Unmarshal(body, &st) != nil || st.Stale || len(st.Probes) == 0 || st.Probes[len(st.Probes)-1].Spark == nil {
		t.Errorf("the Viewer's status should have the probes as at the end of the logs: %s", body)
	}
	// "24h" is the 24 hours up to the end of the logs, not up to now.
	status, _, body = ServeInProcess(h, "GET", "/api/report?range=24h", nil)
	if status != 200 || !bytes.Contains(body, []byte(`"dropouts":2`)) {
		t.Errorf("report %d %.300s", status, body)
	}
	for _, p := range []string{"/app/settings", "/app/native/service"} {
		if status, _, _ := ServeInProcess(h, "GET", p, nil); status != 404 {
			t.Errorf("%s: %d", p, status)
		}
	}
}
