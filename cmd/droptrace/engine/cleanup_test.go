// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func TestCleanupAcrossProfiles(t *testing.T) {
	_, logs := profileEnv(t)
	if _, err := config.CreateProfile("Old", ""); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	write := func(profile string, daysAgo int) {
		dir := filepath.Join(logs, profile)
		os.MkdirAll(dir, 0o755)
		day := now.AddDate(0, 0, -daysAgo).Format(human.DayFormat)
		os.WriteFile(filepath.Join(dir, logstore.FilePrefix+day+".log"), bytes.Repeat([]byte("x"), 1000), 0o644)
	}
	for _, d := range []int{0, 1, 2} {
		write("default", d)
	}
	for _, d := range []int{3, 4, 5} {
		write("Old", d)
	}
	cfg, _, err := config.LoadConfig(config.ProfileConfigPath("default"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.KeepDays, cfg.DiskMinFree, cfg.MaxLogSize = 0, config.SizeOrPct{}, 3500
	store, _ := logstore.NewStore(cfg.LogDir)
	defer store.Close()
	r := RunCleanupPass(cfg, store, now)
	// 6000 bytes over 3500: the three oldest days go, and they're all Old's.
	if len(r.Other) != 3 || len(r.Deleted) != 0 {
		t.Fatalf("expected Old's three days to go first, got own %v, other %v", r.Deleted, r.Other)
	}
	if !strings.Contains(r.Other[0], "from the profile Old") {
		t.Errorf("other profiles' deletions should name them: %q", r.Other[0])
	}
	if len(logstore.ListDays(filepath.Join(logs, "Old"))) != 0 || len(store.Days()) != 3 {
		t.Error("the wrong days were deleted")
	}
	// Each profile keeps to its own KEEP_DAYS.
	if err := config.SaveConfigSet(config.ProfileConfigPath("Old"), map[string]string{"KEEP_DAYS": "1"}, true); err != nil {
		t.Fatal(err)
	}
	write("Old", 3)
	cfg.MaxLogSize = 0
	r = RunCleanupPass(cfg, store, now)
	if len(r.Other) != 1 || len(r.Deleted) != 0 {
		t.Errorf("Old's KEEP_DAYS should delete its old day only: own %v, other %v", r.Deleted, r.Other)
	}
}
