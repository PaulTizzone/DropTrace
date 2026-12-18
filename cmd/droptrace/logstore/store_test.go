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
