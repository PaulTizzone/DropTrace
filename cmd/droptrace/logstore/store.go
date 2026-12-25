// SPDX-License-Identifier: GPL-3.0-or-later

package logstore

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// IncStep is one event in an incident.
type IncStep struct {
	T       int64  `json:"t"`
	End     bool   `json:"end,omitempty"`
	Sev     string `json:"sev"`
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	Repeats int    `json:"repeats,omitempty"` // repeats inside the rule's cooldown
}

// RemoveLogDir deletes a log folder for uninstall --purge: the whole folder
// when it's one of DropTrace's own (under the standard log root), otherwise
// only the files DropTrace wrote there, since LOG_DIR may point at a folder
// that holds other things too.
func RemoveLogDir(dir string) {
	if rel, err := filepath.Rel(config.LogRoot(), dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
		os.RemoveAll(dir)
		return
	}
	RemoveOwnLogFiles(dir)
}

// PurgeLogs deletes the logs for uninstall --purge: each of dirs (as
// RemoveLogDir does), then the standard log folder whole, so the folders no
// profile points at any more go too: a deleted profile's, or the one used
// before LOG_DIR changed (#83). Links in it are removed, never followed.
func PurgeLogs(dirs []string) {
	for _, d := range dirs {
		RemoveLogDir(d)
	}
	os.RemoveAll(config.LogRoot())
}

// ownFiles are the files DropTrace keeps in a log folder beside the daily
// logs. One it isn't told about here would make Windows refuse a custom
// LOG_DIR as someone else's folder, stay root's on Linux, and be left behind
// by a purge (#121).
var ownFiles = []string{
	config.StatusFileName, config.SpeedStatus, config.DiagStatus, config.SettingsRecordFile, ".state.json",
	config.BaselineFile, config.SpeedFile, config.NetworksFile, config.DiagnosticsFile, config.ImportedFile,
	config.CertFileName, config.KeyFileName,
}

// OwnLogFile says whether a file in a log folder, by its name, is one
// DropTrace keeps there.
func OwnLogFile(name string) bool {
	return slices.Contains(ownFiles, name) || strings.HasPrefix(name, FilePrefix)
}

// OwnPhotoFile is the same for a file in its photos folder
// (config.DiagPhotosDir): a SHA-256 in hex, and .jpg.
func OwnPhotoFile(name string) bool {
	hash, ok := strings.CutSuffix(name, ".jpg")
	return ok && len(hash) == 64 && strings.Trim(hash, "0123456789abcdef") == ""
}

// RemoveOwnLogFiles deletes only the files DropTrace writes in a log folder
// (the daily files, its own state files and the Diagnostics photos), then
// the folder if it's empty.
func RemoveOwnLogFiles(dir string) {
	for _, d := range ListDays(dir) {
		for _, f := range d.Files {
			os.Remove(f)
		}
	}
	for _, f := range ownFiles {
		os.Remove(filepath.Join(dir, f))
	}
	photos := filepath.Join(dir, config.DiagPhotosDir)
	if fi, err := os.Lstat(photos); err == nil && fi.IsDir() { // never through a link
		entries, _ := os.ReadDir(photos)
		for _, e := range entries {
			if OwnPhotoFile(e.Name()) {
				os.Remove(filepath.Join(photos, e.Name()))
			}
		}
		os.Remove(photos)
	}
	os.Remove(dir) // only if it's now empty
}

// Each day gets these files in LOG_DIR (docs/log-format.md, docs/logs.md):
//   droptrace-YYYY-MM-DD.log          the raw log: what was measured, the evidence
//   droptrace-YYYY-MM-DD.events.log   what was concluded from it: events, incidents, verdicts
//   droptrace-YYYY-MM-DD.system.log   DropTrace's own operations: starts, cleanup, warnings, sign-ins
// Finished days are gzipped (.log.gz, ...). Earlier versions also wrote
// .jsonl, .hits.log and .details.log, and the scripts still write .hits.log:
// cleanup and purge still remove them.

