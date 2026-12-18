// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Cleanup keeps the logs from filling the disk. Three rules, all optional:
//   KEEP_DAYS      delete days older than this
//   MAX_LOG_SIZE   delete the oldest days while the logs use more than this
//   DISK_MIN_FREE  delete the oldest days while the disk has less free space than this
// Today's files are never deleted.
//
// With profiles, the other profiles' logs count too: each keeps to its own
// KEEP_DAYS, and the active profile's MAX_LOG_SIZE and DISK_MIN_FREE cover
// all of them together, oldest day first whichever profile it's from. Those
// deletions are listed apart (Other), and the system log names the profile.

type CleanupResult struct {
	At       time.Time `json:"at"`
	Deleted  []string  `json:"deleted,omitempty"`
	Log      []string  `json:"-"` // this profile's days deleted
	Other    []string  `json:"-"` // other profiles' days deleted
	Warn     string    `json:"warn,omitempty"`
	LowSpace bool      `json:"low_space,omitempty"` // free space was below DISK_MIN_FREE
	LogBytes int64     `json:"log_bytes"`
	Free     int64     `json:"disk_free"`
	Total    int64     `json:"disk_total"`
}

func lowOnSpace(min config.SizeOrPct, free, total int64) bool {
	if min.Off() || total == 0 {
		return false
	}
	if min.Pct > 0 {
		return float64(free)*100/float64(total) < min.Pct
	}
	return free < min.Bytes
}

func RunCleanupPass(cfg *config.Config, store *logstore.Store, now time.Time) CleanupResult {
	r := CleanupResult{At: now}
	today := now.Format(human.DayFormat)
	type day struct {
		logstore.DayFile
		profile string // "" for this config's own
	}
	var days []day
	var total int64
	for _, d := range store.Days() {
		days = append(days, day{DayFile: d})
		total += d.Size
	}
	others := otherProfileLogs(cfg)
	for _, o := range others {
		for _, d := range logstore.ListDays(o.dir) {
			days = append(days, day{DayFile: d, profile: o.name})
			total += d.Size
		}
	}
	sort.SliceStable(days, func(a, b int) bool { return days[a].Day < days[b].Day })
	remove := func(d day, why string) {
		for _, f := range d.Files {
			os.Remove(f)
		}
		total -= d.Size
		if d.profile != "" {
			r.Other = append(r.Other, fmt.Sprintf("CLEANUP deleted %s (%s) from the profile %s: %s", d.Day, human.Bytes(d.Size), d.profile, why))
			return
		}
		r.Deleted = append(r.Deleted, d.Day)
		r.Log = append(r.Log, fmt.Sprintf("CLEANUP deleted %s (%s): %s", d.Day, human.Bytes(d.Size), why))
	}
	keepDays := map[string]int{"": cfg.KeepDays}
	for _, o := range others {
		keepDays[o.name] = o.keepDays
	}
	var kept []day
	for _, d := range days {
		if k := keepDays[d.profile]; k > 0 && d.Day < now.AddDate(0, 0, -k).Format(human.DayFormat) && d.Day < today {
			remove(d, fmt.Sprintf("older than KEEP_DAYS (%d days)", k))
		} else {
			kept = append(kept, d)
		}
	}
	if cfg.MaxLogSize > 0 {
		for len(kept) > 0 && total > cfg.MaxLogSize && kept[0].Day < today {
			remove(kept[0], fmt.Sprintf("logs over MAX_LOG_SIZE (%s)", human.Bytes(cfg.MaxLogSize)))
			kept = kept[1:]
		}
	}
	free, size, err := platform.DiskSpace(cfg.LogDir)
	if err == nil && !cfg.DiskMinFree.Off() {
		r.LowSpace = lowOnSpace(cfg.DiskMinFree, free, size)
		for len(kept) > 0 && lowOnSpace(cfg.DiskMinFree, free, size) && kept[0].Day < today {
			remove(kept[0], fmt.Sprintf("disk free space below DISK_MIN_FREE (%s)", cfg.DiskMinFree))
			kept = kept[1:]
			free, size, _ = platform.DiskSpace(cfg.LogDir)
		}
		if lowOnSpace(cfg.DiskMinFree, free, size) {
			r.Warn = fmt.Sprintf("The disk has only %s free (below DISK_MIN_FREE %s) and there are no older logs left to delete. Something else is using the space.", human.Bytes(free), cfg.DiskMinFree)
		}
	}
	r.LogBytes, r.Free, r.Total = total, free, size
	return r
}

type profileLogs struct {
	name     string
	dir      string
	keepDays int
}

// otherProfileLogs lists the other profiles' log folders, for cleanup. Only a
// config that is itself a profile has others; folders shared with this one
// (the same LOG_DIR) are left out, as they're already counted.
func otherProfileLogs(cfg *config.Config) []profileLogs {
	if cfg.Profile == "" {
		return nil
	}
	var out []profileLogs
	seen := map[string]bool{filepath.Clean(cfg.LogDir): true}
	for _, p := range config.ListProfiles() {
		if strings.EqualFold(p, cfg.Profile) {
			continue
		}
		o, _, _ := config.LoadConfig(config.ProfileConfigPath(p))
		if o == nil {
			continue
		}
		dir := filepath.Clean(o.LogDir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, profileLogs{name: p, dir: dir, keepDays: o.KeepDays})
	}
	return out
}
