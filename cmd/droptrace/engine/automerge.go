// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// The files behind switching profiles automatically (#118, autoswitch.go),
// all in the logs folder, which is the service's own, and the merges. Only
// the monitor merges, before it starts recording, so nothing else is writing
// and nothing runs as root on files the service can swap. Each merge can be
// cut off anywhere and is finished at the next start (logstore/merge.go).
//
//	.hold/hold.json, .hold/droptrace-*   results held while the network isn't known
//	.auto-profile.json                   what switching remembers between runs
//	.profile-merge.json                  "add this automatic profile to that one", for the next start

const (
	holdDirName   = ".hold"
	holdFileName  = "hold.json"
	autoStateName = ".auto-profile.json"
	mergeAskName  = ".profile-merge.json"
)

func holdDir() string { return filepath.Join(config.LogRoot(), holdDirName) }

// heldRun is hold.json: a hold, and what's needed to put its lines in any
// profile's logs.
type heldRun struct {
	Format   int       `json:"format"` // config.StateFormat
	From     string    `json:"from"`   // the profile being monitored when it began
	Since    time.Time `json:"since"`
	Why      string    `json:"why"`
	Line     string    `json:"line,omitempty"` // the raw line that began it (an adapter down)
	Head     string    `json:"head"`           // the run's DROPTRACE, START and SETTINGS lines
	Start    string    `json:"start"`
	Settings string    `json:"settings"`
	Started  time.Time `json:"started"`         // when the run began; zero when it began in the hold
	To       string    `json:"to,omitempty"`    // whose it is, once that's known
	Split    bool      `json:"split,omitempty"` // From's logs have the STOP line for it
}

// autoState is .auto-profile.json.
type autoState struct {
	Format   int              `json:"format"`              // config.StateFormat
	Active   string           `json:"active,omitempty"`    // the profile last monitored: another at the next start was picked by hand
	Used     map[string]int64 `json:"used,omitempty"`      // when each profile was last monitored (Unix)
	Picked   bool             `json:"picked,omitempty"`    // it was picked by hand: it stays while the network does
	PickMAC  string           `json:"pick_mac,omitempty"`  // the network it was picked on, once identified
	Prompt   string           `json:"prompt,omitempty"`    // the automatic profile being asked about
	PromptAt int64            `json:"prompt_at,omitempty"` // when it was made
	Suggest  string           `json:"suggest,omitempty"`   // a profile that has seen the same Wi-Fi name
	NoRouter bool             `json:"no_router,omitempty"` // it was made with no router identified
	Warn     string           `json:"warn,omitempty"`      // what a switch couldn't do (the firewall)
	Drop     []string         `json:"drop,omitempty"`      // automatic profiles merged away: their settings are left to delete
}

// mergeAsk is .profile-merge.json.
type mergeAsk struct {
	Format int    `json:"format"` // config.StateFormat
	From   string `json:"from"`   // an automatic profile
	To     string `json:"to"`
}

func readState(path string, v any) error {
	f, err := platform.OpenNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20)) // the service's own file, and root reads it too
	if err != nil {
		return err
	}
	var head struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return err
	}
	if err := config.StateFormatError(path, head.Format); err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func writeState(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil { // the first start
		return err
	}
	return platform.WriteNewThenReplace(path, append(b, '\n'), 0o640)
}

func loadAutoState() autoState {
	var st autoState
	if readState(filepath.Join(config.LogRoot(), autoStateName), &st) != nil {
		st = autoState{}
	}
	if st.Used == nil {
		st.Used = map[string]int64{}
	}
	return st
}

func (st autoState) save() error {
	st.Format = config.StateFormat
	return writeState(filepath.Join(config.LogRoot(), autoStateName), st)
}

func (h *heldRun) save() error {
	h.Format = config.StateFormat
	return writeState(filepath.Join(holdDir(), holdFileName), h)
}

func loadHold() *heldRun {
	var h heldRun
	if readState(filepath.Join(holdDir(), holdFileName), &h) != nil {
		return nil
	}
	if config.ValidProfileName(h.From) != nil || (h.To != "" && config.ValidProfileName(h.To) != nil) {
		return nil
	}
	return &h
}

// mergeBegun says whether a merge from dir was cut off part-way.
func mergeBegun(dir string) bool {
	return human.FileExists(filepath.Join(dir, logstore.MergeJournal))
}

// logDirAndZone is where a profile's logs go and the time zone they're in.
func logDirAndZone(profile string) (string, *time.Location) {
	dir, loc := config.ProfileLogDir(profile), time.Local
	if cfg, _, err := config.LoadConfig(config.ProfileConfigPath(profile)); err == nil && cfg != nil {
		dir = cfg.LogDir
		if l, err := time.LoadLocation(cfg.Timezone); err == nil && cfg.Timezone != "" {
			loc = l
		}
	}
	return dir, loc
}

