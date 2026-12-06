package main

// The DropTrace Viewer (docs/viewer.md): the dashboard's Overview, Details,
// Logs and Export, read-only, for logs that came from somewhere else.
//
// It opens a Viewer export, an evidence ZIP, a ZIP or .tar.gz of logs (the
// scripts' collect makes these), or a folder of logs. The files it can use are
// copied into a private temporary folder, which is then read exactly the way
// the desktop app reads a log folder, and deleted when the Viewer closes.
// Days that only have the shared .log (the scripts) get their minute data
// rebuilt from it (viewer_scripts.go). Nothing is ever written back.

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Limits on what the Viewer unpacks, so a broken or hostile file can't fill
// the disk: bytes actually written, not what the archive claims.
var (
	viewerMaxFile    int64 = 2 << 30 // one file
	viewerMaxTotal   int64 = 8 << 30 // everything
	viewerMaxFiles         = 20000
	viewerMaxEntries       = 200000 // entries looked at (most are skipped)
)

const viewerTempPrefix = "droptrace-viewer-"

// ExportOrigin says where the logs being viewed came from. A Config that has
// one belongs to the Viewer: reports name that machine, not this one.
type ExportOrigin struct {
	Host    string
	Version string          // the DropTrace that wrote the logs, when known
	Edition string          // app or scripts
	Partial bool            // the settings came from the logs' MONITOR STARTED line: the rest weren't recorded
	Rebuilt map[string]bool // days whose .jsonl the Viewer made from the .log (not exported again)
}

// ViewerInfo is what the page shows about the file being viewed.
type ViewerInfo struct {
	File     string   `json:"file"`
	Kind     string   `json:"kind"` // viewer export, evidence ZIP, logs
	Made     int64    `json:"made,omitempty"`
	From     int64    `json:"from"`
	To       int64    `json:"to"`
	Host     string   `json:"host,omitempty"`
	Version  string   `json:"version,omitempty"`
	Edition  string   `json:"edition,omitempty"`
	Depth    string   `json:"depth"` // full, or basic (the shared logs only)
	Days     int      `json:"days"`
	Checked  int      `json:"checked,omitempty"`  // files whose SHA-256 matched the manifest
	Problems []string `json:"problems,omitempty"` // checksums that didn't match, files missing
	Notes    []string `json:"notes,omitempty"`
	CanOpen  bool     `json:"can_open,omitempty"` // "Open another file" works here
}

// viewerSource is an opened file, unpacked into its own temporary folder.
type viewerSource struct {
	dir    string // the temporary folder (removed by Close)
	logDir string
	cfg    *Config
	info   ViewerInfo
	asAt   time.Time // the end of the data: the Viewer's "now"
}

func (v *viewerSource) Close() {
	if v != nil && v.dir != "" {
		os.RemoveAll(v.dir)
	}
}

var dayFileRe = regexp.MustCompile(`^droptrace-\d{4}-\d{2}-\d{2}\.(log|hits\.log|details\.log|events\.log|jsonl)(\.gz)?$`)

