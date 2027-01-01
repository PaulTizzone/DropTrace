// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Speed tests on request (#36). The desktop app doesn't run the test or ask
// for an administrator: it drops a request file in the requests folder
// (config.RequestsDir), and the service runs the test and records the result
// itself. Only the service's own measurements go into the evidence; the app
// never hands it a result.
//
// A request says only which test (quick, full or stop) and the provider by
// name: never a server address, which comes from the program and the config
// alone (Cloudflare's is built in; LibreSpeed's is SPEEDTEST_SERVER, #39). Anyone who may read the logs may ask (the folder's permissions,
// system/requests_*.go). One test runs at a time; another soon after the last
// isn't refused (the app warns first, SpeedSoon).
//
// The service reads a request without following links and reads only its
// first few bytes, then deletes it. Its progress goes in the speed test's
// status file (config.SpeedStatus) in the log folder, beside the live status,
// which the app reads.

// SpeedSoon is how soon after the last test the app warns before another.
const SpeedSoon = 5 * time.Minute

// SpeedTestRunner runs a test (the preview build's stands in).
var SpeedTestRunner = RunSpeedTest

// SpeedProviders are the providers a request may name, by the name it uses.
var SpeedProviders = map[string]string{"cloudflare": "Cloudflare", "librespeed": "LibreSpeed", "ookla": "Ookla"}

const (
	requestMaxAge  = time.Minute // older requests are deleted unread: the service wasn't running
	requestMaxRead = 256         // bytes read from a request
	speedStale     = 15 * time.Second
)

var requestName = regexp.MustCompile(`^[0-9a-f]{32}\.json$`)

// SpeedRequest is what a request file says: a speed test, or for the system
// log an update check's result (#48) or a step of an update.
type SpeedRequest struct {
	ID       string `json:"-"`              // from the file's name
	Test     string `json:"test,omitempty"` // quick, full or stop
	Provider string `json:"provider,omitempty"`

	Update *UpdateCheck `json:"update,omitempty"`      // the desktop app or `update` checked for updates
	Step   *UpdateStep  `json:"update_step,omitempty"` // an update started, was cancelled or failed

	Diagnostics *DiagRequest `json:"diagnostics,omitempty"` // a change to the Diagnostics entries (#100)
}

// UpdateCheck is an update check's result, as the desktop app or `droptrace
// update` reports it. Only these fixed values are taken, and the service
// words the line itself, so a request can't put text of its own in the
// system log.
type UpdateCheck struct {
	Asked  bool   `json:"asked"`            // someone asked; otherwise the daily check
	Result string `json:"result"`           // current, available or failed
	Latest string `json:"latest,omitempty"` // the newest release's version (current, available)
	From   string `json:"from,omitempty"`   // UpdateFromApp (or empty) or UpdateFromCommand
	// Security, for a newer release: SecurityYes, SecurityUnknown, or empty
	// for an ordinary one.
	Security string `json:"security,omitempty"`
}

// What an UpdateCheck says of security fixes.
const (
	SecurityYes     = "yes"     // the release fixes a security issue for this install
	SecurityUnknown = "unknown" // its release.json is missing or failed its check
)

// UpdateStep is a step of an update, as whatever runs it reports it: the
// desktop app's Install update, `droptrace update`, or automatic updates
// (#148), whose word is taken only from a request an administrator's or
// root's process made (readRequest), since it raises alerts. Like UpdateCheck, only
// fixed values are taken and the service words the line. What an update
// ended in is told at the next start instead, from the change notes the
// elevated update leaves (changes.go), since the service is replaced.
type UpdateStep struct {
	Step   string `json:"step"`             // UpdateStarted, UpdateCancelled or UpdateFailed; from UpdateFromAuto, UpdateWaiting or UpdateHeld too
	From   string `json:"from"`             // UpdateFromApp, UpdateFromCommand or UpdateFromAuto
	To     string `json:"to"`               // the version being installed
	Reason string `json:"reason,omitempty"` // UpdateFailed, UpdateWaiting and UpdateHeld: a key of updateReasons
}

