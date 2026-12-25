// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Live runs the analyser over a profile's raw log as the engine writes it, in
// the monitor's own process (dev-docs/design/architecture.md). It reads the
// file, not the engine's state, about once a second, so it works out the same
// as reading the files later, and nothing it does can hold up the recording.
//
// It starts before the engine writes its START line, replaying the day so far
// and the most recent earlier day's file to rebuild its state, quietly: what
// the run before it concluded is already in the events log and was alerted.
// From the START on, it writes to the events log and sends alerts.
//
// A panic in the analyser is caught and written to the system log; the entry
// that caused it is skipped and the analyser is rebuilt by replaying the log.
// After maxErrors in an hour it gives up until the monitor restarts, and the
// status says so. The engine records throughout.
type Live struct {
	mu     sync.Mutex
	cfg    *config.Config
	dir    string
	out    LiveOut
	notify *Notifier
	a      *Analyser // nil once it has given up

	tails  []*tail // the day files being followed, oldest first
	hold   string  // the folder results are being held in (#118), "" when they aren't
	first  string  // the earliest day file read when it started
	quiet  bool    // replaying: nothing written, nothing alerted
	recent []logstore.Rec
	notes  []Note

	baseMod    time.Time
	skip       map[string]bool // entries that made the analyser panic: "day@offset"
	errs       []time.Time
	rebuilding bool
	again      bool
	stoppedWhy string
	now        func() time.Time
	cancel     context.CancelFunc
	done       chan struct{}
}

// LiveOut is where Live writes.
type LiveOut struct {
	Events func(t time.Time, text string) // the events log
	System func(t time.Time, text string) // the system log: the analyser's own trouble
}

const maxErrors = 3 // panics in an hour before the analyser gives up

// StartLive replays the log so far, then follows it. Start it before the
// engine starts writing.
func StartLive(cfg *config.Config, notify *Notifier, out LiveOut) *Live {
	l := startLive(cfg, notify, out, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	go l.run(ctx)
	return l
}

// feedHook, when set (by tests), runs before each entry goes to the analyser.
var feedHook func(e logstore.RawEntry)

// osWarn writes to the operating system's log (the journal, or Windows' Event Log).
var osWarn = platform.LogWarn

// startLive replays the log so far; the caller follows it.
func startLive(cfg *config.Config, notify *Notifier, out LiveOut, now func() time.Time) *Live {
	l := replay(cfg, notify, out, now)
	out.Events(now(), fmt.Sprintf("ANALYSER DropTrace %s: the events below are its conclusions from the raw log (read from %s on, to pick up where the last run left off)", about.Version, l.first))
	if notify != nil {
		notify.LogTo(out.Events)
	}
	return l
}

// StateAt is what the analyser works out from a folder of logs as at a time
// (the Viewer's "now", the end of its logs): that day's file read after its
// warm-up days, as the live analyser does when it starts.
func StateAt(cfg *config.Config, at time.Time) LiveState {
	none := func(time.Time, string) {}
	return replay(cfg, nil, LiveOut{Events: none, System: none}, func() time.Time { return at }).State(at)
}

// replay reads the day so far after its warm-up days, quietly.
func replay(cfg *config.Config, notify *Notifier, out LiveOut, now func() time.Time) *Live {
	l := &Live{cfg: cfg, dir: cfg.LogDir, out: out, notify: notify, skip: map[string]bool{}, done: make(chan struct{}), now: now}
	base, _ := LoadBaseline(cfg.LogDir)
	if fi, err := os.Stat(BaselinePath(cfg.LogDir)); err == nil {
		l.baseMod = fi.ModTime()
	}
	t := now()
	today := t.Format(human.DayFormat)
	warm := WarmDays(l.dir, today)
	l.first = today
	if len(warm) > 0 {
		l.first = warm[0]
	}
	l.mu.Lock()
	l.a = l.newAnalyser(base)
	for _, w := range warm {
		l.tails = append(l.tails, &tail{day: w})
	}
	l.tails = append(l.tails, &tail{day: today, quietSince: t})
	l.quiet = true
	for _, tl := range l.tails {
		tl.read(l.dir, -1, l.feed)
		tl.flush(l.feed)
	}
	l.quiet = false
	l.tails = l.tails[len(l.tails)-1:]
	l.mu.Unlock()
	return l
}

// Hold follows the results being held in dir (#118) after the profile's own
// logs, so the live status and the alerts carry on. What's already there (a
// hold from before the monitor restarted) is read quietly.
func (l *Live) Hold(dir string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hold = dir
	now := l.now()
	l.quiet = true
	for _, d := range logstore.ListDays(dir) {
		if hasRaw(d) {
			tl := &tail{day: d.Day, dir: dir, quietSince: now}
			tl.read(l.dir, -1, l.feed)
			l.tails = append(l.tails, tl)
		}
	}
	l.quiet = false
	if today := now.Format(human.DayFormat); l.tails[len(l.tails)-1].dir == "" || l.tails[len(l.tails)-1].day < today {
		l.tails = append(l.tails, &tail{day: today, dir: dir, quietSince: now})
	}
}

// EndHold brings the held results back into the profile's logs with merge,
// which says where each day's raw lines start there, and carries on
// following them from the same line.
func (l *Live) EndHold(merge func() (map[string]int64, error)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, tl := range l.tails {
		tl.read(l.dir, -1, l.feed)
	}
	at, err := merge()
	l.hold = ""
	now := l.now()
	keep := l.tails[:0]
	for _, tl := range l.tails {
		if tl.dir == "" {
			if _, moved := at[tl.day]; !moved {
				keep = append(keep, tl)
				continue
			}
			tl.flush(l.feed) // the held lines follow it in the same file
			continue
		}
		pos, moved := at[tl.day]
		if !moved {
			tl.flush(l.feed)
			continue
		}
		tl.dir, tl.off, tl.heldAt, tl.quietSince = "", tl.off+pos, tl.heldAt+pos, now
		keep = append(keep, tl)
	}
	l.tails = keep
	if len(l.tails) == 0 { // nothing was held, and the merge took the rest: from here on
		tl := &tail{day: now.Format(human.DayFormat), quietSince: now}
		l.quiet = true
		none := func(string, int64, logstore.RawEntry) {}
		tl.read(l.dir, -1, none)
		tl.flush(none)
		l.quiet = false
		l.tails = []*tail{tl}
	}
	return err
}

func hasRaw(d logstore.DayFile) bool {
	for _, f := range d.Files {
		if strings.HasSuffix(f, logstore.RawExt) || strings.HasSuffix(f, logstore.RawExt+".gz") {
			return true
		}
	}
	return false
}

func (l *Live) newAnalyser(base *Baseline) *Analyser {
	return New(l.cfg, base, Out{
		Line: func(t time.Time, text string) {
			if !l.quiet {
				l.out.Events(t, text)
			}
		},
		Rec: func(r logstore.Rec) {
			if r.K == "e" && !strings.HasSuffix(r.Type, "_start") {
				l.recent = append(l.recent, r)
				if len(l.recent) > 300 {
					l.recent = l.recent[len(l.recent)-300:]
				}
			}
		},
		Note: func(n Note) {
			if l.quiet {
				return
			}
			l.notes = append(l.notes, n)
			if len(l.notes) > 50 {
				l.notes = l.notes[len(l.notes)-50:]
			}
			if l.notify != nil {
				l.notify.Alert(n)
			}
		},
	})
}

func (l *Live) run(ctx context.Context) {
	defer close(l.done)
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		l.poll()
		if n++; n%60 == 0 {
			l.checkBaseline()
		}
	}
}