const FilePrefix = "droptrace-"

// Stat is one probe's numbers for one minute.
type Stat struct {
	Name string  `json:"n,omitempty"`
	Sent int     `json:"s"`
	Recv int     `json:"r"`
	Min  float64 `json:"mn,omitempty"`
	Avg  float64 `json:"av,omitempty"`
	Max  float64 `json:"mx,omitempty"`
	Jit  float64 `json:"j,omitempty"`
}

func (s Stat) Loss() float64 { return human.Pct(s.Sent-s.Recv, s.Sent) }

type CheckStat struct {
	N  int     `json:"n"`
	OK int     `json:"ok"`
	Ms float64 `json:"ms,omitempty"`
}

// Rec is something the analyser concludes: a minute ("m") or an event ("e").
type Rec struct {
	K string `json:"k"`
	U int64  `json:"u"` // minute start, or when the event was written

	// minute records
	P     map[string]Stat `json:"p,omitempty"`
	I     *Stat           `json:"i,omitempty"` // internet, all IPv4 targets combined
	I6    *Stat           `json:"i6,omitempty"`
	DNS   *CheckStat      `json:"dns,omitempty"`
	TCP   *CheckStat      `json:"tcp,omitempty"`
	Down  int             `json:"down,omitempty"`  // seconds of internet dropout in this minute
	Down6 int             `json:"down6,omitempty"` // seconds of IPv6 dropout
	Deg   string          `json:"deg,omitempty"`   // why the minute counted as degraded
	Wifi  *WifiStat       `json:"wifi,omitempty"`  // Wi-Fi signal this minute, on Wi-Fi

	// incident records (type "incident")
	Sev   string    `json:"sev,omitempty"`
	Scope string    `json:"scope,omitempty"`
	Steps []IncStep `json:"steps,omitempty"`

	// event records
	ID       string         `json:"id,omitempty"`
	Type     string         `json:"type,omitempty"`
	Start    int64          `json:"start,omitempty"`
	End      int64          `json:"end,omitempty"`
	Dur      float64        `json:"dur,omitempty"`
	Title    string         `json:"title,omitempty"`
	Detail   string         `json:"detail,omitempty"`
	Layer    string         `json:"layer,omitempty"`
	Verdict  string         `json:"verdict,omitempty"`
	Evidence string         `json:"evidence,omitempty"` // the numbers behind the verdict
	Target   string         `json:"target,omitempty"`
	Reason   string         `json:"reason,omitempty"`
	Hops     []netprobe.Hop `json:"hops,omitempty"`
	TraceID  string         `json:"trace,omitempty"` // a trace event linked to this event

	// Set by reports, not the logs (#75): a DropTrace speed test ran during
	// it, and NotCounted when the test alone set it off (it isn't counted).
	During     string `json:"during,omitempty"`
	NotCounted bool   `json:"not_counted,omitempty"`

	Speed *SpeedResult `json:"speed,omitempty"` // speed test records (type "speedtest")
}

// WifiStat is the Wi-Fi signal over a minute, when the internet goes over Wi-Fi.
type WifiStat struct {
	Name string `json:"n"`             // adapter name, e.g. Wi-Fi
	Q    int    `json:"q"`             // average signal quality, 0-100 %
	Min  int    `json:"mn"`            // lowest signal quality seen
	Off  int    `json:"off,omitempty"` // seconds the Wi-Fi was disconnected
}

type Store struct {
	Dir      string `json:"-"`
	mu       sync.Mutex
	open     dayFiles // the day's open files in Dir
	hold     dayFiles // and in the hold's folder, while there is one (hold.go)
	holdFrom time.Time
	settings string // the SETTINGS line while the monitor runs, for each new raw file
	headed   bool   // the raw file just opened was new, so it has its DROPTRACE line

	writeErr  error // the first write that failed since TakeWriteErr
	writeErrN int   // how many failed
}