func stamped(t time.Time, loc *time.Location, lines ...string) string {
	out := ""
	for _, l := range lines {
		if l != "" {
			out += "[" + t.In(loc).Format(human.TsFormat) + "] " + l + "\n"
		}
	}
	return out
}

// text is what goes around the held lines in profile to's logs. In From's own
// they carry on from the line before them. Anywhere else they're a run of
// their own: it starts when the hold did, with the settings it ran with.
func (h *heldRun) text(to string, loc *time.Location) logstore.MergeText {
	t := logstore.MergeText{Head: []string{h.Head, h.Settings}, Loc: loc}
	if !strings.EqualFold(h.From, to) && !h.Started.IsZero() {
		t.Start = stamped(h.Since, loc, h.Head, h.Start, h.Settings, h.Line)
	}
	return t
}

// split ends the run in From's logs where the hold began, when its lines go
// to another profile.
func (h *heldRun) split(to string) {
	if h.Split || strings.EqualFold(h.From, to) || config.FindProfile(config.ConfigRoot(), h.From) == "" {
		return
	}
	dir, loc := logDirAndZone(h.From)
	st := &logstore.Store{Dir: dir}
	defer st.Close()
	at := h.Since.In(loc)
	if !h.Started.IsZero() {
		st.Raw(at, logstore.StopLine(h.Since.Sub(h.Started)))
	}
	st.System(at, "NETWORK "+h.Why+": the results from here on are in the profile "+to)
	h.Split = true
	h.save()
}

// finishHold puts held results that are known to be to's in its logs, when
// the monitor isn't running yet. It returns what to say in the system log.
func finishHold(h *heldRun, to string) (string, error) {
	src := holdDir()
	dst, loc := logDirAndZone(to)
	since := h.Since.In(loc).Format("2006-01-02 15:04:05")
	if !strings.EqualFold(h.From, to) && !mergeBegun(src) {
		if err := logstore.CheckMerge(src, dst); err != nil {
			kept, kerr := setAside()
			if kerr != nil {
				return "", errors.Join(err, kerr)
			}
			return "", fmt.Errorf("the results held since %s couldn't be added to %s's logs, so they're kept apart in %s: %w", since, to, kept, err)
		}
	}
	h.To = to
	if err := h.save(); err != nil {
		return "", err
	}
	h.split(to)
	if _, err := logstore.MergeLogs(src, dst, h.text(to, loc)); err != nil {
		return "", err
	}
	if err := mergeSpeedTests(src, dst); err != nil {
		return "", err
	}
	if err := os.RemoveAll(src); err != nil {
		return "", err
	}
	if strings.EqualFold(h.From, to) {
		return fmt.Sprintf("NETWORK the results held since %s were added to %s's logs", since, to), nil
	}
	return fmt.Sprintf("NETWORK the results held since %s, while %s was monitored (%s), were added to %s's logs", since, h.From, h.Why, to), nil
}

// setAside moves the hold's folder out of the way, for results that can't be
// merged: nothing measured is thrown away.
func setAside() (string, error) {
	to := filepath.Join(config.LogRoot(), "held-"+time.Now().Format("20060102-150405"))
	return to, os.Rename(holdDir(), to)
}

