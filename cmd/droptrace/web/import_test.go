// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The desktop apps' Import… (#32): the file is checked as this user when
// it's picked, the import takes only the picked file, and an installed
// system asks for an administrator to run `droptrace import`.
func TestImportFromTheWindow(t *testing.T) {
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	loc := time.Local
	t.Cleanup(func() { time.Local = loc })

	srcCfg := filepath.Join(t.TempDir(), "droptrace.conf")
	if err := config.SaveConfigSet(srcCfg, map[string]string{"ISP_NAME": "Test ISP", "LOG_DIR": filepath.Join(t.TempDir(), "logs")}, true); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.LoadConfig(srcCfg)
	if err != nil {
		t.Fatal(err)
	}
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)
	store.StartRaw(now, logstore.SettingsLine(cfg, false))
	store.Raw(now.Add(time.Second), logstore.PingLine([]logstore.Reply{{IP: "8.8.8.8", RTT: 12}}))
	store.Close()
	zipPath := filepath.Join(t.TempDir(), "export.zip")
	if err := human.WriteOutput(zipPath, func(w io.Writer) error {
		return analyser.WriteViewerExport(w, cfg, &logstore.Store{Dir: cfg.LogDir}, now.Add(-time.Hour), time.Now(), false)
	}); err != nil {
		t.Fatal(err)
	}

	a := NewApp(config.ProfileConfigPath(config.DefaultProfile))
	a.Fixed = false // the desktop apps follow the profiles
	noAdmin := func(args ...string) (int, error) {
		t.Fatalf("asked for an administrator in user mode: %v", args)
		return 0, nil
	}

	// Nothing picked yet: refused.
	if out := ProfileNative(a, map[string]any{"action": "import", "name": "moved"}, true, noAdmin, nil); out["error"] == nil {
		t.Fatalf("imported with nothing picked: %v", out)
	}
	// Not an export: refused when picked.
	bad := filepath.Join(t.TempDir(), "notes.zip")
	os.WriteFile(bad, []byte("not a zip"), 0o644)
	if out := a.ImportPick(bad); out["error"] == nil {
		t.Fatalf("picked a file that isn't an export: %v", out)
	}
	out := a.ImportPick(zipPath)
	if out["error"] != nil || out["file"] != "export.zip" || !strings.Contains(out["summary"].(string), "1 day") || out["name"] == "" {
		t.Fatalf("pick: %v", out)
	}
	// A taken name is refused before anything is made.
	if out := ProfileNative(a, map[string]any{"action": "import", "name": "default"}, true, noAdmin, nil); out["error"] == nil {
		t.Fatalf("imported over default: %v", out)
	}
	out = ProfileNative(a, map[string]any{"action": "import", "name": "moved", "file": "/etc/passwd"}, true, noAdmin, nil)
	if out["ok"] != true {
		t.Fatalf("import: %v", out)
	}
	got, _, err := config.LoadConfig(config.ProfileConfigPath("moved"))
	if err != nil || got.Service.ISP != "Test ISP" {
		t.Fatalf("the new profile: %+v, %v", got, err)
	}
	if config.ProfileOf(a.Path()) != "moved" {
		t.Errorf("the window shows %q, not the new profile", config.ProfileOf(a.Path()))
	}
	// The pick is used once.
	if out := ProfileNative(a, map[string]any{"action": "import", "name": "again"}, true, noAdmin, nil); out["error"] == nil {
		t.Fatalf("imported the same pick twice: %v", out)
	}

	// An installed system: `droptrace import FILE --name NAME` as administrator.
	a.ImportPick(zipPath)
	var ran []string
	asAdmin := func(args ...string) (int, error) { ran = args; return 0, nil }
	ProfileNative(a, map[string]any{"action": "import", "name": "other"}, false, asAdmin, nil)
	if strings.Join(ran, " ") != "import "+zipPath+" --name other" {
		t.Errorf("ran %q", ran)
	}

	// The command line's message for a taken name.
	if _, err := ImportExport(zipPath, "moved"); !errors.Is(err, ErrProfileExists) {
		t.Errorf("a taken name: %v", err)
	}
}