// Stop reads what's left (the engine's STOP line and what came before it),
// and stops following. Stop the engine first.
func (l *Live) Stop() {
	if l.cancel != nil {
		l.cancel()
		<-l.done
	}
	l.poll()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, tl := range l.tails {
		tl.flush(l.feed)
	}
}

// poll reads what's new: the latest day's file, and the day before for a
// couple of minutes after midnight (a traceroute that started before
// midnight is written to it when it finishes).
func (l *Live) poll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if today := now.Format(human.DayFormat); today > l.tails[len(l.tails)-1].day {
		l.tails = append(l.tails, &tail{day: today, dir: l.hold, quietSince: now})
	}
	for _, tl := range l.tails {
		if tl.read(l.dir, -1, l.feed) {
			tl.quietSince = now
		}
	}
	keep := l.tails[:0]
	for i, tl := range l.tails {
		if i < len(l.tails)-1 && l.hold == "" && (tl.compressed || now.Sub(tl.quietSince) > 2*time.Minute) {
			tl.flush(l.feed)
			continue
		}
		keep = append(keep, tl)
	}
	l.tails = keep
}

// feed gives the analyser one entry, catching a panic.
func (l *Live) feed(day string, at int64, e logstore.RawEntry) {
	pos := fmt.Sprintf("%s@%d", day, at)
	if l.a == nil || l.skip[pos] {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			l.crashed(pos, e, r)
		}
	}()
	if feedHook != nil {
		feedHook(e)
	}
	l.a.Feed(e)
}

