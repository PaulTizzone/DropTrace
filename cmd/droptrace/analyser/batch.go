// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// Batch analysis: the analyser over a profile's raw logs, a day at a time
// (dev-docs/design/architecture.md). Each day is read on its own after the
// days before it warm the analyser up, so days can be worked out in
// parallel and kept. The records of a day are the ones the analyser gave
// while reading that day's file; joined up, the days give what reading the
// whole log in one go would.
//
// Finished days are kept in memory and, outside the monitor, in a per-user
// cache on disk (CacheDir), stamped with the analyser's version, the
// analysis settings and the files read. The day still being written is
// carried on from where it got to. The cache is never evidence: it can be
// deleted at any time.

// CacheDir, when set, is a folder in the user's own cache where finished
// days' results are kept between runs. The monitor leaves it empty: it keeps
// them in memory only. A dev build doesn't use it, as its version doesn't
// change when the analyser does.
var CacheDir string

// BatchWorkers is how many days are worked out at once: one per processor
// when it's 0. A process that's recording sets it low (StartMonitor), so a
// report after a restart, with nothing kept yet, can't take its memory.
var BatchWorkers int

func diskCache() string {
	if about.Version == "dev" {
		return ""
	}
	return CacheDir
}

// DayResult is what the analyser concluded from one day's raw log: the
// records it gave while reading it (each minute, and the events that ended
// or happened then), and what was still going at the end of it.
type DayResult struct {
	Key    string         `json:"key"`
	Day    string         `json:"day"`
	Mins   []logstore.Rec `json:"mins,omitempty"`
	Events []logstore.Rec `json:"events,omitempty"`
	Open   []logstore.Rec `json:"open,omitempty"`
	Unread []Unread       `json:"unread,omitempty"` // the stretches in a log format this version doesn't read
	Hosts  []HostRun      `json:"hosts,omitempty"`  // the computers its DROPTRACE lines name, in order
	Drops  []DropRun      `json:"drops,omitempty"`  // the dropout counts its SETTINGS lines give, in order
}

// DropRun is how many rounds in a row made a dropout, from the SETTINGS line
// that says so until the next one that says otherwise.
type DropRun struct {
	After int   `json:"after"`
	From  int64 `json:"from"`
}

func addDrop(runs []DropRun, after int, t int64) []DropRun {
	if after < 1 || (len(runs) > 0 && runs[len(runs)-1].After == after) {
		return runs
	}
	return append(runs, DropRun{After: after, From: t})
}

// HostRun is a computer that recorded the log, from the DROPTRACE line that
// names it until the next one naming another (docs/log-format.md).
type HostRun struct {
	Host string `json:"host"`
	From int64  `json:"from"`
}

// addHost notes a DROPTRACE line's computer, unless it's the same as the
// one before.
func addHost(runs []HostRun, host string, t int64) []HostRun {
	if host == "" || (len(runs) > 0 && runs[len(runs)-1].Host == host) {
		return runs
	}
	return append(runs, HostRun{Host: host, From: t})
}

// Records is what the analyser concludes from the raw logs in dir for
// [from, to): the minutes in it, and the events that overlap it. The day
// after is read too, since a dropout that crosses midnight ends there, and
// later days while something in the period is still going. What's still
// going where the log ends is given as open, unless live: the running
// monitor reports that itself.
//
// hosts are the computers that recorded the period: the one recording as it
// starts, then each that took over in it. unread is what was left out of
// it: the log there is in another format.
func Records(cfg *config.Config, dir string, from, to time.Time, live bool) (mins, events []logstore.Rec, hosts []HostRun, unread []Unread) {
	mins, events, hosts, unread, _ = records(cfg, dir, from, to, live)
	return mins, events, hosts, unread
}

