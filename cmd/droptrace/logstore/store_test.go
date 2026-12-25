// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// Once a day's files are compressed they're finished: a late line for that
// day goes in today's file with its own time, and the compressed file keeps
// what it had.
func TestLateLineAfterCompression(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	today := now.Format(human.DayFormat)
	// Midday two days ago, so the late line a minute later is on the same day
	// whenever the test runs (at 23:59 it was the next day's).
	old := human.StartOfDay(now).AddDate(0, 0, -2).Add(12 * time.Hour)
	oldBase := filepath.Join(dir, FilePrefix+old.Format(human.DayFormat)+EventsExt)
	s.Events(old, "EVENT first")
	s.CompressOld(today) // the store still has that day's file open
	if _, err := os.Stat(oldBase); err == nil {
		t.Fatal("the day's file wasn't compressed")
	}
	late := old.Add(time.Minute)
	s.Events(late, "LOG ENDS late")
	if _, err := os.Stat(oldBase); err == nil {
		t.Fatal("a late line made a new file beside the compressed one")
	}
	b, _ := os.ReadFile(filepath.Join(dir, FilePrefix+today+EventsExt))
	if !strings.Contains(string(b), "["+late.Format(human.TsFormat)+"] LOG ENDS late") {
		t.Errorf("the late line should be in today's file with its own time:\n%s", b)
	}
	s.CompressOld(today)
	f, err := os.Open(oldBase + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	if !strings.Contains(string(got), "EVENT first") || strings.Contains(string(got), "LOG ENDS") {
		t.Errorf("the compressed day changed:\n%s", got)
	}
}

// Each run of the monitor starts with a DROPTRACE line: at the top of a new
// file, and again before START in a file that has lines already, so the
// computer that recorded each run is known (after a move, a day has two).
func TestEachRunNamesItsComputer(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Add(-2 * time.Hour)
	for run := range 2 {
		s, err := NewStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		s.StartRaw(at, "SETTINGS targets 8.8.8.8")
		s.Raw(at.Add(time.Second), "PING 8.8.8.8 12.0")
		if run == 1 { // the same store starting again
			s.StopRaw(at.Add(2*time.Second), time.Second)
			s.StartRaw(at.Add(3*time.Second), "SETTINGS targets 8.8.8.8")
		}
		s.Close()
		at = at.Add(time.Minute)
	}
	b, err := os.ReadFile(filepath.Join(dir, FilePrefix+at.Format(human.DayFormat)+RawExt))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if e, ok := ParseRawLine(l); ok && e.Kind != "PING" && e.Kind != "SETTINGS" {
			kinds = append(kinds, e.Kind)
		}
	}
	if got, want := strings.Join(kinds, " "), "DROPTRACE START DROPTRACE START STOP DROPTRACE START"; got != want {
		t.Errorf("got %s, want %s:\n%s", got, want, b)
	}
}

// Deleting a custom log folder takes everything DropTrace keeps there, the
// Diagnostics entries and photos too, and nothing else (#121).
func TestRemoveOwnLogFiles(t *testing.T) {
	photo := strings.Repeat("0a", 32) + ".jpg"
	fill := func(dir string) {
		os.MkdirAll(filepath.Join(dir, config.DiagPhotosDir), 0o750)
		for _, f := range append([]string{"droptrace-2026-12-25.log.gz", "droptrace-2026-12-26.system.log", filepath.Join(config.DiagPhotosDir, photo)}, ownFiles...) {
			if err := os.WriteFile(filepath.Join(dir, f), nil, 0o640); err != nil {
				t.Fatal(err)
			}
		}
	}
	dir := filepath.Join(t.TempDir(), "logs")
	fill(dir)
	RemoveOwnLogFiles(dir)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		left, _ := filepath.Glob(filepath.Join(dir, "*"))
		t.Errorf("left behind: %q", left)
	}

	// Other people's files stay, and so do the folders they're in.
	fill(dir)
	theirs := []string{filepath.Join(dir, "notes.txt"), filepath.Join(dir, config.DiagPhotosDir, "holiday.jpg")}
	for _, f := range theirs {
		os.WriteFile(f, nil, 0o640)
	}
	RemoveOwnLogFiles(dir)
	for _, f := range theirs {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("deleted %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, config.DiagPhotosDir, photo)); err == nil {
		t.Error("the photo is still there")
	}

	// A link in place of the photos folder isn't followed.
	away, dir := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(away, photo), nil, 0o640)
	if err := os.Symlink(away, filepath.Join(dir, config.DiagPhotosDir)); err != nil {
		t.Skip("no symlinks here")
	}
	RemoveOwnLogFiles(dir)
	if _, err := os.Stat(filepath.Join(away, photo)); err != nil {
		t.Error("deleted a photo through a link")
	}
}

func TestOwnPhotoFile(t *testing.T) {
	hash := strings.Repeat("0a", 32)
	for name, want := range map[string]bool{hash + ".jpg": true, hash: false, hash + ".png": false, hash[1:] + ".jpg": false, strings.ToUpper(hash) + ".jpg": false,
		"../" + hash[3:] + ".jpg": false, "holiday.jpg": false, ".jpg": false} {
		if OwnPhotoFile(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}
