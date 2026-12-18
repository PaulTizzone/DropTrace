// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// `export viewer --all` exports every day on record, and --all-profiles one
// Viewer export per profile with logs, into the folder --out names (#96).
func TestExportViewerAll(t *testing.T) {
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	os.Unsetenv("DT_LOG_DIR")
	loc, explicit := time.Local, config.CfgExplicit
	t.Cleanup(func() { time.Local, config.CfgExplicit = loc, explicit })
	config.CfgExplicit = false

	for _, p := range []string{"work", "spare"} {
		if _, err := config.CreateProfile(p, ""); err != nil {
			t.Fatal(err)
		}
	}
	// Midday yesterday, so the minute before it is on the same day whenever
	// the test runs (at 00:00 it wasn't, and work's export started a day early).
	now := human.StartOfDay(time.Now()).Add(-12 * time.Hour)
	old := now.AddDate(0, 0, -10)
	writeLog := func(profile string, at ...time.Time) {
		cfg, _, err := config.LoadConfig(config.ProfileConfigPath(profile))
		if err != nil {
			t.Fatal(err)
		}
		store, err := logstore.NewStore(cfg.LogDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range at {
			store.StartRaw(a, logstore.SettingsLine(cfg, false))
			store.Raw(a.Add(time.Second), logstore.PingLine([]logstore.Reply{{IP: "8.8.8.8", RTT: 12}}))
		}
		store.Close()
	}
	writeLog(config.DefaultProfile, old, now.Add(-time.Minute))
	writeLog("work", now.Add(-time.Minute))
	// "spare" has no logs: it's skipped.

	out := t.TempDir()
	if rc := cmdExport(config.ProfileConfigPath(config.DefaultProfile), []string{"viewer", "--all", "--all-profiles", "--out", out}); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	ents, _ := os.ReadDir(out)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) != 2 || !strings.HasPrefix(names[0], "droptrace-viewer-default-"+old.Format(human.DayFormat)) ||
		!strings.HasPrefix(names[1], "droptrace-viewer-work-"+now.Format(human.DayFormat)) || !strings.HasSuffix(names[1], ".zip") {
		t.Errorf("made %q: want default's from %s (every day) and work's, not spare's", names, old.Format(human.DayFormat))
	}

	// One profile, every day.
	one := filepath.Join(t.TempDir(), "all.zip")
	if rc := cmdExport(config.ProfileConfigPath(config.DefaultProfile), []string{"viewer", "--all", "--out", one}); rc != 0 {
		t.Fatalf("--all alone: exit %d", rc)
	}

	for _, args := range [][]string{
		{"viewer", "--all", "--days", "3"},
		{"viewer", "--all", "--from", "2026-12-01"},
		{"pdf", "--all"},
		{"zip", "--all-profiles"},
		{"viewer", "--all-profiles", "--out", "-"},
		{"viewer", "--all-profiles", "--out", one}, // a file, not a folder
	} {
		if rc := cmdExport(config.ProfileConfigPath(config.DefaultProfile), args); rc == 0 {
			t.Errorf("%v: should be refused", args)
		}
	}
	config.CfgExplicit = true
	if rc := cmdExport(config.ProfileConfigPath(config.DefaultProfile), []string{"viewer", "--all-profiles", "--out", out}); rc == 0 {
		t.Error("--all-profiles with --config should be refused")
	}
}
