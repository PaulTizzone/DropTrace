// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Adding one folder's logs to another's (#118): results held while the
// network was being identified, or an automatic profile's put into an
// existing one. Logs are never rewritten, and this doesn't: every byte of the
// source goes on the end of the day's file it belongs to, as it was written,
// and no line already there changes. That only works when the source is newer
// than the target, which CheckMerge makes sure of first.
//
// It can be cut off at any point (a crash, a power cut) and run again: the
// journal, in the source folder, says which file was being added and how long
// each target was before it, so a part-written copy is cut off and written
// again. A source file is deleted once it's safely on the disk in its place.

// MergeJournal is the journal's name, in the source folder.
const MergeJournal = "merge.json"

type mergeJournal struct {
	Format int         `json:"format"` // config.StateFormat
	File   string      `json:"file"`   // the source file being added
	Parts  []mergePart `json:"parts"`
}

type mergePart struct {
	File   string `json:"file"`   // the target, by name
	Before int64  `json:"before"` // its size before this source file; -1: it wasn't there
}

// MergeText is what a merge writes besides the source's own lines.
type MergeText struct {
	// Start goes in front of the first raw line: the DROPTRACE, START and
	// SETTINGS lines of a run that began in another profile's logs. Whole
	// lines, with their times.
	Start string
	// Head goes at the top of a raw file the merge has to make (each day's
	// file stands alone): the DROPTRACE and SETTINGS lines, without times.
	Head []string
	// Loc is the target's time zone, which decides the day a line belongs to.
	Loc *time.Location
}

// mergeStep runs before each step that changes a file (tests cut a merge off
// there).
var mergeStep = func() error { return nil }

// ErrMergeOrder is why logs can't be merged: the source isn't newer.
var ErrMergeOrder = errors.New("its logs overlap in time with the ones there")

// CheckMerge says whether src's logs can go on the end of dst's: every
// source line must be as new as the newest line there.
func CheckMerge(src, dst string) error {
	first, last := FirstRaw(src), LastRaw(dst)
	if first.IsZero() || last.IsZero() || !first.Before(last) {
		return nil
	}
	return fmt.Errorf("%w: the first is from %s, and there's already a line from %s", ErrMergeOrder, first.Format(human.TsFormat), last.Format(human.TsFormat))
}

// FirstRaw is the earliest time in a folder's oldest raw log, LastRaw the
// latest in its newest (zero when it has none). Lines can be a few seconds out of
// order in a file, so all of it is read.
func FirstRaw(dir string) time.Time { return rawEdge(dir, false) }

func LastRaw(dir string) time.Time { return rawEdge(dir, true) }

func rawEdge(dir string, last bool) time.Time {
	days := ListDays(dir)
	for i := range days {
		d := days[i]
		if last {
			d = days[len(days)-1-i]
		}
		rc, err := OpenMaybeGz(filepath.Join(dir, FilePrefix+d.Day+RawExt))
		if err != nil {
			continue
		}
		var edge time.Time
		ReadRaw(rc, func(e RawEntry) bool {
			if edge.IsZero() || (last && e.T.After(edge)) || (!last && e.T.Before(edge)) {
				edge = e.T
			}
			return true
		})
		rc.Close()
		if !edge.IsZero() {
			return edge
		}
	}
	return time.Time{}
}

// HasRaw says whether a folder has any raw log.
func HasRaw(dir string) bool {
	for _, d := range ListDays(dir) {
		for _, f := range d.Files {
			if strings.HasSuffix(strings.TrimSuffix(f, ".gz"), d.Day+RawExt) {
				return true
			}
		}
	}
	return false
}

// MergeLogs adds src's day files to the end of dst's, and deletes them from
// src. The caller has checked the order (CheckMerge), and nothing else may
// be writing to either. It returns where each raw file's lines start in the
// target's file of the same day, for a reader that has read them in src.
func MergeLogs(src, dst string, text MergeText) (map[string]int64, error) {
	if text.Loc == nil {
		text.Loc = time.Local
	}
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return nil, err
	}
	if err := undoPart(src, dst); err != nil {
		return nil, err
	}
	at := map[string]int64{}
	start := text.Start
	for _, d := range ListDays(src) {
		for _, f := range d.Files {
			raw := strings.HasSuffix(strings.TrimSuffix(f, ".gz"), d.Day+RawExt)
			t := text
			t.Start = ""
			if raw {
				t.Start, start = start, ""
				// A merge that was cut off has already written it.
				if t.Start != "" && endsWithRun(dst, t.Start) {
					t.Start = ""
				}
			}
			pos, err := mergeFile(src, dst, filepath.Base(f), raw, t)
			if err != nil {
				return at, err
			}
			if raw {
				at[d.Day] = pos
			}
		}
	}
	os.Remove(filepath.Join(src, MergeJournal))
	return at, nil
}

