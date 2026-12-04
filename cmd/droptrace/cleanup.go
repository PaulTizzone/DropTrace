package main

import (
	"fmt"
	"os"
	"time"
)

// Cleanup keeps the logs from filling the disk. Three rules, all optional:
//   KEEP_DAYS      delete days older than this
//   MAX_LOG_SIZE   delete the oldest days while the logs use more than this
//   DISK_MIN_FREE  delete the oldest days while the disk has less free space than this
// Today's files are never deleted.

type CleanupResult struct {
	At       time.Time `json:"at"`
	Deleted  []string  `json:"deleted,omitempty"`
	Log      []string  `json:"-"`
	Warn     string    `json:"warn,omitempty"`
	LowSpace bool      `json:"low_space,omitempty"` // free space was below DISK_MIN_FREE
	LogBytes int64     `json:"log_bytes"`
	Free     int64     `json:"disk_free"`
	Total    int64     `json:"disk_total"`
}

func lowOnSpace(min SizeOrPct, free, total int64) bool {
	if min.Off() || total == 0 {
		return false
	}
	if min.Pct > 0 {
		return float64(free)*100/float64(total) < min.Pct
	}
	return free < min.Bytes
}

func runCleanupPass(cfg *Config, store *Store, now time.Time) CleanupResult {
	r := CleanupResult{At: now}
	today := now.Format(dayFormat)
	days := store.Days()
	var total int64
	for _, d := range days {
		total += d.Size
	}
	remove := func(d DayFile, why string) {
		for _, f := range d.Files {
			os.Remove(f)
		}
		total -= d.Size
		r.Deleted = append(r.Deleted, d.Day)
		r.Log = append(r.Log, fmt.Sprintf("CLEANUP deleted %s (%s): %s", d.Day, humanBytes(d.Size), why))
	}
	var kept []DayFile
	if cfg.KeepDays > 0 {
		cutoff := now.AddDate(0, 0, -cfg.KeepDays).Format(dayFormat)
		for _, d := range days {
			if d.Day < cutoff && d.Day < today {
				remove(d, fmt.Sprintf("older than KEEP_DAYS (%d days)", cfg.KeepDays))
			} else {
				kept = append(kept, d)
			}
		}
	} else {
		kept = days
	}
	if cfg.MaxLogSize > 0 {
		for len(kept) > 0 && total > cfg.MaxLogSize && kept[0].Day < today {
			remove(kept[0], fmt.Sprintf("logs over MAX_LOG_SIZE (%s)", humanBytes(cfg.MaxLogSize)))
			kept = kept[1:]
		}
	}
	free, size, err := diskSpace(cfg.LogDir)
	if err == nil && !cfg.DiskMinFree.Off() {
		r.LowSpace = lowOnSpace(cfg.DiskMinFree, free, size)
		for len(kept) > 0 && lowOnSpace(cfg.DiskMinFree, free, size) && kept[0].Day < today {
			remove(kept[0], fmt.Sprintf("disk free space below DISK_MIN_FREE (%s)", cfg.DiskMinFree))
			kept = kept[1:]
			free, size, _ = diskSpace(cfg.LogDir)
		}
		if lowOnSpace(cfg.DiskMinFree, free, size) {
			r.Warn = fmt.Sprintf("The disk has only %s free (below DISK_MIN_FREE %s) and there are no older logs left to delete. Something else is using the space.", humanBytes(free), cfg.DiskMinFree)
		}
	}
	r.LogBytes, r.Free, r.Total = total, free, size
	return r
}