// crashed handles a panic in the analyser: the entry is skipped from now on,
// and the analyser is rebuilt from the log without it.
func (l *Live) crashed(pos string, e logstore.RawEntry, r any) {
	l.skip[pos] = true
	now := l.now()
	errs := l.errs[:0]
	for _, t := range l.errs {
		if now.Sub(t) < time.Hour {
			errs = append(errs, t)
		}
	}
	l.errs = append(errs, now)
	msg := fmt.Sprintf("the analyser failed on a %s line of the raw log (%s, from %s): %v", e.Kind, pos, e.T.Format("15:04:05"), r)
	osWarn(msg + "\n" + string(debug.Stack()))
	if len(l.errs) >= maxErrors {
		l.a = nil
		l.stoppedWhy = fmt.Sprintf("the analyser stopped after failing %d times in an hour; the raw log is still being recorded, and it starts again with the monitor", len(l.errs))
		l.out.System(now, "WARNING "+msg+"; "+l.stoppedWhy)
		return
	}
	l.out.System(now, "WARNING "+msg+"; skipping that line and rebuilding the analyser from the log")
	if l.rebuilding {
		l.again = true // the rebuild going on starts over
		return
	}
	l.rebuild()
}

// rebuild makes a new analyser and replays the log up to where the old one
// got to, quietly: the day files being followed, and the one before them.
// The public IP, the CGNAT check and the clock carry over when they're older
// than that (the engine logs them again only when they change).
func (l *Live) rebuild() {
	for {
		l.rebuilding, l.again = true, false
		var base *Baseline
		old := l.a
		if old != nil {
			base = old.Base
		} else {
			base, _ = LoadBaseline(l.dir)
		}
		l.a = l.newAnalyser(base)
		l.recent = nil
		wasQuiet := l.quiet
		l.quiet = true
		if l.tails[0].day > l.first {
			for _, w := range WarmDays(l.dir, l.tails[0].day) {
				r := &tail{day: w}
				r.read(l.dir, -1, l.feed)
				r.flush(l.feed)
			}
		}
		for _, tl := range l.tails {
			r := &tail{day: tl.day, dir: tl.dir}
			r.read(l.dir, tl.pos(), l.feed)
			r.flush(l.feed)
		}
		if a := l.a; a != nil && old != nil {
			if a.PublicIP == "" {
				a.PublicIP, a.PublicIPAt = old.PublicIP, old.PublicIPAt
			}
			if a.CGNAT == "" {
				a.CGNAT, a.CGNATDetail = old.CGNAT, old.CGNATDetail
			}
			if a.clock == -1 {
				a.clock, a.clockWhy = old.clock, old.clockWhy
			}
		}
		l.quiet = wasQuiet
		l.rebuilding = false
		if l.a == nil || !l.again {
			return
		}
	}
}

// checkBaseline picks up a new baseline (`droptrace setup`, or the engine
// finishing its measuring).
func (l *Live) checkBaseline() {
	fi, err := os.Stat(BaselinePath(l.dir))
	if err != nil || fi.ModTime().Equal(l.baseMod) {
		return
	}
	b, err := LoadBaseline(l.dir)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.baseMod = fi.ModTime()
	if l.a != nil {
		l.a.SetBaseline(b)
	}
}

// Signal passes the analyser's rules a condition that isn't in the raw log:
// DropTrace's own operations (low disk space, a web login lockout, the wrong
// network), which never make incidents.
func (l *Live) Signal(t time.Time, watch, cond string, on, once bool, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.a == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			osWarn(fmt.Sprintf("the analyser failed on a %s signal: %v", cond, r))
		}
	}()
	l.a.Eng.Signal(t, watch, cond, on, once, detail)
}

// LiveState is what the analyser has worked out so far, for the status.
type LiveState struct {
	Open        []logstore.Rec   // events still going
	Incidents   []logstore.Rec   // incidents still going
	Notes       []Note           // the latest alert notes, for the desktop apps
	Recent      []logstore.Rec   // the latest events, newest first
	Internet    GroupLive        // an internet dropout going on
	IPv6        GroupLive        // an IPv6 dropout going on
	Probes      []ProbeLive      // the router, the hops watched, the targets
	DNS, TCP    []logstore.Check // the latest checks
	TLS         []logstore.TLSCheck
	MTU         *MTULive      // the latest path MTU test
	LastTrace   *logstore.Rec // the latest traceroute
	PublicIP    string
	PublicIPAt  int64
	Clock       int    // 1 synchronised, 0 not, -1 not known
	ClockWhy    string // why not
	CGNAT       string // "yes", "no", or "" when not known
	CGNATDetail string
	Degraded    bool    // the connection counts as degraded now
	Dropouts    int     // internet dropouts ended since the monitor started
	DropoutSecs float64 // and how long they lasted
	Alerts      NotifyStatus
	Stopped     string // the analyser gave up after errors: why
}

