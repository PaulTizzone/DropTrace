package logstore

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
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

// StartedLine is the shared log's MONITOR STARTED line (docs/log-format.md).
func StartedLine(cfg *config.Config, edition string) string {
	names := make([]string, 0, len(cfg.Targets))
	for _, t := range cfg.Targets {
		names = append(names, t.Name())
	}
	return fmt.Sprintf("MONITOR STARTED (DropTrace %s, %s, log format %d; targets %s; ping every %s, timeout %s; traceroute every %s, %d hops max; dropout after %d missed in a row)",
		about.Version, edition, config.LogFormat, strings.Join(names, ", "), human.Secs(cfg.PingEvery), human.Secs(cfg.PingTimeout), human.Secs(cfg.TraceEvery), cfg.TraceMaxHops, cfg.DropAfter)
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

// removeOwnLogFiles deletes only the files DropTrace writes in a log folder
// (the daily files and its own state files), then the folder if it's empty.
// ownLogFile is a file DropTrace keeps in a log folder.
func OwnLogFile(name string) bool {
	switch name {
	case config.StatusFileName, ".state.json", config.BaselineFile, config.SpeedFile, config.NetworksFile, config.CertFileName, config.KeyFileName:
		return true
	}
	return strings.HasPrefix(name, FilePrefix)
}

func RemoveOwnLogFiles(dir string) {
	for _, d := range ListDays(dir) {
		for _, f := range d.Files {
			os.Remove(f)
		}
	}
	for _, f := range []string{config.StatusFileName, ".state.json", config.BaselineFile, config.SpeedFile, config.NetworksFile, config.CertFileName, config.KeyFileName} {
		os.Remove(filepath.Join(dir, f))
	}
	os.Remove(dir) // only if it's now empty
}

// Each day gets these files in LOG_DIR (docs/log-format.md):
//   droptrace-YYYY-MM-DD.log          the shared log: identical in format to the scripts'
//   droptrace-YYYY-MM-DD.hits.log     the shared failures log (missed pings, dropout traceroutes)
//   droptrace-YYYY-MM-DD.details.log  everything else the programs log, events included
//   droptrace-YYYY-MM-DD.events.log   just the events (EVENT lines) and incidents
//   droptrace-YYYY-MM-DD.jsonl        one JSON record per minute and per event, for the web page
// Finished days are gzipped (.log.gz, .jsonl.gz, ...).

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

// Rec is one line of a .jsonl file: a minute ("m") or an event ("e").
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
	Wifi  *WifiStat       `json:"wifi,omitempty"`  // Windows only: Wi-Fi signal this minute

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
	Dir   string `json:"-"`
	mu    sync.Mutex
	day   string
	logF  *os.File
	dataF *os.File
	evF   *os.File // the events log, opened when there's an event
	detF  *os.File // the details log, opened when there's a line for it
	hitF  *os.File // the hits log, opened when there's a failure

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

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

func (s *Store) open(t time.Time) error {
	day := t.Format(human.DayFormat)
	if day == s.day && s.logF != nil {
		return nil
	}
	s.closeFiles()
	var err error
	s.logF, err = os.OpenFile(filepath.Join(s.Dir, FilePrefix+day+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	s.dataF, err = os.OpenFile(filepath.Join(s.Dir, FilePrefix+day+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		s.logF.Close()
		s.logF = nil
		return err
	}
	s.day = day
	return nil
}

func (s *Store) closeFiles() {
	if s.logF != nil {
		s.logF.Close()
		s.logF = nil
	}
	if s.dataF != nil {
		s.dataF.Close()
		s.dataF = nil
	}
	for _, f := range []**os.File{&s.evF, &s.detF, &s.hitF} {
		if *f != nil {
			(*f).Close()
			*f = nil
		}
	}
}

func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeFiles()
}

// Log writes "[timestamp] text" (text may have extra indented lines) to the
// day of t in the shared .log. Only the lines in docs/log-format.md go here:
// the scripts write the same ones.
func (s *Store) Log(t time.Time, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.open(t); err != nil {
		s.failed(err)
		return
	}
	_, err := s.logF.WriteString(logLine(t, text))
	s.failed(err)
}

// Hit writes a line to the shared .hits.log (a failure, also in the .log).
func (s *Store) Hit(t time.Time, text string) {
	s.write(t, &s.hitF, ".hits.log", logLine(t, text))
}

// Detail writes a line to the programs' own .details.log.
func (s *Store) Detail(t time.Time, text string) {
	s.write(t, &s.detF, ".details.log", logLine(t, text))
}

// Event writes a line to the day's events log (and the details log).
func (s *Store) Event(t time.Time, text string) {
	line := logLine(t, text)
	s.write(t, &s.detF, ".details.log", line)
	s.write(t, &s.evF, ".events.log", line)
}

func logLine(t time.Time, text string) string {
	return "[" + t.Format(human.TsFormat) + "] " + text + "\n"
}

// write appends to one of the day's extra files, opening it the first time.
func (s *Store) write(t time.Time, f **os.File, ext, line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.open(t); err != nil {
		s.failed(err)
		return
	}
	if *f == nil {
		nf, err := os.OpenFile(filepath.Join(s.Dir, FilePrefix+s.day+ext), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
		if err != nil {
			s.failed(err)
			return
		}
		*f = nf
	}
	_, err := (*f).WriteString(line)
	s.failed(err)
}

func (s *Store) Data(t time.Time, r Rec) {
	b, err := json.Marshal(r)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.open(t); err != nil {
		s.failed(err)
		return
	}
	_, err = s.dataF.Write(append(b, '\n'))
	s.failed(err)
}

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
		case ".log", ".log.gz", ".jsonl", ".jsonl.gz", ".events.log", ".events.log.gz", ".hits.log", ".hits.log.gz", ".details.log", ".details.log.gz":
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

// ReadRecs returns minute records in [from, to) and events that overlap it.
// The day after the range is read too, since a dropout that crosses midnight
// is written when it ends.
func (s *Store) ReadRecs(from, to time.Time, live bool) (mins []Rec, events []Rec) {
	f, t := from.Unix(), to.Unix()
	starts := map[string]Rec{}
	ended := map[string]bool{}
	var lastStart int64
	for _, day := range DaysBetween(FirstDay(s.Dir, from), to.Add(24*time.Hour)) {
		rc, err := OpenMaybeGz(filepath.Join(s.Dir, FilePrefix+day+".jsonl"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var r Rec
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue
			}
			if r.K == "m" {
				if r.U >= f && r.U < t {
					mins = append(mins, r)
				}
				continue
			}
			start, end := r.Start, r.End
			if start == 0 {
				start = r.U
			}
			if end == 0 {
				end = start
			}
			if r.Type == "monitor" && r.Title == "Monitor started" && r.U > lastStart {
				lastStart = r.U
			}
			if strings.HasSuffix(r.Type, "_start") {
				starts[r.ID] = r
				continue
			}
			if r.ID != "" {
				ended[r.ID] = true
			}
			if end >= f && start < t {
				events = append(events, r)
			}
		}
		rc.Close()
	}
	// Events that started but never got an end record (still going, or the
	// monitor was killed) are shown as open.
	for id, r := range starts {
		if ended[id] || r.Start >= t {
			continue
		}
		r.Type = strings.TrimSuffix(r.Type, "_start")
		r.End = 0
		if r.Start < lastStart {
			// The monitor stopped (or crashed) before this ended, so the end isn't known.
			r.End, r.Dur = r.Start, 0
			r.Detail = "the monitor stopped before it ended, so how long it lasted isn't known"
			if r.Type == "dropout" || r.Type == "ipv6" {
				r.Layer = "unknown"
				r.Verdict = "The monitor stopped before this ended, so its length and cause aren't known."
			}
		} else if live {
			continue // the running monitor reports its own open events
		}
		events = append(events, r)
	}
	sort.Slice(mins, func(a, b int) bool { return mins[a].U < mins[b].U })
	sort.Slice(events, func(a, b int) bool { return EvStart(events[a]) < EvStart(events[b]) })
	return mins, events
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
}

// ReadLog returns log entries in [from, to) from the shared log and the
// details log together, in time order. match filters on the entry text. A
// limit above 0 keeps the first entries; below 0, the last ones (reading day
// by day and trimming as it goes, so a long range never sits in memory).
func (s *Store) ReadLog(from, to time.Time, match func(string) bool, limit int) (out []LogEntry, truncated bool) {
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
func (s *Store) EachLogDay(from, to time.Time, match func(string) bool, fn func([]LogEntry)) {
	for _, day := range DaysBetween(FirstDay(s.Dir, from), to) {
		if entries := s.readLogDay(day, from, to, match); len(entries) > 0 {
			fn(entries)
		}
	}
}

// readLogDay is one day's .log and .details.log entries in [from, to), in order.
func (s *Store) readLogDay(day string, from, to time.Time, match func(string) bool) []LogEntry {
	var dayOut []LogEntry
	for _, name := range []string{FilePrefix + day + ".log", FilePrefix + day + ".details.log"} {
		rc, err := OpenMaybeGz(filepath.Join(s.Dir, name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		var cur *LogEntry
		flush := func() {
			if cur != nil && !cur.T.Before(from) && cur.T.Before(to) && (match == nil || match(cur.Text)) {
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
				cur = &LogEntry{T: t, Text: line}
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

// CompressOld gzips finished days' files.
func (s *Store) CompressOld(today string) {
	for _, d := range s.Days() {
		if d.Day >= today {
			continue
		}
		for _, f := range d.Files {
			if strings.HasSuffix(f, ".gz") {
				continue
			}
			if _, err := os.Stat(f + ".gz"); err == nil {
				os.Remove(f) // a previous run was interrupted after compressing
				continue
			}
			GzipFile(f)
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