// failed notes a write that didn't happen (s.mu held): losing evidence
// mustn't be silent, so the monitor reports it (TakeWriteErr).
func (s *Store) failed(err error) {
	if err == nil {
		return
	}
	if s.writeErr == nil {
		s.writeErr = err
	}
	s.writeErrN++
}

// TakeWriteErr returns the first failed write since it was last called, and
// how many failed, then forgets them.
func (s *Store) TakeWriteErr() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.writeErrN, s.writeErr
	s.writeErr, s.writeErrN = nil, 0
	return n, err
}

// dayFiles is a folder's files that are open for one day.
type dayFiles struct {
	dir   string // "" while there's no hold
	day   string
	files map[string]*os.File // by extension
}

func (d *dayFiles) close() {
	for ext, f := range d.files {
		f.Close()
		delete(d.files, ext)
	}
	d.day = ""
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

// file is the day of t's file with this extension, opened when it's first
// written to (s.mu held). A new raw file starts with its DROPTRACE line, and
// the SETTINGS line while the monitor runs, so each day's file stands alone.
// A day whose file is compressed is finished: a late line for it (a
// traceroute that started before midnight, or what the analyser concludes
// about a run that ended without a STOP line) goes in today's file, with its
// own time. Logs are never rewritten.
//
// While results are held (hold.go), a line from when the hold began or later
// goes in the hold's folder instead. A file there has no header: the merge
// writes one where it's needed.
func (s *Store) file(t time.Time, ext string) (*os.File, error) {
	o := &s.open
	o.dir = s.Dir
	if s.hold.dir != "" && !t.Before(s.holdFrom) {
		o = &s.hold
	}
	day := t.Format(human.DayFormat)
	if f := o.files[ext]; f != nil && day == o.day {
		return f, nil
	}
	if today := time.Now().Format(human.DayFormat); day < today {
		if _, err := os.Stat(filepath.Join(o.dir, FilePrefix+day+ext+".gz")); err == nil {
			day = today
		}
	}
	if day != o.day {
		o.close()
		o.day = day
	}
	if f := o.files[ext]; f != nil {
		return f, nil
	}
	// Never through a link: an administrator's save writes here too (#30).
	f, err := platform.OpenNoFollow(filepath.Join(o.dir, FilePrefix+day+ext), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return nil, err
	}
	if o.files == nil {
		o.files = map[string]*os.File{}
	}
	o.files[ext] = f
	if ext == RawExt && o == &s.open {
		s.headed = false
		if fi, err := f.Stat(); err == nil && fi.Size() == 0 {
			s.headed = true
			head := logLine(t, HeaderLine(t))
			if s.settings != "" {
				head += logLine(t, s.settings)
			}
			_, err := f.WriteString(head)
			s.failed(err)
		}
	}
	return f, nil
}

func (s *Store) closeFiles() {
	s.open.close()
	s.hold.close()
}

func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeFiles()
}

// write appends one entry ("[timestamp] text", where text may have indented
// lines under it) to the day of t's file with this extension.
func (s *Store) write(t time.Time, ext, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeLocked(t, ext, text)
}

func (s *Store) writeLocked(t time.Time, ext, text string) {
	f, err := s.file(t, ext)
	if err != nil {
		s.failed(err)
		return
	}
	_, err = f.WriteString(logLine(t, text))
	s.failed(err)
}

func logLine(t time.Time, text string) string {
	return "[" + t.Format(human.TsFormat) + "] " + text + "\n"
}

// Raw writes a line to the raw log: only the lines in docs/log-format.md
// (raw.go makes them).
func (s *Store) Raw(t time.Time, text string) { s.write(t, RawExt, text) }

