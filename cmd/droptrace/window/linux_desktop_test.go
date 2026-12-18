// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package window

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

type fakeUI struct{ saveTo string }

func (f *fakeUI) PickFolder(string) (string, bool) { return "/tmp", true }
func (f *fakeUI) SaveFile(name string) (string, bool) {
	if f.saveTo == "" {
		return "", false
	}
	return filepath.Join(f.saveTo, name), true
}

// The Linux desktop app answers the page exactly like the Windows one: the
// same bridge messages, Save As for exports, and the Settings API.
func TestLinuxDesktopBridge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "droptrace.conf")
	os.WriteFile(cfgPath, []byte("CONFIG_VERSION=\"1\"\nLOG_DIR=\""+dir+"\"\nHOP_COUNT=\"4\"\n"), 0o644)
	ui := &fakeUI{}
	d := newLinuxDesktop(cfgPath, ui)

	var r struct {
		ID        int64  `json:"id"`
		Status    int    `json:"status"`
		Body      string `json:"body"`
		OK        bool   `json:"ok"`
		File      string `json:"file"`
		Cancelled bool   `json:"cancelled"`
	}
	json.Unmarshal([]byte(d.bridge(`{"id":7,"op":"req","method":"GET","path":"/api/status"}`)), &r)
	var s engine.StatusSnapshot
	if r.ID != 7 || r.Status != 200 || json.Unmarshal([]byte(r.Body), &s) != nil || !s.Stale {
		t.Fatalf("status through the bridge: %+v", r)
	}

	json.Unmarshal([]byte(d.bridge(`{"id":8,"op":"req","method":"GET","path":"/app/settings"}`)), &r)
	var set web.SettingsPayload
	if r.Status != 200 || json.Unmarshal([]byte(r.Body), &set) != nil || set.Values["HOP_COUNT"] != "4" || !set.CanSave || set.OS != "linux" {
		t.Fatalf("settings through the bridge: %d %+v", r.Status, set)
	}

	r = struct {
		ID        int64  `json:"id"`
		Status    int    `json:"status"`
		Body      string `json:"body"`
		OK        bool   `json:"ok"`
		File      string `json:"file"`
		Cancelled bool   `json:"cancelled"`
	}{}
	json.Unmarshal([]byte(d.bridge(`{"id":9,"op":"save","path":"/export/summary.txt?range=24h"}`)), &r)
	if !r.Cancelled {
		t.Errorf("closing Save As should cancel: %+v", r)
	}
	ui.saveTo = dir
	json.Unmarshal([]byte(d.bridge(`{"id":10,"op":"save","path":"/export/summary.txt?range=24h"}`)), &r)
	if b, err := os.ReadFile(r.File); !r.OK || err != nil || !strings.Contains(string(b), "DropTrace") && !strings.Contains(string(b), "droptrace") {
		t.Errorf("export not saved: %+v %v", r, err)
	}

	// An invalid change is refused before anything asks for a password.
	status, _, body := web.ServeInProcess(d.app.Routes(), "POST", "/app/native/save-settings", []byte(`{"values":{"HOP_COUNT":"99"}}`))
	if status != 200 || !strings.Contains(string(body), "HOP_COUNT") {
		t.Errorf("invalid settings: %d %s", status, body)
	}
}