// What an UpdateStep says.
const (
	UpdateStarted   = "started"
	UpdateCancelled = "cancelled" // the administrator prompt (UAC, pkexec) was cancelled
	UpdateFailed    = "failed"
	UpdateWaiting   = "waiting" // an automatic update is due, but not now
	UpdateHeld      = "held"    // an automatic update won't be installed by itself

	UpdateFromApp     = config.UpdateFromApp     // the desktop app's Install update
	UpdateFromCommand = config.UpdateFromCommand // `droptrace update`
	UpdateFromAuto    = config.UpdateFromAuto    // automatic updates
	// UpdateFromService is the service's own check (#81, #147): logged by the
	// service itself, never taken from a request.
	UpdateFromService = "service"
)

// UpdateFailReasons words each reason an update can fail for, in the system
// log. A failure after the installer has started is told at the next start
// instead (changes.go).
var UpdateFailReasons = map[string]string{
	"download":        "the download failed; nothing was changed",
	"check":           "the download didn't pass its check against the release's signed SHA256SUMS; nothing was changed",
	"missing":         "the release has no files for this computer; nothing was changed",
	"publisher":       "the download isn't signed by DropTrace's publisher; nothing was changed",
	"wont-run":        "the downloaded program won't run on this computer; nothing was changed",
	"admin":           "the administrator prompt couldn't be shown; nothing was changed",
	"installer-start": "the installer didn't start; nothing was changed",
	"installer":       "the installer stopped before it finished",
	"other":           "it stopped before installing (the message where it was run says why); nothing was changed",
	"not-running":     "the new version was installed, but the service wasn't running after it",
}

// UpdateWaitReasons words what an automatic update that's due waits for.
var UpdateWaitReasons = map[string]string{
	"incident":    "an incident is open",
	"speedtest":   "a speed test is running",
	"baseline":    "the connection is being measured for its baseline",
	"not-running": "the monitor isn't running",
}

// UpdateHeldReasons words why an automatic update is held back.
var UpdateHeldReasons = map[string]string{
	"format":  "it changes a file format with no upgrade from this version's",
	"release": "its release.json is missing or failed its check",
}

// updateHeldAdvice is what to do about one: never to install a release that
// can't be checked.
var updateHeldAdvice = map[string]string{
	"format":  ". Read its release notes, then install it by hand",
	"release": ", so it can't be told from a false one. Wait for it to be put right, or for the next release",
}

// updateReasons are the reasons each step may give: none for the others.
var updateReasons = map[string]map[string]string{UpdateFailed: UpdateFailReasons, UpdateWaiting: UpdateWaitReasons, UpdateHeld: UpdateHeldReasons}

var versionLike = regexp.MustCompile(`^v\d{1,4}\.\d{1,4}\.\d{1,4}(-[0-9A-Za-z.]{1,24})?$`)