// endsWithRun says whether dst already holds start's lines: its newest raw
// log has them.
func endsWithRun(dst, start string) bool {
	days := ListDays(dst)
	if len(days) == 0 {
		return false
	}
	for i := len(days) - 1; i >= 0 && i >= len(days)-2; i-- {
		rc, err := OpenMaybeGz(filepath.Join(dst, FilePrefix+days[i].Day+RawExt))
		if err != nil {
			continue
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err == nil && bytes.Contains(b, []byte(start)) {
			return true
		}
	}
	return false
}

// undoPart cuts off what a merge that didn't finish had added from the file
// it was on, so that file is added again.
func undoPart(src, dst string) error {
	b, err := os.ReadFile(filepath.Join(src, MergeJournal))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var j mergeJournal
	if json.Unmarshal(b, &j) != nil {
		return nil // cut off while it was written: nothing had been added yet
	}
	if err := config.StateFormatError(filepath.Join(src, MergeJournal), j.Format); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(src, j.File)); err != nil {
		return nil // added, and deleted from the source
	}
	for _, p := range j.Parts {
		if filepath.Base(p.File) != p.File || !strings.HasPrefix(p.File, FilePrefix) {
			return fmt.Errorf("%s names something that isn't a log", filepath.Join(src, MergeJournal))
		}
		path := filepath.Join(dst, p.File)
		if p.Before < 0 {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		f, err := platform.OpenNoFollow(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		fi, err := f.Stat()
		if err == nil && fi.Size() > p.Before {
			err = f.Truncate(p.Before)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// mergeFile adds one source file to the day files it belongs in.
func mergeFile(src, dst, name string, raw bool, text MergeText) (pos int64, err error) {
	path := filepath.Join(src, name)
	body, err := readLog(path)
	if err != nil {
		return 0, fmt.Errorf("reading %s: %w", path, err)
	}
	ext := strings.TrimSuffix(name[len(FilePrefix)+len(human.DayFormat):], ".gz")
	type part struct {
		mergePart
		data []byte
	}
	var parts []part
	for i, c := range splitDays(body, name[len(FilePrefix):len(FilePrefix)+len(human.DayFormat)], text.Loc) {
		p := part{mergePart{File: FilePrefix + c.day + ext, Before: -1}, c.data}
		if _, err := os.Lstat(filepath.Join(dst, p.File)); err != nil {
			if _, err := os.Lstat(filepath.Join(dst, p.File+".gz")); err == nil {
				p.File += ".gz" // that day is finished: a gzip file takes more after its end
			}
		}
		if fi, err := os.Lstat(filepath.Join(dst, p.File)); err == nil {
			p.Before = fi.Size()
		}
		front := ""
		if raw && i == 0 {
			front = text.Start
		}
		if raw && front == "" && p.Before <= 0 && !bytes.HasPrefix(c.data[min(28, len(c.data)):], []byte("DROPTRACE ")) {
			if e, ok := ParseRawLine(firstLine(c.data)); ok {
				for _, h := range text.Head {
					front += logLine(e.T.In(text.Loc), h)
				}
			}
		}
		if i == 0 {
			pos = max(p.Before, 0) + int64(len(front))
		}
		if front != "" {
			p.data = append([]byte(front), p.data...)
		}
		parts = append(parts, p)
	}
	j := mergeJournal{Format: config.StateFormat, File: name}
	for _, p := range parts {
		j.Parts = append(j.Parts, p.mergePart)
	}
	b, _ := json.Marshal(j)
	if err := mergeStep(); err != nil {
		return 0, err
	}
	if err := writeSynced(filepath.Join(src, MergeJournal), b); err != nil {
		return 0, err
	}
	for _, p := range parts {
		if err := mergeStep(); err != nil {
			appendSynced(filepath.Join(dst, p.File), p.data[:len(p.data)/2]) // cut off half-way
			return 0, err
		}
		if err := appendSynced(filepath.Join(dst, p.File), p.data); err != nil {
			return 0, err
		}
	}
	if err := mergeStep(); err != nil {
		return 0, err
	}
	return pos, os.Remove(path)
}

func readLog(path string) ([]byte, error) {
	f, err := platform.OpenNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !strings.HasSuffix(path, ".gz") {
		return io.ReadAll(f)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(gz)
}

func firstLine(b []byte) string {
	line, _, _ := bytes.Cut(b, []byte("\n"))
	return strings.TrimRight(string(line), "\r")
}

type dayChunk struct {
	day  string
	data []byte
}

// splitDays cuts a file's lines by the day they belong to in loc, which is
// one piece unless the two profiles' time zones differ. day is the file's
// own, for lines before any time.
func splitDays(b []byte, day string, loc *time.Location) []dayChunk {
	var out []dayChunk
	from, cur := 0, ""
	for at := 0; at < len(b); {
		end := bytes.IndexByte(b[at:], '\n')
		if end < 0 {
			end = len(b) - at - 1
		}
		line := b[at : at+end+1]
		if len(line) > 27 && line[0] == '[' && line[26] == ']' {
			if t, err := time.Parse(human.TsFormat, string(line[1:26])); err == nil {
				d := t.In(loc).Format(human.DayFormat)
				if d == string(line[1:11]) {
					d = day // the same day in both zones: with its file, even a late line for the day before
				}
				if cur != "" && d > cur { // a line a little out of order stays where it is
					out = append(out, dayChunk{cur, b[from:at]})
					from, cur = at, d
				} else if cur == "" {
					cur = d
				}
			}
		}
		at += end + 1
	}
	if cur == "" {
		cur = day
	}
	if from < len(b) {
		out = append(out, dayChunk{cur, b[from:]})
	}
	return out
}

// appendSynced puts data on the end of a log and waits for the disk to have
// it. A compressed file gets it as another gzip member, which every reader
// takes as more of the same file.
func appendSynced(path string, data []byte) error {
	f, err := platform.OpenNoFollow(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	if strings.HasSuffix(path, ".gz") {
		gz := gzip.NewWriter(f)
		_, err = gz.Write(data)
		if cerr := gz.Close(); err == nil {
			err = cerr
		}
	} else {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func writeSynced(path string, b []byte) error {
	tmp := path + ".tmp"
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return platform.ReplaceFile(tmp, path)
}