// StartRaw writes the monitor's START and SETTINGS lines, and keeps the
// settings for the top of each new day's file until StopRaw. A file that
// was already there gets a DROPTRACE line first, so each run says which
// computer recorded it (after a move, the day can have two).
func (s *Store) StartRaw(t time.Time, settings string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings, s.headed = "", false // stays false when the file is already open
	if _, err := s.file(t, RawExt); err == nil && !s.headed {
		s.writeLocked(t, RawExt, HeaderLine(t))
	}
	s.writeLocked(t, RawExt, StartLine())
	s.settings = settings
	s.writeLocked(t, RawExt, settings)
}

// StopRaw writes the monitor's STOP line.
func (s *Store) StopRaw(t time.Time, ran time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeLocked(t, RawExt, StopLine(ran))
	s.settings = ""
}

// Events writes a line to the events log: what was concluded (events,
// incidents, verdicts).
func (s *Store) Events(t time.Time, text string) { s.write(t, EventsExt, text) }

// System writes a line to the system log: DropTrace's own operations.
func (s *Store) System(t time.Time, text string) { s.write(t, SystemExt, text) }

// DayFile is one day's set of files.
type DayFile struct {
	Day   string
	Files []string // full paths
	Size  int64
}

// Days lists the days that have files, oldest first.
func (s *Store) Days() []DayFile {
	return ListDays(s.Dir)
}

func ListDays(dir string) []DayFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	m := map[string]*DayFile{}
	for _, e := range entries {
		name := e.Name()
		// Only regular files: never a link, junction or other reparse point,
		// which cleanup, compression or purge would otherwise follow.
		if !strings.HasPrefix(name, FilePrefix) || !e.Type().IsRegular() {
			continue
		}
		rest := strings.TrimPrefix(name, FilePrefix)
		if len(rest) < 10 {
			continue
		}
		day := rest[:10]
		if _, err := time.Parse(human.DayFormat, day); err != nil {
			continue
		}
		ext := rest[10:]
		switch ext {
		case ".log", ".log.gz", ".jsonl", ".jsonl.gz", ".events.log", ".events.log.gz", ".system.log", ".system.log.gz",
			".hits.log", ".hits.log.gz", ".details.log", ".details.log.gz": // the scripts' hits log, and earlier versions' details log
		default:
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		d := m[day]
		if d == nil {
			d = &DayFile{Day: day}
			m[day] = d
		}
		d.Files = append(d.Files, filepath.Join(dir, name))
		d.Size += info.Size()
	}
	out := make([]DayFile, 0, len(m))
	for _, d := range m {
		sort.Strings(d.Files)
		out = append(out, *d)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Day < out[b].Day })
	return out
}

// OpenMaybeGz opens base or base.gz, whichever exists.
func OpenMaybeGz(base string) (io.ReadCloser, error) {
	if f, err := os.Open(base); err == nil {
		return f, nil
	}
	f, err := os.Open(base + ".gz")
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return gzFile{gz, f}, nil
}

// gzFile closes the gzip reader (which checks the data's checksum) and the file.
type gzFile struct {
	*gzip.Reader
	f *os.File
}

func (g gzFile) Close() error {
	err := g.Reader.Close()
	if e := g.f.Close(); err == nil {
		err = e
	}
	return err
}

// FirstDay moves from up to the oldest day this folder has files for, so a
// very wide range (from=0, a 10-year export) reads only the days that exist.
func FirstDay(dir string, from time.Time) time.Time {
	days := ListDays(dir)
	if len(days) == 0 {
		return from
	}
	oldest := days[0].Day
	for _, d := range days {
		if d.Day < oldest {
			oldest = d.Day
		}
	}
	if t, err := time.ParseInLocation(human.DayFormat, oldest, time.Local); err == nil && from.Before(t) {
		return t
	}
	return from
}

// DaysBetween lists the day names from..to inclusive, in the local time zone.
func DaysBetween(from, to time.Time) []string {
	var out []string
	d := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.Local)
	for !d.After(to) && len(out) < 3700 {
		out = append(out, d.Format(human.DayFormat))
		d = d.AddDate(0, 0, 1)
	}
	return out
}