// ParseSpeedRequest reads a request. Anything but the test and a provider, or
// an update check's fixed fields, is ignored; a request that asks for
// anything else is refused.
func ParseSpeedRequest(b []byte) (SpeedRequest, error) {
	var r SpeedRequest
	if err := json.Unmarshal(b, &r); err != nil {
		return r, errors.New("the request can't be read")
	}
	if r.Diagnostics != nil {
		d, err := parseDiagRequest(b) // strictly: nothing else in it
		r.Diagnostics = d
		return r, err
	}
	if len(b) > requestMaxRead {
		return r, errors.New("the request is too long")
	}
	if r.Step != nil {
		u := r.Step
		switch {
		case r.Test != "" || r.Provider != "" || r.Update != nil:
			return r, errors.New("the request mixes an update step with something else")
		case u.Step != UpdateStarted && u.Step != UpdateCancelled && u.Step != UpdateFailed &&
			(u.From != UpdateFromAuto || (u.Step != UpdateWaiting && u.Step != UpdateHeld)):
			return r, errors.New("the request's update step is unknown")
		case u.From != UpdateFromApp && u.From != UpdateFromCommand && u.From != UpdateFromAuto:
			return r, errors.New("the request's update step says nothing of where it ran")
		case !versionLike.MatchString(u.To):
			return r, errors.New("the request's update step names no version")
		case (updateReasons[u.Step] != nil || u.Reason != "") && updateReasons[u.Step][u.Reason] == "":
			return r, errors.New("the request's update step has an unknown reason")
		}
		return r, nil
	}
	if r.Update != nil {
		u := r.Update
		switch {
		case r.Test != "" || r.Provider != "":
			return r, errors.New("the request mixes a speed test and an update check")
		case u.From != "" && u.From != UpdateFromApp && u.From != UpdateFromCommand:
			return r, errors.New("the request's update check says nothing of where it ran")
		case u.Result != "current" && u.Result != "available" && u.Result != "failed":
			return r, errors.New("the request's update check has an unknown result")
		case u.Result == "failed" && u.Latest != "":
			return r, errors.New("a failed update check names no version")
		case u.Security != "" && (u.Result != "available" || (u.Security != SecurityYes && u.Security != SecurityUnknown)):
			return r, errors.New("the request's update check says something unknown about security")
		case u.Result != "failed" && !versionLike.MatchString(u.Latest):
			return r, errors.New("the request's update check names no version")
		}
		return r, nil
	}
	r.Test = strings.ToLower(strings.TrimSpace(r.Test))
	r.Provider = strings.ToLower(strings.TrimSpace(r.Provider)) // empty: SPEEDTEST_PROVIDER
	if r.Test != "quick" && r.Test != "full" && r.Test != "stop" {
		return r, errors.New("the request asks for an unknown test")
	}
	if r.Provider != "" && SpeedProviders[r.Provider] == "" {
		return r, errors.New("the request names an unknown speed test provider")
	}
	return r, nil
}

// RequestSpeedTest is the app's side: a new request file in dir. It returns
// the request's ID, which the status file names once the service takes it.
func RequestSpeedTest(dir, test, provider string) (string, error) {
	return writeRequest(dir, SpeedRequest{Test: test, Provider: provider})
}

// ReportUpdateCheck is the app's side of an update check's result.
func ReportUpdateCheck(dir string, u UpdateCheck) error {
	_, err := writeRequest(dir, SpeedRequest{Update: &u})
	return err
}

// ReportUpdateStep is the updater's side of an update's step.
func ReportUpdateStep(dir string, u UpdateStep) error {
	_, err := writeRequest(dir, SpeedRequest{Step: &u})
	return err
}

// UpdateLog takes the update checks and steps from requests: the monitor.
type UpdateLog interface {
	UpdateChecked(t time.Time, u UpdateCheck)
	UpdateStepped(t time.Time, u UpdateStep)
}

func writeRequest(dir string, req SpeedRequest) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b[:])
	body, _ := json.Marshal(req)
	path := filepath.Join(dir, id+".json")
	// The service's user reads it (on Linux, as "others", whatever this
	// person's umask): the folder can't be listed, and the name can't be guessed.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	f.Chmod(0o644)
	_, err = f.Write(body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return id, nil
}

// SpeedStatus is the speed test's status file.
type SpeedStatus struct {
	ID        string                `json:"id,omitempty"` // the request it's for
	State     string                `json:"state"`        // idle, running, done, failed, stopped
	Test      string                `json:"test,omitempty"`
	Scheduled string                `json:"scheduled,omitempty"` // the time it was scheduled for, when nobody asked for it
	Phase     string                `json:"phase,omitempty"`
	Mbps      float64               `json:"mbps,omitempty"`
	Frac      float64               `json:"frac"`
	Error     string                `json:"error,omitempty"`
	Result    *logstore.SpeedResult `json:"result,omitempty"`
	Saved     bool                  `json:"saved,omitempty"` // the result is in the logs
	Start     int64                 `json:"start,omitempty"`
	End       int64                 `json:"end,omitempty"`
	Now       int64                 `json:"now"` // when the service wrote it
}

