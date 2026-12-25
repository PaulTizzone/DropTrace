// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

func writeLogs(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	os.MkdirAll(dir, 0o750)
	for name, body := range files {
		p := filepath.Join(dir, strings.TrimSuffix(name, ".gz"))
		if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".gz") {
			if err := GzipFile(p); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// allLogs is a folder's logs as they read, each under its day and kind.
func allLogs(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		base := strings.TrimSuffix(e.Name(), ".gz")
		if _, twice := out[base]; twice {
			t.Errorf("%s is there twice, plain and compressed", base)
		}
		rc, err := OpenMaybeGz(filepath.Join(dir, base))
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		out[base] = string(b)
	}
	return out
}

func line(at, text string) string { return "[2026-03-0" + at + " +1100] " + text + "\n" }

var (
	mergeOld = map[string]string{
		"droptrace-2026-03-01.log.gz":     line("1 09:00:00", "DROPTRACE log format 3; old") + line("1 09:00:01", "PING 1.1.1.1=5ms"),
		"droptrace-2026-03-02.log":        line("2 09:00:00", "DROPTRACE log format 3; old") + line("2 09:00:01", "PING 1.1.1.1=5ms"),
		"droptrace-2026-03-02.system.log": line("2 09:00:00", "MONITOR STARTED"),
	}
	mergeNew = map[string]string{
		"droptrace-2026-03-02.log":        line("2 23:59:58", "PING 1.1.1.1=6ms") + line("2 23:59:59", "TRACEROUTE scheduled") + "    1 192.168.1.1\n",
		"droptrace-2026-03-02.events.log": line("2 23:59:58", "EVENT info x"),
		"droptrace-2026-03-03.log.gz":     line("3 00:00:01", "PING 1.1.1.1=7ms"),
		"droptrace-2026-03-03.system.log": line("3 00:00:01", "NOTE y"),
	}
	mergeWords = MergeText{Start: line("2 23:59:58", "DROPTRACE log format 3; new") + line("2 23:59:58", "START"), Head: []string{"DROPTRACE log format 3; new", "SETTINGS s"}}
)

// Every byte of both sides is kept in order, whatever step the merge is cut
// off at, any number of times.
func TestMergeLogsCutOffAnywhere(t *testing.T) {
	loc := time.FixedZone("", 11*3600)
	words := mergeWords
	words.Loc = loc
	want := map[string]string{
		"droptrace-2026-03-01.log":        line("1 09:00:00", "DROPTRACE log format 3; old") + line("1 09:00:01", "PING 1.1.1.1=5ms"),
		"droptrace-2026-03-02.log":        mergeOld["droptrace-2026-03-02.log"] + words.Start + mergeNew["droptrace-2026-03-02.log"],
		"droptrace-2026-03-02.system.log": mergeOld["droptrace-2026-03-02.system.log"],
		"droptrace-2026-03-02.events.log": mergeNew["droptrace-2026-03-02.events.log"],
		"droptrace-2026-03-03.log":        line("3 00:00:01", "DROPTRACE log format 3; new") + line("3 00:00:01", "SETTINGS s") + line("3 00:00:01", "PING 1.1.1.1=7ms"),
		"droptrace-2026-03-03.system.log": mergeNew["droptrace-2026-03-03.system.log"],
	}
	cut := errors.New("power cut")
	t.Cleanup(func() { mergeStep = func() error { return nil } })
	steps := 0
	for at := 0; ; at++ {
		src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
		writeLogs(t, src, mergeNew)
		writeLogs(t, dst, mergeOld)
		steps = 0
		mergeStep = func() error {
			if steps++; steps == at+1 || steps == at+4 {
				return cut
			}
			return nil
		}
		cuts := 0
		for {
			_, err := MergeLogs(src, dst, words)
			if err == nil {
				break
			}
			if !errors.Is(err, cut) {
				t.Fatalf("cut off at step %d: %v", at+1, err)
			}
			cuts++
		}
		got := allLogs(t, dst)
		for name, w := range want {
			if got[name] != w {
				t.Errorf("cut off at step %d: %s is\n%swant\n%s", at+1, name, got[name], w)
			}
		}
		if len(got) != len(want) {
			t.Errorf("cut off at step %d: %d files, want %d", at+1, len(got), len(want))
		}
		if left, _ := os.ReadDir(src); len(left) != 0 {
			t.Errorf("cut off at step %d: %d files left in the source", at+1, len(left))
		}
		if cuts == 0 {
			break // past the last step
		}
	}
	if steps < 10 {
		t.Errorf("only %d steps: nothing was tested", steps)
	}
}

// A finished day's file takes more without its bytes changing.
func TestMergeLogsKeepsCompressedBytes(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	writeLogs(t, dst, map[string]string{"droptrace-2026-03-02.log.gz": line("2 09:00:01", "PING 1.1.1.1=5ms")})
	writeLogs(t, src, map[string]string{"droptrace-2026-03-02.log": line("2 10:00:01", "PING 1.1.1.1=6ms")})
	p := filepath.Join(dst, "droptrace-2026-03-02.log.gz")
	before, _ := os.ReadFile(p)
	if _, err := MergeLogs(src, dst, MergeText{Loc: time.FixedZone("", 11*3600)}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	if !strings.HasPrefix(string(after), string(before)) {
		t.Error("the compressed file's own bytes changed")
	}
	if got := allLogs(t, dst)["droptrace-2026-03-02.log"]; got != line("2 09:00:01", "PING 1.1.1.1=5ms")+line("2 10:00:01", "PING 1.1.1.1=6ms") {
		t.Errorf("it reads %q", got)
	}
}

// Another time zone: a line goes in the day it was there, with its own time
// as it was written.
func TestMergeLogsAnotherZone(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	a, b := line("3 10:59:59", "PING 1.1.1.1=5ms"), line("3 11:00:00", "PING 1.1.1.1=6ms")
	writeLogs(t, src, map[string]string{"droptrace-2026-03-03.log": a + b})
	if _, err := MergeLogs(src, dst, MergeText{Loc: time.UTC}); err != nil {
		t.Fatal(err)
	}
	got := allLogs(t, dst)
	if got["droptrace-2026-03-02.log"] != a || got["droptrace-2026-03-03.log"] != b {
		t.Errorf("%q", got)
	}
}

func TestCheckMerge(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	writeLogs(t, dst, map[string]string{"droptrace-2026-03-02.log": line("2 10:00:00", "PING 1.1.1.1=5ms")})
	if err := CheckMerge(src, dst); err != nil {
		t.Errorf("nothing to add: %v", err)
	}
	writeLogs(t, src, map[string]string{"droptrace-2026-03-02.log": line("2 10:00:00", "PING 1.1.1.1=5ms")})
	if err := CheckMerge(src, dst); err != nil {
		t.Errorf("the same second: %v", err)
	}
	writeLogs(t, src, map[string]string{"droptrace-2026-03-02.log": line("2 10:00:05", "PING 1.1.1.1=5ms") + line("2 09:59:59", "TRACEROUTE late")})
	if err := CheckMerge(src, dst); !errors.Is(err, ErrMergeOrder) {
		t.Errorf("an older line in the source should be refused: %v", err)
	}
}

// Lines from before a hold still go in the store's own files, and the held
// ones come back in after them.
func TestStoreHold(t *testing.T) {
	dir, hold := t.TempDir(), t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().Truncate(time.Second)
	s.Raw(now, "PING 1")
	s.StartHold(hold, now.Add(2*time.Second))
	s.Raw(now.Add(2*time.Second), "PING 3")
	s.Raw(now.Add(time.Second), "PING 2") // a slow round, from before it
	s.System(now.Add(3*time.Second), "NOTE")
	if s.WriteDir() != hold || !s.Holding() {
		t.Error("not holding")
	}
	at, err := s.EndHold(MergeText{Head: []string{"never needed"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Raw(now.Add(4*time.Second), "PING 4")
	day := now.Format(human.DayFormat)
	raw, _ := os.ReadFile(filepath.Join(dir, FilePrefix+day+RawExt))
	i := 0
	for _, want := range []string{"PING 1", "PING 2", "PING 3", "PING 4"} {
		j := strings.Index(string(raw), want)
		if j < i {
			t.Fatalf("%s is out of place:\n%s", want, raw)
		}
		i = j
	}
	if !strings.Contains(string(raw)[at[day]:][:40], "PING 3") || strings.Contains(string(raw), "never") {
		t.Errorf("the held lines don't start at %d:\n%s", at[day], raw)
	}
	if left, _ := os.ReadDir(hold); len(left) != 0 {
		t.Errorf("%d files left in the hold", len(left))
	}
}