// records is Records with the dropout counts in force in the period: the one
// as it starts, then each change in it.
func records(cfg *config.Config, dir string, from, to time.Time, live bool) (mins, events []logstore.Rec, hosts []HostRun, unread []Unread, drops []DropRun) {
	if dir != cfg.LogDir {
		c := *cfg
		c.LogDir = dir
		cfg = &c
	}
	f, t := from.Unix(), to.Unix()
	var days []string
	for _, d := range logstore.DaysBetween(logstore.FirstDay(cfg.LogDir, from), to.Add(24*time.Hour)) {
		if rawPath(cfg.LogDir, d) != "" {
			days = append(days, d)
		}
	}
	ended := map[string]bool{}
	var last []logstore.Rec // what was still going at the end of the latest day
	eachDay(cfg, days, func(r *DayResult) {
		last = r.Open
		for _, h := range r.Hosts {
			switch {
			case h.From <= f && len(hosts) > 0 && hosts[0].From <= f:
				hosts[0] = h // a later one recording as the period starts
			case h.From < t:
				hosts = append(hosts, h)
			}
		}
		for _, d := range r.Drops {
			switch {
			case d.From <= f:
				drops = []DropRun{d}
			case d.From < t:
				drops = addDrop(drops, d.After, d.From)
			}
		}
		for _, m := range r.Mins {
			if m.U >= f && m.U < t {
				mins = append(mins, m)
			}
		}
		for _, u := range r.Unread {
			if u.To >= f && u.From < t {
				u.From, u.To = max(u.From, f), min(u.To, t-1)
				if n := len(unread); n > 0 && unread[n-1].Format == u.Format && unread[n-1].By == u.By && !minsIn(mins, unread[n-1].To, u.From) {
					unread[n-1].To = u.To // carried on over midnight
				} else {
					unread = append(unread, u)
				}
			}
		}
		for _, e := range r.Events {
			if e.ID != "" {
				ended[e.ID] = true
			}
			start, end := logstore.EvStart(e), e.End
			if end == 0 {
				end = start
			}
			if end >= f && start < t {
				events = append(events, e)
			}
		}
	})
	var open []string                  // still going where the days read end, in order
	going := map[string]logstore.Rec{} // as at the latest day read
	for _, e := range last {
		if !ended[e.ID] && logstore.EvStart(e) < t {
			open = append(open, e.ID)
			going[e.ID] = e
		}
	}
	for _, d := range logstore.ListDays(cfg.LogDir) {
		if len(going) == 0 {
			break
		}
		if d.Day <= days[len(days)-1] || !hasRaw(d) {
			continue
		}
		r := AnalyseDays(cfg, []string{d.Day})[0]
		for _, e := range r.Events {
			if _, ok := going[e.ID]; ok {
				events = append(events, e)
				delete(going, e.ID)
			}
		}
		for _, e := range r.Open {
			if _, ok := going[e.ID]; ok {
				going[e.ID] = e
			}
		}
	}
	if !live {
		for _, id := range open {
			if e, ok := going[id]; ok {
				events = append(events, e)
			}
		}
	}
	sort.Slice(mins, func(a, b int) bool { return mins[a].U < mins[b].U })
	sort.SliceStable(events, func(a, b int) bool { return logstore.EvStart(events[a]) < logstore.EvStart(events[b]) })
	var merged []HostRun
	for _, h := range hosts {
		merged = addHost(merged, h.Host, h.From)
	}
	return mins, events, merged, unread, drops
}

// minsIn says whether any of the minutes read so far (oldest first) is
// between from and to.
func minsIn(mins []logstore.Rec, from, to int64) bool {
	for i := len(mins) - 1; i >= 0 && mins[i].U+60 > from; i-- {
		if mins[i].U < to {
			return true
		}
	}
	return false
}

// AnalyseDays works out each of these days (oldest first).
func AnalyseDays(cfg *config.Config, days []string) []*DayResult {
	out := make([]*DayResult, 0, len(days))
	eachDay(cfg, days, func(r *DayResult) { out = append(out, r) })
	return out
}

// Progress, when set, is told as each day of a report is started on: the nth
// of so many. The Viewer in the browser shows it (#164).
var Progress func(n, of int)

// eachDay works out each of these days in parallel, from the cache where it
// can, and gives them to use one at a time, oldest first. A day given isn't
// kept here, and the workers stay at most a few days ahead of use, so a long
// period's days aren't all in memory at once (#141).
func eachDay(cfg *config.Config, days []string, use func(*DayResult)) {
	base, _ := LoadBaseline(cfg.LogDir)
	n := BatchWorkers
	if n <= 0 {
		n = runtime.GOMAXPROCS(0)
	}
	n = min(len(days), n)
	type job struct {
		day  string
		done chan *DayResult
	}
	jobs := make(chan job)
	order := make(chan chan *DayResult, 2*n) // the days started, in order
	for range n {
		go func() {
			for j := range jobs {
				j.done <- cache.day(cfg, base, j.day)
			}
		}()
	}
	go func() {
		for _, d := range days {
			j := job{day: d, done: make(chan *DayResult, 1)}
			order <- j.done
			jobs <- j
		}
		close(jobs)
		close(order)
	}()
	n = 0
	for done := range order {
		if n++; Progress != nil {
			Progress(n, len(days))
		}
		use(<-done)
	}
}

