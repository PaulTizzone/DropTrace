// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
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

// `droptrace import` makes a new profile from a Viewer export, and leaves
// nothing behind when it can't (#31, step 7).
func TestImportCommand(t *testing.T) {
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	loc := time.Local
	t.Cleanup(func() { time.Local = loc })

	// A Viewer export from another computer's profile.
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

	if code := cmdImport([]string{zipPath, "--name", "moved"}); code != 0 {
		t.Fatalf("import: exit %d", code)
	}
	got, _, err := config.LoadConfig(config.ProfileConfigPath("moved"))
	if err != nil || got.Service.ISP != "Test ISP" || got.LogDir != config.ProfileLogDir("moved") {
		t.Fatalf("the new profile: %+v, %v", got, err)
	}
	if config.ActiveProfile() != config.DefaultProfile {
		t.Error("the import switched the active profile")
	}
	day := now.Format(human.DayFormat)
	a, _ := os.ReadFile(filepath.Join(cfg.LogDir, logstore.FilePrefix+day+logstore.RawExt))
	b, _ := os.ReadFile(filepath.Join(got.LogDir, logstore.FilePrefix+day+logstore.RawExt))
	if len(a) == 0 || string(a) != string(b) {
		t.Error("the raw log changed on the way in")
	}
	if _, err := os.Stat(filepath.Join(got.LogDir, analyser.ImportedFile)); err != nil {
		t.Error(err)
	}
	sys, _ := os.ReadFile(filepath.Join(got.LogDir, logstore.FilePrefix+time.Now().Format(human.DayFormat)+logstore.SystemExt))
	if !strings.Contains(string(sys), "NOTE imported export.zip, a Viewer export: ") {
		t.Errorf("system log:\n%s", sys)
	}

	// Refused: the same name again, "default", a log folder that has files,
	// and a file that isn't an export. None leaves a profile behind.
	os.MkdirAll(config.ProfileLogDir("clash"), 0o750)
	os.WriteFile(filepath.Join(config.ProfileLogDir("clash"), "droptrace-2026-01-01.log"), []byte("x"), 0o640)
	notExport := filepath.Join(t.TempDir(), "notes.zip")
	os.WriteFile(notExport, []byte("not a zip"), 0o644)
	for _, args := range [][]string{{zipPath, "--name", "moved"}, {zipPath, "--name", "Default"}, {zipPath, "--name", "clash"}, {notExport, "--name", "bad"}} {
		if code := cmdImport(args); code == 0 {
			t.Errorf("%v: imported", args)
		}
	}
	for _, p := range config.ListProfiles() {
		if p != config.DefaultProfile && p != "moved" {
			t.Errorf("a refused import left the profile %s", p)
		}
	}
}