// SpeedTests runs the tests people ask for, one at a time, for the service
// (WatchSpeedRequests) or the desktop app running the monitor itself, and
// the scheduled ones (speedschedule.go).
type SpeedTests struct {
	mu     sync.Mutex
	st     SpeedStatus
	cancel context.CancelFunc
	done   chan struct{}
	cfg    *config.Config
	record func(r *logstore.SpeedResult) error
}

// NewSpeedTests runs tests with cfg's interface and speed test settings, and
// record keeps each result.
func NewSpeedTests(cfg *config.Config, record func(r *logstore.SpeedResult) error) *SpeedTests {
	return &SpeedTests{cfg: cfg, record: record, st: SpeedStatus{State: "idle"}}
}

// Status is the test running now, or the last one.
func (s *SpeedTests) Status() SpeedStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st
	st.Now = time.Now().Unix()
	return st
}

// Start begins a test, unless one is running (false). An empty provider is
// SPEEDTEST_PROVIDER's.
func (s *SpeedTests) Start(id, test, provider string) bool {
	return s.start(id, test, provider, "", nil)
}

// start is Start, for a scheduled test too: the time it was scheduled for,
// and what to call when it ends, before Stop returns.
func (s *SpeedTests) start(id, test, provider, scheduled string, ended func(error)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.State == "running" {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.cancel, s.done = cancel, done
	s.st = SpeedStatus{ID: id, State: "running", Test: test, Scheduled: scheduled, Start: time.Now().Unix()}
	go func() {
		defer close(done)
		defer cancel()
		opts, err := SpeedOptionsFor(s.cfg, test == "quick", provider)
		var r *logstore.SpeedResult
		if err == nil {
			r, err = SpeedTestRunner(ctx, opts, func(p SpeedProgress) {
				s.mu.Lock()
				if s.st.ID == id && s.st.State == "running" {
					s.st.Phase, s.st.Mbps, s.st.Frac = p.Phase, p.Mbps, p.Frac
				}
				s.mu.Unlock()
			})
		}
		var saveErr error
		if err == nil {
			if r.Provider == "" {
				r.Provider = SpeedProviderName(opts.Provider)
			}
			r.Scheduled = scheduled
			saveErr = s.record(r)
		}
		if ended != nil {
			ended(err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.st.End = time.Now().Unix()
		switch {
		case errors.Is(err, context.Canceled):
			s.st.State = "stopped"
		case err != nil:
			s.st.State, s.st.Error = "failed", err.Error()
		default:
			s.st.State, s.st.Result, s.st.Frac, s.st.Saved = "done", r, 1, saveErr == nil
			if saveErr != nil {
				s.st.Error = "it wasn't saved to the logs: " + saveErr.Error()
			}
		}
	}()
	return true
}

// Stop ends the running test, if there is one, and waits for it.
func (s *SpeedTests) Stop() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// RecordSpeedTest writes a result into the logs through st: a SPEEDTEST line
// in the raw log (the analyser makes the report's record from it), an info
// line in the events log, and speedtests.json.
func RecordSpeedTest(st *logstore.Store, logDir string, r *logstore.SpeedResult) error {
	t := time.Unix(r.At, 0)
	st.Raw(t, logstore.SpeedTestLine(r))
	st.Events(t, "EVENT info Speed test: "+r.Summary())
	return analyser.AppendSpeedTest(logDir, r)
}

// WatchSpeedRequests is the service's side: it takes requests from dir and
// keeps the status file in logDir up to date, until ctx ends. Update checks
// and steps go to updates (the monitor), when there is one, and so do
// Diagnostics changes (when it's a Diagnoser).
func WatchSpeedRequests(ctx context.Context, s *SpeedTests, dir, logDir string, updates UpdateLog) {
	path := filepath.Join(logDir, config.SpeedStatus)
	var last SpeedStatus
	write := func() {
		st := s.Status()
		same := st
		same.Now = last.Now
		// Unchanged isn't written again, except now and then while a test
		// runs, to show it's still going (ReadSpeedStatus).
		if same == last && (st.State != "running" || st.Now-last.Now < 5) {
			return
		}
		if b, err := json.Marshal(st); err == nil && platform.WriteNewThenReplace(path, b, 0o640) == nil {
			last = st
		}
	}
	write()
	diag, _ := updates.(Diagnoser)
	answers := &diagAnswers{path: filepath.Join(logDir, config.DiagStatus)}
	seen := map[string]bool{} // requests that couldn't be deleted: not read again
	tk := time.NewTicker(500 * time.Millisecond)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			s.Stop()
			write()
			return
		case <-tk.C:
		}
		for _, req := range takeRequests(dir, time.Now(), seen) {
			if req.Diagnostics != nil {
				takeDiagRequest(diag, answers, req)
				continue
			}
			if req.Update != nil || req.Step != nil {
				switch {
				case updates == nil:
				case req.Update != nil:
					updates.UpdateChecked(time.Now(), *req.Update)
				default:
					updates.UpdateStepped(time.Now(), *req.Step)
				}
				continue
			}
			if req.Test == "stop" {
				s.Stop()
			} else {
				s.Start(req.ID, req.Test, req.Provider) // ignored while one runs
			}
		}
		write()
	}
}

// takeRequests reads and deletes the requests in dir. One that can't be
// read is deleted unread. Only one with a photo is read each time (#106):
// the others wait for the next, so a few hundred MB of them are never read
// at once.
func takeRequests(dir string, now time.Time, seen map[string]bool) []SpeedRequest {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	// Oldest first, so an update that fails at once is logged after it
	// started.
	made := func(e os.DirEntry) int64 {
		if fi, err := e.Info(); err == nil {
			return fi.ModTime().UnixNano()
		}
		return 0
	}
	sort.SliceStable(entries, func(i, j int) bool { return made(entries[i]) < made(entries[j]) })
	var out []SpeedRequest
	here := map[string]bool{}
	large := false
	for _, e := range entries {
		name := e.Name()
		here[name] = true
		if seen[name] {
			continue
		}
		path := filepath.Join(dir, name)
		req, ok, big := readRequest(path, name, now, !large)
		if big && large {
			continue // the next time
		}
		large = large || big
		if os.Remove(path) != nil {
			seen[name] = true
		}
		if ok {
			out = append(out, req)
		}
	}
	for name := range seen {
		if !here[name] {
			delete(seen, name)
		}
	}
	return out
}

// readRequest reads a request file. big says it's longer than a request
// without a photo: it's read only when large is true.
func readRequest(path, name string, now time.Time, large bool) (req SpeedRequest, ok, big bool) {
	if !requestName.MatchString(name) {
		return SpeedRequest{}, false, false
	}
	f, err := platform.OpenNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return SpeedRequest{}, false, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return SpeedRequest{}, false, false
	}
	if age := now.Sub(fi.ModTime()); age > requestMaxAge || age < -time.Minute {
		return SpeedRequest{}, false, false
	}
	limit := int64(diagRequestMax)
	if fi.Size() > limit {
		if !large {
			return SpeedRequest{}, false, true
		}
		big, limit = true, diagPhotoRequestMax
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return SpeedRequest{}, false, big
	}
	req, err = ParseSpeedRequest(b)
	if err == nil && len(b) > diagRequestMax && (req.Diagnostics == nil || len(req.Diagnostics.Photo) == 0) {
		err = errors.New("the request is too long") // only a photo makes one this long
	}
	if err == nil && req.Step != nil && req.Step.From == UpdateFromAuto && !platform.MadeByAdmin(f) {
		err = errors.New("only the updater says what automatic updates did") // it raises alerts
	}
	req.ID = strings.TrimSuffix(name, ".json")
	return req, err == nil, big
}

// ReadSpeedStatus reads the service's status file. A test it says is running
// that hasn't been heard of for a while ended with the service.
func ReadSpeedStatus(logDir string) (*SpeedStatus, error) {
	b, err := os.ReadFile(filepath.Join(logDir, config.SpeedStatus))
	if err != nil {
		return nil, err
	}
	var st SpeedStatus
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	if st.State == "running" && time.Since(time.Unix(st.Now, 0)) > speedStale {
		st.State, st.Error = "failed", "the monitor stopped during the test"
	}
	return &st, nil
}