// ---- one day ----

// WarmDays are the days whose raw logs warm the analyser up for day: the
// latest earlier one, and more before it while it starts in a dropout (a
// dropout that began earlier would otherwise seem to start there).
func WarmDays(dir, day string) []string {
	var before []string
	for _, d := range logstore.ListDays(dir) {
		if d.Day < day && hasRaw(d) {
			before = append(before, d.Day)
		}
	}
	var warm []string
	for i := len(before) - 1; i >= 0 && len(warm) < 7; i-- {
		warm = append([]string{before[i]}, warm...)
		if !startsDown(dir, before[i]) {
			break
		}
	}
	return warm
}

// startsDown says whether a day's raw log starts with every internet target
// failing: its first PING line, before any START.
func startsDown(dir, day string) bool {
	rc, err := logstore.OpenMaybeGz(filepath.Join(dir, logstore.FilePrefix+day+logstore.RawExt))
	if err != nil {
		return false
	}
	defer rc.Close()
	down := false
	logstore.ReadRaw(rc, func(e logstore.RawEntry) bool {
		switch e.Kind {
		case "START":
			return false
		case "PING":
			rs, err := logstore.ParsePing(e.Text)
			if err != nil {
				return false
			}
			n := 0
			for _, r := range rs {
				if r.Probe == "" && !strings.Contains(r.IP, ":") {
					if r.Fail == "" {
						return false
					}
					n++
				}
			}
			down = n > 0
			return false
		}
		return true
	})
	return down
}

// rawPath is a day's raw log, plain or compressed ("" when there's none).
func rawPath(dir, day string) string {
	p := filepath.Join(dir, logstore.FilePrefix+day+logstore.RawExt)
	for _, f := range []string{p, p + ".gz"} {
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() {
			return f
		}
	}
	return ""
}

// fileID tells a raw log file from any other: its name, size and first
// 64 KiB (the header names the host and the time; the rest follows from
// those for a file that only grows).
func fileID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|", filepath.Base(path), fi.Size())
	io.Copy(h, io.LimitReader(f, 64<<10))
	return hex.EncodeToString(h.Sum(nil))
}

// settingsKey is what of the settings the analysis depends on.
func settingsKey(cfg *config.Config) string {
	var b strings.Builder
	for _, r := range cfg.Rules {
		fmt.Fprintf(&b, "%s=%s|", r.Key, r.String())
	}
	fmt.Fprintf(&b, "%v|%v|%d|%v|%v|%v|%v|%v|%v|%d|%v|%d|%v|%v|", cfg.PingEvery, cfg.PingTimeout, cfg.DropAfter, cfg.LatencyHigh, cfg.LatencySevere,
		cfg.JitterHigh, cfg.DegLoss, cfg.DegLatency, cfg.DegJitter, cfg.HopCount, cfg.HopAuto, cfg.TraceMaxHops, cfg.Targets, cfg.Targets6)
	zone, off := time.Now().Zone()
	fmt.Fprintf(&b, "%s %s %d", time.Local, zone, off)
	return b.String()
}

// dayResultFormat changes when DayResult does, or what's concluded for it, so
// a cache made by a build with the same version number isn't read wrongly.
const dayResultFormat = 5

// baselineKey is which baselines a day and its warm-up days are judged by, and
// from when: only those, so measuring again leaves the days before it kept.
func baselineKey(base *Baseline, day string, warm []string) string {
	first := day
	if len(warm) > 0 {
		first = warm[0]
	}
	from, err1 := time.ParseInLocation(human.DayFormat, first, time.Local)
	to, err2 := time.ParseInLocation(human.DayFormat, day, time.Local)
	if err1 != nil || err2 != nil {
		return ""
	}
	// A day's last entries can be from a few minutes after midnight.
	var b strings.Builder
	for i, u := range base.InForce(from.Unix(), to.AddDate(0, 0, 1).Add(time.Hour).Unix()) {
		at := int64(0)
		if i > 0 {
			at = u.From
		}
		fmt.Fprintf(&b, "baseline %d from %d|", u.Baseline.Measured, at)
	}
	return b.String()
}