func EvStart(r Rec) int64 {
	if r.Start != 0 {
		return r.Start
	}
	return r.U
}

// LogEntry is one log line plus any indented lines under it (a traceroute).
type LogEntry struct {
	T    time.Time
	Text string
	File string // which of the day's logs it's from: RawExt, EventsExt or SystemExt
}

// ReadLog returns log entries in [from, to) from the raw, events and system
// logs together, in time order. match filters on the entry text. A
// limit above 0 keeps the first entries; below 0, the last ones (reading day
// by day and trimming as it goes, so a long range never sits in memory).
func (s *Store) ReadLog(from, to time.Time, match func(LogEntry) bool, limit int) (out []LogEntry, truncated bool) {
	for _, day := range DaysBetween(FirstDay(s.Dir, from), to) {
		out = append(out, s.readLogDay(day, from, to, match)...)
		switch {
		case limit > 0 && len(out) > limit:
			return out[:limit], true
		case limit < 0 && len(out) > -limit:
			out, truncated = append([]LogEntry(nil), out[len(out)+limit:]...), true
		}
	}
	return out, truncated
}

// EachLogDay is ReadLog a day at a time, so a long export never holds more
// than one day in memory.
func (s *Store) EachLogDay(from, to time.Time, match func(LogEntry) bool, fn func([]LogEntry)) {
	for _, day := range DaysBetween(FirstDay(s.Dir, from), to) {
		if entries := s.readLogDay(day, from, to, match); len(entries) > 0 {
			fn(entries)
		}
	}
}

// readLogDay is one day's raw, events and system log entries in [from, to), in order.
func (s *Store) readLogDay(day string, from, to time.Time, match func(LogEntry) bool) []LogEntry {
	var dayOut []LogEntry
	for _, ext := range []string{RawExt, EventsExt, SystemExt} {
		rc, err := OpenMaybeGz(filepath.Join(s.Dir, FilePrefix+day+ext))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		var cur *LogEntry
		flush := func() {
			if cur != nil && !cur.T.Before(from) && cur.T.Before(to) && (match == nil || match(*cur)) {
				dayOut = append(dayOut, *cur)
			}
			cur = nil
		}
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "[") && len(line) > 27 && line[26] == ']' {
				flush()
				t, err := time.Parse(human.TsFormat, line[1:26])
				if err != nil {
					continue
				}
				cur = &LogEntry{T: t, Text: line, File: ext}
			} else if cur != nil {
				cur.Text += "\n" + line
			}
		}
		flush()
		rc.Close()
	}
	sort.SliceStable(dayOut, func(a, b int) bool { return dayOut[a].T.Before(dayOut[b].T) })
	return dayOut
}

// CompressOld gzips finished days' files. It holds the store's lock while
// it does, so nothing is written to a file being compressed, and closes that
// day's files first (Windows can't delete a file that's open).
func (s *Store) CompressOld(today string) {
	for _, d := range s.Days() {
		if d.Day >= today {
			continue
		}
		for _, f := range d.Files {
			if strings.HasSuffix(f, ".gz") {
				continue
			}
			s.mu.Lock()
			if s.open.day == d.Day {
				s.open.close()
			}
			if _, err := os.Stat(f + ".gz"); err == nil {
				os.Remove(f) // a previous run was interrupted after compressing
			} else {
				GzipFile(f)
			}
			s.mu.Unlock()
		}
	}
}

func GzipFile(path string) error {
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return errors.New(path + " isn't a regular file, so it's left alone")
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	// A fresh file, never one that's already there (it could be a link).
	tmp := path + ".gz.tmp"
	os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		in.Close()
		return err
	}
	gz := gzip.NewWriter(out)
	if _, err = io.Copy(gz, in); err == nil {
		err = gz.Close()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	// Windows can't delete or rename a file that's still open, so close it first.
	in.Close()
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := platform.ReplaceFile(tmp, path+".gz"); err != nil {
		return err
	}
	return os.Remove(path)
}