func mergeSpeedTests(src, dst string) error {
	have := map[string]bool{}
	key := func(r *logstore.SpeedResult) string { b, _ := json.Marshal(r); return string(b) }
	for _, r := range analyser.LoadSpeedTests(dst) {
		have[key(r)] = true
	}
	for _, r := range analyser.LoadSpeedTests(src) {
		if !have[key(r)] {
			if err := analyser.AppendSpeedTest(dst, r); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(filepath.Join(src, config.SpeedFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// mergeDiagnostics adds src's Diagnostics entries and photos to dst's. Their
// numbers are in the raw log, so they're kept: an automatic profile starts
// counting where every other profile's stop (nextDiagID).
func mergeDiagnostics(src, dst string) error {
	from, err := analyser.ReadDiagnostics(src)
	if err != nil || len(from.Entries) == 0 {
		return err
	}
	to, err := analyser.ReadDiagnostics(dst)
	if err != nil {
		return err
	}
	have := map[int]analyser.DiagEntry{}
	for _, e := range to.Entries {
		have[e.ID] = e
	}
	for _, e := range from.Entries {
		if old, taken := have[e.ID]; taken {
			if old.Added == e.Added && old.When == e.When {
				continue // a merge that was cut off had added it
			}
			e.ID = max(to.Next, from.Next)
		}
		for _, p := range e.Photos {
			b, err := analyser.ReadDiagPhoto(src, p.SHA256)
			if err != nil {
				continue // it was already missing or damaged
			}
			if _, err := analyser.SaveDiagPhoto(dst, b); err != nil {
				return err
			}
		}
		to.Entries = append(to.Entries, e)
		to.Next = max(to.Next, e.ID+1)
	}
	to.Next = max(to.Next, from.Next)
	return analyser.SaveDiagnostics(dst, to)
}

// nextDiagID is the first Diagnostics number no profile has used.
func nextDiagID() int {
	next := 1
	for _, p := range config.ListProfiles() {
		dir, _ := logDirAndZone(p)
		if f, err := analyser.ReadDiagnostics(dir); err == nil {
			next = max(next, f.Next)
		}
	}
	return next
}

// mergeNetworks adds src's networks to dst's.
func mergeNetworks(src, dst string) error {
	nets := LoadNetworks(dst)
	n := len(nets)
	for _, k := range LoadNetworks(src) {
		if !hasNetwork(nets, k.MAC) {
			nets = append(nets, k)
		}
	}
	if len(nets) == n {
		return nil
	}
	return saveNetworks(dst, nets)
}

// AskMerge asks for the automatic profile being monitored to be added to
// another one, at the monitor's next start: its logs, speed tests,
// Diagnostics entries and networks. It says why it can't be. The caller then
// makes into the active profile, which restarts the monitor, or takes the
// request back (CancelMerge).
func AskMerge(into string) (from, to string, err error) {
	from = config.ActiveProfile()
	to = config.FindProfile(config.ConfigRoot(), into)
	st := loadAutoState()
	switch {
	case to == "":
		return "", "", fmt.Errorf("there's no profile called %s", into)
	case !config.AutoSwitch():
		return "", "", errors.New("switching automatically is off")
	case st.Prompt != from || !config.IsAutomatic(from):
		return "", "", fmt.Errorf("only an automatic profile can be added to another one, and only until the computer leaves its network or it's named: %s isn't one", from)
	case to == from:
		return "", "", fmt.Errorf("%s can't be added to itself", from)
	}
	src, _ := logDirAndZone(from)
	dst, _ := logDirAndZone(to)
	if err := logstore.CheckMerge(src, dst); err != nil {
		return "", "", fmt.Errorf("%s can't be added to %s: %w", from, to, err)
	}
	nets := LoadNetworks(dst)
	n := len(nets)
	for _, k := range LoadNetworks(src) {
		if !hasNetwork(nets, k.MAC) {
			n++
		}
	}
	if n > config.MaxNetworks {
		return "", "", errNetworksFull(to)
	}
	return from, to, writeState(filepath.Join(config.LogRoot(), mergeAskName), mergeAsk{Format: config.StateFormat, From: from, To: to})
}

// MergeInto adds the automatic profile being monitored to another one, by
// someone who may switch profiles: it asks for the merge and switches, which
// restarts the service (restarted says so) and that does it.
func MergeInto(into string) (from, to string, restarted bool, err error) {
	if from, to, err = AskMerge(into); err != nil {
		return "", "", false, err
	}
	if _, restarted, err = system.ProfileUse(to); err != nil {
		CancelMerge()
	}
	return from, to, restarted, err
}

// CancelMerge takes AskMerge back.
func CancelMerge() { os.Remove(filepath.Join(config.LogRoot(), mergeAskName)) }

// finishMerge does what AskMerge asked for: From's logs go on the end of To's.
func finishMerge(a mergeAsk) (string, error) {
	src, _ := logDirAndZone(a.From)
	dst, loc := logDirAndZone(a.To)
	if !platform.DirExists(src) {
		return "", nil
	}
	first := logstore.FirstRaw(src)
	if !mergeBegun(src) {
		if err := logstore.CheckMerge(src, dst); err != nil {
			return "", fmt.Errorf("%s wasn't added to %s, and stays a profile of its own: %w", a.From, a.To, err)
		}
	}
	if _, err := logstore.MergeLogs(src, dst, logstore.MergeText{Loc: loc}); err != nil {
		return "", err
	}
	for _, f := range []func(src, dst string) error{mergeSpeedTests, mergeDiagnostics, mergeNetworks} {
		if err := f(src, dst); err != nil {
			return "", err
		}
	}
	// What's left is about the profile itself: its baseline, its status.
	if err := os.RemoveAll(src); err != nil {
		return "", err
	}
	when := ""
	if !first.IsZero() {
		when = " (from " + first.In(loc).Format("2006-01-02 15:04:05") + " on)"
	}
	return fmt.Sprintf("NETWORK the profile %s was added to %s: its logs%s, speed tests, Diagnostics entries and networks", a.From, a.To, when), nil
}