// dayKey stamps a day's result: the analyser's version, the settings, the
// baselines and the files read for it, without the day's own file unless own.
// ok is false when own and the day has no raw log.
func dayKey(cfg *config.Config, base *Baseline, day string, warm []string, own bool) (key string, ok bool) {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|%s|%s|%s|", about.Version, dayResultFormat, settingsKey(cfg), baselineKey(base, day, warm), day)
	for _, d := range warm {
		fmt.Fprintf(h, "%s=%s|", d, fileID(rawPath(cfg.LogDir, d)))
	}
	if own {
		id := fileID(rawPath(cfg.LogDir, day))
		if id == "" {
			return "", false
		}
		fmt.Fprintf(h, "%s=%s|", day, id)
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// dayRun is the analyser reading one day after its warm-up days. A day
// still being written keeps its run, to carry on from where it got to.
type dayRun struct {
	a       *Analyser
	tl      *tail
	res     *DayResult
	reading bool // past the warm-up: records are the day's
	warmKey string
}

func newDayRun(cfg *config.Config, base *Baseline, day string, warm []string) *dayRun {
	r := &dayRun{res: &DayResult{Day: day}, tl: &tail{day: day}}
	r.a = New(cfg, base, Out{Rec: func(rec logstore.Rec) {
		switch {
		case !r.reading:
		case rec.K == "m":
			r.res.Mins = append(r.res.Mins, rec)
		case !strings.HasSuffix(rec.Type, "_start"):
			r.res.Events = append(r.res.Events, rec)
		}
	}})
	feed := func(_ string, _ int64, e logstore.RawEntry) { r.a.Feed(e) }
	for _, w := range warm {
		wt := &tail{day: w}
		wt.read(cfg.LogDir, -1, feed)
		wt.flush(feed)
	}
	r.a.resetSkipped() // the warm-up's
	r.reading = true
	return r
}

// read carries on reading the day's file. An entry is written in one go, so
// the last one is given too when the file ends on a whole line.
func (r *dayRun) read(dir string, finished bool) {
	feed := func(_ string, _ int64, e logstore.RawEntry) {
		if e.Kind == "DROPTRACE" {
			if h, err := logstore.ParseHeader(e.Text); err == nil {
				r.res.Hosts = addHost(r.res.Hosts, h.Host, e.T.Unix())
			}
		}
		r.a.Feed(e)
		if e.Kind == "SETTINGS" {
			r.res.Drops = addDrop(r.res.Drops, logstore.ParseSettings(e.Text).DropAfter, e.T.Unix())
		}
	}
	r.tl.read(dir, -1, feed)
	if finished || len(r.tl.part) == 0 {
		r.tl.flush(feed)
	}
}

// result is a copy of what the run has, with what's still going as at its
// last entry.
func (r *dayRun) result(key string) *DayResult {
	res := &DayResult{Key: key, Day: r.res.Day, Unread: r.a.Skipped()}
	res.Mins = append(res.Mins, r.res.Mins...)
	res.Events = append(res.Events, r.res.Events...)
	res.Hosts = append(res.Hosts, r.res.Hosts...)
	res.Drops = append(res.Drops, r.res.Drops...)
	if last := r.a.Last(); !last.IsZero() {
		res.Open = r.a.Open(last)
	}
	return res
}

// ---- the cache ----

const memLimit = 64 << 20 // bytes of finished days kept in memory (compressed)

type dayCache struct {
	mu     sync.Mutex
	mem    map[string]*memEntry   // finished days, by key
	used   int                    // bytes in mem
	runs   map[string]*dayRun     // days still being written, by folder and day
	locks  map[string]*sync.Mutex // one worker at a time per folder and day
	pruned bool
}

type memEntry struct {
	b    []byte // the result, as gzipped JSON
	used time.Time
}

var cache = &dayCache{mem: map[string]*memEntry{}, runs: map[string]*dayRun{}, locks: map[string]*sync.Mutex{}}

// finished says whether a day's raw log is done with: a day before today
// that's compressed, or hasn't changed for 10 minutes (lines that finish
// after midnight are written there for a few minutes). Should it change
// after all, its key does too.
func finished(dir, day string) bool {
	if day >= time.Now().Format(human.DayFormat) {
		return false
	}
	p := rawPath(dir, day)
	if strings.HasSuffix(p, ".gz") {
		return true
	}
	fi, err := os.Stat(p)
	return err == nil && time.Since(fi.ModTime()) > 10*time.Minute
}

// day works out one day, from the cache where it can.
func (c *dayCache) day(cfg *config.Config, base *Baseline, day string) *DayResult {
	dir := cfg.LogDir
	c.mu.Lock()
	lk := c.locks[dir+"|"+day]
	if lk == nil {
		lk = &sync.Mutex{}
		c.locks[dir+"|"+day] = lk
	}
	c.mu.Unlock()
	lk.Lock()
	defer lk.Unlock()

	warm := WarmDays(dir, day)
	key, ok := dayKey(cfg, base, day, warm, true)
	if !ok {
		return &DayResult{Day: day}
	}
	// The Viewer's copies never grow, however new they are (#116).
	done := finished(dir, day)
	if !done && cfg.Origin == nil {
		return c.growing(cfg, base, day, warm)
	}
	if res := c.get(key); res != nil {
		return res
	}
	r := newDayRun(cfg, base, day, warm)
	r.read(dir, true)
	res := r.result(key)
	c.put(key, res, done)
	return res
}

// growing carries on the run of a day still being written, or starts it
// again when what it was warmed up on has changed.
func (c *dayCache) growing(cfg *config.Config, base *Baseline, day string, warm []string) *DayResult {
	dir := cfg.LogDir
	wk, _ := dayKey(cfg, base, day, warm, false) // the warm-up and settings, without the day's own file
	c.mu.Lock()
	r := c.runs[dir+"|"+day]
	c.mu.Unlock()
	if r == nil || r.warmKey != wk {
		r = newDayRun(cfg, base, day, warm)
		r.warmKey = wk
		c.mu.Lock()
		c.runs[dir+"|"+day] = r
		for k := range c.runs { // only the latest days are still being written
			if _, d, _ := strings.Cut(k, "|"); d < time.Now().AddDate(0, 0, -1).Format(human.DayFormat) {
				delete(c.runs, k)
			}
		}
		c.mu.Unlock()
	}
	r.read(dir, false)
	return r.result("")
}

func (c *dayCache) get(key string) *DayResult {
	c.mu.Lock()
	e := c.mem[key]
	if e != nil {
		e.used = time.Now()
	}
	c.mu.Unlock()
	var b []byte
	if e != nil {
		b = e.b
	} else if dir := diskCache(); dir != "" {
		p := filepath.Join(dir, key+".json.gz")
		if b, _ = os.ReadFile(p); b != nil {
			now := time.Now()
			os.Chtimes(p, now, now) // in use: kept
		}
	}
	if b == nil {
		return nil
	}
	res := decodeDay(b)
	if res == nil || res.Key != key {
		return nil
	}
	if e == nil {
		c.remember(key, b)
	}
	return res
}

// put keeps a day's result in memory, and on disk if it's to outlast this run.
func (c *dayCache) put(key string, res *DayResult, disk bool) {
	b := encodeDay(res)
	if b == nil {
		return
	}
	c.remember(key, b)
	dir := diskCache()
	if !disk || dir == "" || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	c.prune(dir)
	p := filepath.Join(dir, key+".json.gz")
	tmp, err := os.CreateTemp(dir, ".day-*")
	if err != nil {
		return
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil || os.Rename(tmp.Name(), p) != nil {
		os.Remove(tmp.Name())
	}
}

// remember keeps a result in memory, forgetting the least recently used
// past memLimit.
func (c *dayCache) remember(key string, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.mem[key]; old != nil {
		c.used -= len(old.b)
	}
	c.mem[key] = &memEntry{b: b, used: time.Now()}
	c.used += len(b)
	for c.used > memLimit && len(c.mem) > 1 {
		oldest := ""
		for k, e := range c.mem {
			if oldest == "" || e.used.Before(c.mem[oldest].used) {
				oldest = k
			}
		}
		c.used -= len(c.mem[oldest].b)
		delete(c.mem, oldest)
	}
}

// prune deletes cached days not used for 60 days, once a run.
func (c *dayCache) prune(dir string) {
	c.mu.Lock()
	done := c.pruned
	c.pruned = true
	c.mu.Unlock()
	if done {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > 60*24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func encodeDay(res *DayResult) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if json.NewEncoder(zw).Encode(res) != nil || zw.Close() != nil {
		return nil
	}
	return buf.Bytes()
}

func decodeDay(b []byte) *DayResult {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	var res DayResult
	if json.NewDecoder(io.LimitReader(zr, 256<<20)).Decode(&res) != nil {
		return nil
	}
	return &res
}
