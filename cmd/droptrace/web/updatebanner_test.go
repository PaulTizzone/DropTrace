// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// The update banner (#81): the web page and the desktop app both have it;
// its release link is only ever one of DropTrace's own release pages, and
// Install update is offered only where the desktop app says it can.
func TestUpdateBanner(t *testing.T) {
	old := about.Version
	t.Cleanup(func() { about.Version = old; update.Remember(nil) })
	about.Version = "v0.5.1-beta"

	get := func(a *App) updateBannerInfo {
		t.Helper()
		rec := httptest.NewRecorder()
		a.Routes().ServeHTTP(rec, httptest.NewRequest("GET", "/app/update", nil))
		var u updateBannerInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
			t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
		}
		return u
	}
	web := NewApp(filepath.Join(t.TempDir(), "droptrace.conf"))
	web.ReadOnly = true

	update.Remember(nil)
	if u := get(web); u.Available {
		t.Errorf("nothing checked: %+v", u)
	}
	update.Remember(&update.ReleaseInfo{Version: "v0.6.0-beta", URL: "https://github.com/PaulTizzone/droptrace/releases/tag/v0.6.0-beta"})
	u := get(web)
	if !u.Available || u.Latest != "v0.6.0-beta" || u.Current != "v0.5.1-beta" || u.URL != "https://github.com/PaulTizzone/droptrace/releases/tag/v0.6.0-beta" || u.How == nil || u.How.Text == "" || u.Install {
		t.Errorf("web page: %+v", u)
	}
	update.Remember(&update.ReleaseInfo{Version: "v0.6.0-beta", URL: "https://example.com/evil"})
	if u := get(web); u.URL != releasesPage+"latest" {
		t.Errorf("a release link elsewhere was passed on: %q", u.URL)
	}
	// A security update says what it fixes (#147); one that couldn't be
	// checked says so.
	update.Remember(&update.ReleaseInfo{Version: "v0.6.0-beta", Fixes: []update.SecurityFix{{Version: "v0.6.0-beta", Text: "What was wrong."}}})
	if u := get(web); u.Security != "What was wrong." || u.Unchecked {
		t.Errorf("a security update: %+v", u)
	}
	update.Remember(&update.ReleaseInfo{Version: "v0.6.0-beta", FixesUnknown: errors.New("no file")})
	if u := get(web); u.Security != "" || !u.Unchecked {
		t.Errorf("one that couldn't be checked: %+v", u)
	}

	// The desktop app offers Install update only when it can run it.
	app := NewApp(filepath.Join(t.TempDir(), "droptrace.conf"))
	app.Native = http.NotFoundHandler()
	ready := false
	app.UpdateReady = func() bool { return ready }
	if u := get(app); !u.Available || u.Install {
		t.Errorf("app, not ready: %+v", u)
	}
	ready = true
	if u := get(app); !u.Install {
		t.Errorf("app, ready: %+v", u)
	}
}
