// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package window

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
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

// A graph's picture (#116) goes through the same Save As, named by the
// program, and only a PNG does.
func TestLinuxDesktopSaveImage(t *testing.T) {
	dir := t.TempDir()
	d := &linuxDesktop{ui: &fakeUI{saveTo: dir}}
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	ask := func(pic []byte) (r struct {
		OK    bool   `json:"ok"`
		File  string `json:"file"`
		Error string `json:"error"`
	}) {
		body, _ := json.Marshal(map[string]any{"graph": "latency", "from": 1798000000, "to": 1798003600, "png": pic})
		msg, _ := json.Marshal(map[string]any{"id": 1, "op": "save-image", "body": string(body)})
		json.Unmarshal([]byte(d.bridge(string(msg))), &r)
		return r
	}
	r := ask(b.Bytes())
	if fi, err := os.Stat(r.File); !r.OK || err != nil || fi.Size() == 0 || !strings.HasPrefix(filepath.Base(r.File), "droptrace-graph-latency-") {
		t.Errorf("picture not saved: %+v %v", r, err)
	}
	if r := ask([]byte("<script>")); r.OK || r.Error == "" {
		t.Errorf("not a PNG, but saved: %+v", r)
	}
}

// pkexec's endings, as polkit 128 gives them (#195): KDE's Cancel and a wrong
// password are both 127 "Not authorized", as is having no prompt but with
// another message.
func TestPkexecError(t *testing.T) {
	save := []string{"apply-config", "-"}
	const noTTY = "Error creating textual authentication agent: Error opening current controlling terminal for the process (`/dev/tty'): No such device or address\n"
	for _, c := range []struct {
		name string
		code int
		out  string
		args []string
		want string // "" for none, "cancelled", or part of the message
	}{
		{"it ran", 3, "Not authorized", save, ""},
		{"dismissed", 126, "Error executing command as another user: Request dismissed\n", save, "cancelled"},
		{"KDE's Cancel", 127, "Error executing command as another user: Not authorized\n\nThis incident has been reported.\n", save, "cancelled"},
		{"no agent or terminal", 127, noTTY, save, "no polkit agent running. In a terminal: sudo droptrace set KEY=value"},
		{"no agent", 127, "Error executing command as another user: No authentication agent found.\n", []string{"service-control", "stop"}, "no polkit agent running. In a terminal: sudo droptrace stop"},
		{"no command for it", 127, noTTY, []string{"keep-baseline", "-"}, "no polkit agent running"},
		{"something else", 127, "Error getting authority: no bus\n", []string{"update", "--yes"}, "(Error getting authority: no bus). In a terminal: sudo droptrace update"},
		{"no reason", 127, "", []string{"profile", "use", "Work"}, "(it gave no reason). In a terminal: sudo droptrace profile use Work"},
	} {
		err := pkexecError(c.code, c.out, c.args)
		switch {
		case c.want == "" && err == nil:
		case c.want == "cancelled" && errors.Is(err, web.ErrCancelled):
		case c.want != "" && c.want != "cancelled" && err != nil && !errors.Is(err, web.ErrCancelled) && strings.HasSuffix(err.Error(), c.want):
		default:
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}