// viewerKeep says where a file in the source goes in the temporary folder
// ("" to skip it), from its name alone. Only these names are ever written,
// so a path in an archive can never place a file anywhere else.
func viewerKeep(name string) (dest string) {
	name = strings.ReplaceAll(name, `\`, "/")
	base := path.Base(name)
	parent := path.Base(path.Dir(name))
	switch {
	case dayFileRe.MatchString(base):
		return "logs/" + base
	case base == baselineFile || base == speedFile:
		return "logs/" + base
	case parent == "config" && (base == fileCore || base == fileEvents || base == fileReport):
		return "config/" + base
	case name == viewerManifest || name == "summary.txt":
		return name // at the top only
	}
	return ""
}

// unpacker copies the files the Viewer keeps into the temporary folder.
type unpacker struct {
	dir     string
	total   int64
	files   int
	entries int
	sums    map[string]string // dest -> SHA-256 of what was written
	srcName map[string]string // dest -> name in the source (for checking against the manifest)
}

func (u *unpacker) take(name string, r io.Reader) error {
	u.entries++
	if u.entries > viewerMaxEntries {
		return errors.New("it has too many files to be a DropTrace export")
	}
	dest := viewerKeep(name)
	if dest == "" {
		return nil
	}
	if _, dup := u.sums[dest]; dup {
		return nil // the first copy wins
	}
	if u.files++; u.files > viewerMaxFiles {
		return errors.New("it has too many log files")
	}
	p := filepath.Join(u.dir, filepath.FromSlash(dest))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	limit := viewerMaxFile
	if left := viewerMaxTotal - u.total; left < limit {
		limit = left
	}
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, limit+1))
	f.Close()
	u.total += n
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if n > limit {
		return fmt.Errorf("%s is too big to open (the Viewer stops at %s per file and %s in all)", name, humanBytes(viewerMaxFile), humanBytes(viewerMaxTotal))
	}
	u.sums[dest] = hex.EncodeToString(h.Sum(nil))
	u.srcName[dest] = strings.ReplaceAll(name, `\`, "/")
	return nil
}

func (u *unpacker) fromZip(file string) error {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return fmt.Errorf("it isn't a ZIP file DropTrace can read (%v)", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if !f.Mode().IsRegular() { // folders, links and anything else are skipped
			u.entries++
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("%s: %v", f.Name, err)
		}
		err = u.take(f.Name, rc)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *unpacker) fromTarGz(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("it isn't a .tar.gz file DropTrace can read (%v)", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("it isn't a .tar.gz file DropTrace can read (%v)", err)
		}
		if h.Typeflag != tar.TypeReg {
			u.entries++
			continue
		}
		if err := u.take(h.Name, tr); err != nil {
			return err
		}
	}
}

// fromFolder reads a folder (and folders inside it, a few levels down),
// never following links.
func (u *unpacker) fromFolder(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable parts are skipped
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if rel != "." && strings.Count(filepath.ToSlash(rel), "/") >= 3 {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		return u.take(filepath.ToSlash(rel), f)
	})
}

// openViewerSource opens a file or folder for the Viewer.
func openViewerSource(src string) (*viewerSource, error) {
	fi, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	cleanOldViewerTemps()
	dir, err := os.MkdirTemp("", viewerTempPrefix)
	if err != nil {
		return nil, err
	}
	v := &viewerSource{dir: dir, logDir: filepath.Join(dir, "logs")}
	ok := false
	defer func() {
		if !ok {
			v.Close()
		}
	}()
	u := &unpacker{dir: dir, sums: map[string]string{}, srcName: map[string]string{}}
	lower := strings.ToLower(src)
	switch {
	case fi.IsDir():
		err = u.fromFolder(src)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		err = u.fromTarGz(src)
	default:
		err = u.fromZip(src)
	}
	if err != nil {
		return nil, err
	}
	os.MkdirAll(v.logDir, 0o700)
	v.info.File = filepath.Base(src)
	days := listDays(v.logDir)
	if len(days) == 0 {
		return nil, errors.New("there are no DropTrace logs in it")
	}
	v.info.Days = len(days)

	// What it is.
	var man *ViewerManifest
	if b, err := os.ReadFile(filepath.Join(dir, viewerManifest)); err == nil {
		var m ViewerManifest
		if json.Unmarshal(b, &m) == nil && m.Kind == viewerExportKind {
			if m.Format > viewerExportFormat {
				return nil, fmt.Errorf("it was made by a newer DropTrace (%s, Viewer export format %d); get the newest Viewer to open it", m.Version, m.Format)
			}
			man = &m
		}
	}
	origin := &ExportOrigin{}
	if man != nil {
		v.info.Kind = "Viewer export"
		v.info.Made, v.info.From, v.info.To = man.Made, man.From, man.To
		origin.Host, origin.Version, origin.Edition = man.Host, man.Version, man.Edition
		v.checkManifest(man, u)
		setViewerZone(man.TimeZone, man.ZoneName, man.UTCOffset)
	} else {
		v.info.Kind = "logs"
		if _, err := os.Stat(filepath.Join(dir, "summary.txt")); err == nil {
			v.info.Kind = "evidence ZIP"
		}
		if off, name, ok := logOffset(v.logDir, days); ok {
			setViewerZone("", name, off)
		}
	}

	// Days with only the shared logs (the scripts) get their minute data rebuilt.
	var bare []string
	for _, d := range days {
		if !hasDayFile(d, ".jsonl") {
			bare = append(bare, d.Day)
		}
	}
	if err := rebuildDaysData(v.logDir, bare); err != nil {
		return nil, err
	}
	basic := len(bare)
	v.info.Depth = "full"
	if basic == len(days) {
		v.info.Depth = "basic"
	} else if basic > 0 {
		v.info.Depth = "mixed"
	}

	// The settings: the export's own, or what the logs say.
	started := lastStartedLine(v.logDir, days)
	if origin.Version == "" {
		origin.Version, origin.Edition = started.version, started.edition
	}
	set, err := readConfigSet(filepath.Join(dir, "config", fileCore))
	if err != nil {
		return nil, err
	}
	if err := checkConfigFormats(set); err != nil {
		return nil, err
	}
	if set.exists(fileCore) {
		v.cfg, _ = buildConfig(set.All, false)
	} else {
		v.cfg, _ = buildConfig(mergeValues(set.All, started.settings()), false)
		origin.Partial = true
		v.info.Notes = append(v.info.Notes, "Its settings weren't included: only what the logs record is shown.")
	}
	if v.info.Kind == "evidence ZIP" {
		host, svc := readSummaryText(filepath.Join(dir, "summary.txt"))
		if origin.Host == "" {
			origin.Host = host
		}
		if v.cfg.Service == (ServiceDetails{}) {
			v.cfg.Service = svc
			v.cfg.Raw["CUSTOMER_NAME"], v.cfg.Raw["ISP_NAME"], v.cfg.Raw["SERVICE_ID"], v.cfg.Raw["CONNECTION_TYPE"] = svc.Customer, svc.ISP, svc.ServiceID, svc.Connection
		}
	}
	origin.Rebuilt = map[string]bool{}
	for _, d := range bare {
		origin.Rebuilt[d] = true
	}
	v.cfg.Origin = origin
	v.cfg.LogDir = v.logDir
	v.cfg.Path, v.cfg.File, v.cfg.Files, v.cfg.Profile = "", "", nil, ""
	if man != nil {
		v.cfg.Profile = man.Profile
	}
	v.info.Host, v.info.Version, v.info.Edition = origin.Host, origin.Version, origin.Edition

	// The period it covers, and the Viewer's "now".
	first, last := dayRange(days)
	if v.info.From == 0 {
		v.info.From = first.Unix()
	}
	if v.info.To == 0 {
		v.info.To = latestStamp(v.logDir, days).Unix()
		if v.info.To < v.info.From {
			v.info.To = last.Unix()
		}
	}
	end := time.Unix(v.info.To, 0)
	if v.info.Made > 0 && v.info.Made < v.info.To {
		end = time.Unix(v.info.Made, 0)
	}
	if end.After(time.Now()) {
		end = time.Now()
	}
	v.asAt = end
	ok = true
	return v, nil
}

// checkManifest compares every file kept with the manifest's SHA-256.
func (v *viewerSource) checkManifest(man *ViewerManifest, u *unpacker) {
	listed := map[string]ViewerFile{}
	for _, f := range man.Files {
		listed[f.Name] = f
	}
	for dest, sum := range u.sums {
		name := u.srcName[dest]
		f, ok := listed[name]
		switch {
		case name == viewerManifest:
		case !ok:
			v.info.Problems = append(v.info.Problems, name+" isn't in the export's list of files: it was added afterwards")
		case f.SHA256 != sum:
			v.info.Problems = append(v.info.Problems, name+" has changed since the export was made (its SHA-256 doesn't match)")
		default:
			v.info.Checked++
		}
	}
	for name := range listed {
		dest := viewerKeep(name)
		if _, ok := u.sums[dest]; dest != "" && !ok {
			v.info.Problems = append(v.info.Problems, name+" is missing from the export")
		}
	}
	sort.Strings(v.info.Problems)
}

func hasDayFile(d DayFile, ext string) bool {
	for _, f := range d.Files {
		if strings.HasSuffix(f, ext) || strings.HasSuffix(f, ext+".gz") {
			return true
		}
	}
	return false
}

func dayRange(days []DayFile) (first, last time.Time) {
	first, _ = time.ParseInLocation(dayFormat, days[0].Day, time.Local)
	last, _ = time.ParseInLocation(dayFormat, days[len(days)-1].Day, time.Local)
	return first, last.AddDate(0, 0, 1)
}

// setViewerZone shows times in the zone the logs were written in: by name
// when the export has one, otherwise the offset it had then.
func setViewerZone(name, abbr string, offset int) {
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			time.Local = loc
			return
		}
	}
	if abbr == "" {
		m := offset % 3600 / 60
		if m < 0 {
			m = -m
		}
		abbr = fmt.Sprintf("UTC%+03d%02d", offset/3600, m)
	}
	time.Local = time.FixedZone(abbr, offset)
}

// eachLine calls fn for each line of a day's log file (plain or .gz).
func eachLine(logDir, day, ext string, fn func(string) bool) {
	rc, err := openMaybeGz(filepath.Join(logDir, filePrefix+day+ext))
	if err != nil {
		return
	}
	defer rc.Close()
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if !fn(sc.Text()) {
			return
		}
	}
}

// lineTime reads a line's [YYYY-MM-DD HH:MM:SS +ZZZZ] time.
func lineTime(line string) (time.Time, bool) {
	if len(line) < 28 || line[0] != '[' || line[26] != ']' {
		return time.Time{}, false
	}
	t, err := time.Parse(tsFormat, line[1:26])
	return t, err == nil
}

// logOffset is the UTC offset in the newest day's log lines.
func logOffset(logDir string, days []DayFile) (int, string, bool) {
	var off int
	found := false
	for i := len(days) - 1; i >= 0 && !found; i-- {
		eachLine(logDir, days[i].Day, ".log", func(l string) bool {
			if t, ok := lineTime(l); ok {
				_, off = t.Zone()
				found = true
			}
			return !found
		})
	}
	return off, "", found
}

// latestStamp is the newest time in the logs.
func latestStamp(logDir string, days []DayFile) time.Time {
	var last time.Time
	day := days[len(days)-1].Day
	for _, ext := range []string{".log", ".details.log"} {
		eachLine(logDir, day, ext, func(l string) bool {
			if t, ok := lineTime(l); ok && t.After(last) {
				last = t
			}
			return true
		})
	}
	rc, err := openMaybeGz(filepath.Join(logDir, filePrefix+day+".jsonl"))
	if err == nil {
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var r Rec
			if json.Unmarshal(sc.Bytes(), &r) == nil {
				u := r.U
				if r.K == "m" {
					u += 60
				}
				if r.End > u {
					u = r.End
				}
				if t := time.Unix(u, 0); t.After(last) {
					last = t
				}
			}
		}
		rc.Close()
	}
	return last
}

// startedInfo is what a MONITOR STARTED line in the shared log says.
type startedInfo struct {
	version, edition string
	vals             map[string]string
}

func (s startedInfo) settings() map[string]string {
	if s.vals == nil {
		return map[string]string{}
	}
	return s.vals
}

// lastStartedLine reads the newest MONITOR STARTED line (docs/log-format.md):
//
//	MONITOR STARTED (DropTrace v1.0.0, app, log format 2; targets 8.8.8.8 (Google), 1.1.1.1 (Cloudflare); ping every 1s, timeout 2s; traceroute every 300s, 20 hops max; dropout after 2 missed in a row)
func lastStartedLine(logDir string, days []DayFile) startedInfo {
	for i := len(days) - 1; i >= 0; i-- {
		var line string
		eachLine(logDir, days[i].Day, ".log", func(l string) bool {
			if strings.Contains(l, "] MONITOR STARTED (DropTrace ") {
				line = l
			}
			return true
		})
		if line != "" {
			return parseStartedLine(line)
		}
	}
	return startedInfo{}
}

var (
	startedTargetRe = regexp.MustCompile(`^(\S+)(?: \((.*)\))?$`)
	startedPingRe   = regexp.MustCompile(`^ping every ([0-9.]+)s, timeout ([0-9.]+)s$`)
	startedTraceRe  = regexp.MustCompile(`^traceroute every ([0-9]+)s, ([0-9]+) hops max$`)
	startedDropRe   = regexp.MustCompile(`^dropout after ([0-9]+) missed in a row$`)
)

func parseStartedLine(line string) startedInfo {
	var s startedInfo
	_, rest, ok := strings.Cut(line, "MONITOR STARTED (")
	if !ok {
		return s
	}
	rest = strings.TrimSuffix(rest, ")")
	s.vals = map[string]string{}
	for i, part := range strings.Split(rest, "; ") {
		part = strings.TrimSpace(part)
		if i == 0 {
			f := strings.Split(strings.TrimPrefix(part, "DropTrace "), ", ")
			s.version = f[0]
			if len(f) > 1 {
				s.edition = f[1]
			}
			continue
		}
		switch {
		case strings.HasPrefix(part, "targets "):
			var v4, v6 []string
			for _, t := range splitTargets(strings.TrimPrefix(part, "targets ")) {
				m := startedTargetRe.FindStringSubmatch(t)
				if m == nil || strings.ContainsAny(m[1]+m[2], `",`) {
					continue
				}
				entry := strings.TrimSpace(m[1] + " " + m[2])
				if strings.Contains(m[1], ":") {
					v6 = append(v6, entry)
				} else {
					v4 = append(v4, entry)
				}
			}
			if len(v4) > 0 {
				s.vals["TARGETS"] = strings.Join(v4, ", ")
			}
			if len(v6) > 0 {
				s.vals["TARGETS6"] = strings.Join(v6, ", ")
			}
		case startedPingRe.MatchString(part):
			m := startedPingRe.FindStringSubmatch(part)
			s.vals["PING_EVERY"], s.vals["PING_TIMEOUT"] = m[1], m[2]
		case startedTraceRe.MatchString(part):
			m := startedTraceRe.FindStringSubmatch(part)
			s.vals["TRACE_EVERY"], s.vals["TRACE_MAX_HOPS"] = m[1], m[2]
		case startedDropRe.MatchString(part):
			m := startedDropRe.FindStringSubmatch(part)
			s.vals["EVENT_DROPOUT"] = "high | all targets | " + m[1] + " lost in a row"
		}
	}
	return s
}

// splitTargets splits "8.8.8.8 (Google), 1.1.1.1 (Cloud, flare)" on the
// commas outside brackets.
func splitTargets(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

// readSummaryText reads the host and service details from an evidence ZIP's
// summary.txt (exports.go summaryText).
func readSummaryText(p string) (host string, svc ServiceDetails) {
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimRight(l, "\r")
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Monitored by":
			host, _, _ = strings.Cut(v, " (droptrace ")
		case "Account holder":
			svc.Customer = v
		case "Provider":
			svc.ISP = v
		case "Service number":
			svc.ServiceID = v
		case "Connection":
			svc.Connection = v
		}
	}
	return
}

// cleanOldViewerTemps removes Viewer folders left by one that didn't close
// properly (a crash, a power cut), once they're a day old. Only plain folders
// with the Viewer's name are touched, never links.
func cleanOldViewerTemps() {
	tmp := os.TempDir()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), viewerTempPrefix) || e.Type()&fs.ModeType != fs.ModeDir {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
			os.RemoveAll(filepath.Join(tmp, e.Name()))
		}
	}
}