// State is what the analyser has worked out, as at now.
func (l *Live) State(now time.Time) LiveState {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := LiveState{Stopped: l.stoppedWhy, Clock: -1, Notes: append([]Note(nil), l.notes...)}
	if l.notify != nil {
		s.Alerts = l.notify.Status()
	}
	for i := len(l.recent) - 1; i >= 0 && len(s.Recent) < 40; i-- {
		s.Recent = append(s.Recent, l.recent[i])
	}
	a := l.a
	if a == nil {
		return s
	}
	s.Open, s.Incidents = a.Open(now), a.Eng.Open()
	s.Internet, s.IPv6 = a.inet.live(), a.inet6.live()
	s.Probes, s.DNS, s.TCP, s.LastTrace = a.probesNow(), a.dnsNow, a.tcpNow, a.lastTrace
	s.TLS, s.MTU = a.tlsNow, a.mtuNow
	s.PublicIP, s.Clock, s.ClockWhy = a.PublicIP, a.clock, a.clockWhy
	if !a.PublicIPAt.IsZero() {
		s.PublicIPAt = a.PublicIPAt.Unix()
	}
	s.CGNAT, s.CGNATDetail, s.Degraded = a.CGNAT, a.CGNATDetail, a.Degraded
	s.Dropouts, s.DropoutSecs = a.DropoutsTotal, a.DropoutSecsTotal
	return s
}

// OpenEvents is the events still going on (analyser.LiveView, for reports).
func (l *Live) OpenEvents(now time.Time) []logstore.Rec {
	return l.State(now).Open
}

// ---- following a day's file ----

// tail reads one day's raw log as it grows, entry by entry. The last entry
// read is held until the next one starts, since a traceroute's hops follow
// it on lines of their own.
type tail struct {
	day        string
	dir        string // the hold's folder, for a file in it; "" for the profile's own
	off        int64  // bytes read so far
	part       []byte // a line not finished yet
	held       *logstore.RawEntry
	heldAt     int64
	quietSince time.Time // when new bytes last came
	compressed bool      // the file was compressed: the day is over
}

// pos is where the next entry to give the analyser starts.
func (tl *tail) pos() int64 {
	if tl.held != nil {
		return tl.heldAt
	}
	return tl.off - int64(len(tl.part))
}

// readChunk is how much of a file read takes at a time: a day's raw log
// (10 MB or more) is never held whole.
var readChunk = 256 << 10

// read gives feed each entry finished since the last read, up to the byte
// upTo (a replay up to there), or to the end when upTo is below 0. An entry
// is written in one go, so when nothing new has come since the last read, the
// entry held back is finished. It says whether anything new came.
func (tl *tail) read(dir string, upTo int64, feed func(day string, at int64, e logstore.RawEntry)) bool {
	if upTo >= 0 && upTo <= tl.off {
		return false
	}
	if tl.dir != "" {
		dir = tl.dir
	}
	base := filepath.Join(dir, logstore.FilePrefix+tl.day+logstore.RawExt)
	rc, err := logstore.OpenMaybeGz(base)
	if err != nil {
		return false
	}
	defer rc.Close()
	if f, ok := rc.(*os.File); ok {
		if _, err := f.Seek(tl.off, io.SeekStart); err != nil {
			return false
		}
	} else {
		tl.compressed = true
		if _, err := io.CopyN(io.Discard, rc, tl.off); err != nil {
			return false
		}
	}
	var r io.Reader = rc
	if upTo >= 0 {
		r = io.LimitReader(rc, upTo-tl.off)
	}
	buf := make([]byte, readChunk)
	got := false
	for {
		n, err := r.Read(buf)
		if n > 0 {
			got = true
			tl.lines(buf[:n], feed)
		}
		if err != nil {
			break
		}
	}
	if !got {
		tl.flush(feed)
	}
	return got
}

// lines takes the next bytes of the file: the lines they finish, and the
// start of the next one.
func (tl *tail) lines(chunk []byte, feed func(day string, at int64, e logstore.RawEntry)) {
	lineAt := tl.off - int64(len(tl.part))
	tl.off += int64(len(chunk))
	data := chunk
	if len(tl.part) > 0 {
		data = append(tl.part, chunk...)
	}
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(data[:i]), "\r")
		at := lineAt
		data, lineAt = data[i+1:], lineAt+int64(i)+1
		if strings.HasPrefix(line, " ") {
			if tl.held != nil {
				tl.held.More = append(tl.held.More, strings.TrimLeft(line, " "))
			}
			continue
		}
		if tl.held != nil {
			feed(tl.day, tl.heldAt, *tl.held)
			tl.held = nil
		}
		if e, ok := logstore.ParseRawLine(line); ok {
			tl.held, tl.heldAt = &e, at
		}
	}
	tl.part = append([]byte(nil), data...) // its own copy: chunk is reused
}

// flush gives feed the entry held back: it's finished.
func (tl *tail) flush(feed func(day string, at int64, e logstore.RawEntry)) {
	if tl.held != nil {
		e, at := *tl.held, tl.heldAt
		feed(tl.day, at, e)
		tl.held = nil
	}
}
