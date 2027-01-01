// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// The updater (#148): `droptrace update --auto`, which a systemd timer or a
// scheduled task runs every hour as root or SYSTEM while UPDATE_AUTO is on
// (system.SyncAutoUpdate). The service can't install anything, and this
// takes nothing from it but hints: whether an incident is open or a speed
// test is running. What to install, and when, is update.PlanAuto's.
//
// Each wake does one thing: checks on an update that's just been installed,
// or installs one that's due, or waits. What it did goes in the system log
// through the service's requests folder, and the service raises the alert;
// when the service isn't running, this sends the alert itself.

// How long a service that has just been updated gets to be recording again,
// before and after it's started once more.
var autoSettle, autoSettleAgain = 2 * time.Minute, time.Minute

// autoLockWait is how long the updater waits for an installer that's running.
var autoLockWait = 15 * time.Minute

// autoMissesAlert is how many downloads in a row may fail before it's told.
const autoMissesAlert = 3

func cmdUpdateAuto(cfgPath string) int {
	if !updaterMayRun() {
		fmt.Fprintln(os.Stderr, about.Name+": update --auto is for its own timer to run, as root or SYSTEM (UPDATE_AUTO turns it on)")
		return 1
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if err != nil {
		platform.LogError("automatic updates: the settings have problems: " + err.Error())
		return 1
	}
	config.ApplyTimezone(cfg)
	// The updater that checks on an MSI starts while it's still finishing.
	unlock, ok, err := lockUpdates()
	for end := time.Now().Add(autoLockWait); !ok && err == nil && update.ReadAutoState().Pending != nil && time.Now().Before(end); {
		time.Sleep(3 * time.Second)
		unlock, ok, err = lockUpdates()
	}
	if !ok {
		if err != nil {
			platform.LogError("automatic updates: " + err.Error())
			return 1
		}
		fmt.Println("Another update is being installed now.")
		return 0
	}
	defer unlock()

	a := &autoUpdater{cfgPath: cfgPath, cfg: cfg, st: update.ReadAutoState()}
	if a.st.Pending != nil && !a.finish() {
		return 0
	}
	avail, why := update.AutoAvailable()
	if !avail || !cfg.AutoUpdate.On() {
		if why == "" {
			why = "Automatic updates are off."
		}
		fmt.Println(why)
		syncAutoUpdate()
		return 0
	}
	return a.wake(time.Now())
}

type autoUpdater struct {
	cfgPath string
	cfg     *config.Config
	st      *update.AutoState
}

func (a *autoUpdater) save() {
	if err := a.st.Save(); err != nil {
		platform.LogError("automatic updates: " + err.Error())
	}
}

// ask asks GitHub for newer releases, and keeps the answer.
func (a *autoUpdater) ask(now time.Time) (map[string]*update.ReleaseInfo, bool) {
	newer, infos, err := update.FetchNewer(a.st, about.Version)
	if err != nil {
		a.st.AskErr = err.Error()
		fmt.Println("The check for updates didn't work:", err)
		return nil, false
	}
	a.st.Releases, a.st.Asked, a.st.AskErr = newer, now.Unix(), ""
	return infos, true
}

func (a *autoUpdater) plan(now time.Time) update.AutoPlan {
	return update.PlanAuto(a.cfg.AutoUpdate, a.st, about.Version, update.Formats(), update.ThisPlatform(), now)
}

// wake is one wake of the updater, with nothing left over from the last.
func (a *autoUpdater) wake(now time.Time) int {
	defer a.save()
	a.st.Ready(a.cfg.AutoUpdate, about.Version, now)
	var infos map[string]*update.ReleaseInfo
	known := true
	if a.st.AskDue(now) {
		infos, known = a.ask(now)
	}
	p := a.plan(now)
	if p.Pick != nil && p.Now && infos == nil {
		// About to install: from what GitHub has now, not hours ago, so a
		// release that has been taken down isn't installed.
		if infos, known = a.ask(now); !known {
			return 0 // the next wake asks again
		}
		p = a.plan(now)
	}
	if h := p.Held; h != nil && h.Version != a.st.Held {
		reason := "format"
		if h.File == nil {
			reason = "release"
		}
		a.report(engine.UpdateHeld, h.Version, reason)
		a.st.Held = h.Version
	}
	if p.Pick == nil || !p.Now {
		a.st.Waiting = ""
		if known { // nothing to install at this time: the next is the next scheduled one
			a.st.Slot = a.cfg.AutoUpdate.When.Last(now).Unix()
		}
		fmt.Println(update.AutoText(a.cfg.AutoUpdate, a.st, about.Version, now))
		return 0
	}
	if why := a.waitFor(); why != "" {
		if text := engine.UpdateWaitReasons[why]; a.st.Waiting != text {
			a.st.Waiting = text
			a.report(engine.UpdateWaiting, p.Pick.Version, why)
		}
		fmt.Println(update.AutoText(a.cfg.AutoUpdate, a.st, about.Version, now))
		return 0
	}
	a.st.Waiting = ""
	return a.install(infos[p.Pick.Version], now)
}

// waitFor says what an update that's due has to wait for, as a key of
// engine.UpdateWaitReasons, or "". There's no limit: an update never cuts
// off an incident (Paul, 2027-01-01).
func (a *autoUpdater) waitFor() string {
	if platform.ServiceStateText() != "running" {
		// Stopped by someone: an update would start it. One that an automatic
		// update left not running may be just what the next release fixes.
		if l := a.st.Last; l == nil || (l.Failed != "installer" && l.Failed != "not-running") {
			return "not-running"
		}
		return ""
	}
	st, fresh := engine.ReadStatus(a.cfg.LogDir)
	if !fresh {
		return ""
	}
	switch {
	case st.Internet.Down || st.IPv6.Down || len(st.Incidents) > 0:
		return "incident"
	case st.SpeedRunning:
		return "speedtest"
	case st.BaseState == "measuring":
		return "baseline"
	}
	return ""
}

// install installs a release and sees that the service is recording on it.
func (a *autoUpdater) install(info *update.ReleaseInfo, now time.Time) int {
	slot := a.cfg.AutoUpdate.When.Last(now).Unix()
	if a.st.Misses == 0 {
		a.report(engine.UpdateStarted, info.Version, "")
	}
	a.st.Pending = &update.AutoResult{At: time.Now().Unix(), From: about.Version, Version: info.Version}
	a.save()
	fmt.Println("Installing DropTrace", info.Version)
	running, f := startAutoInstall(a.cfgPath, info)
	if f != nil && f.noted == 0 {
		// Nothing was changed. A download that failed is tried again at the
		// next wake; anything else would only fail the same way again.
		a.st.Pending = nil
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, f)
		if f.reason == "download" {
			a.st.Misses++
			if a.st.Misses != autoMissesAlert {
				return 1
			}
		} else {
			a.st.Misses, a.st.Slot = 0, slot
			a.st.Fail(info.Version, f.reason)
			a.st.Last = &update.AutoResult{At: time.Now().Unix(), From: about.Version, Version: info.Version, Failed: f.reason}
		}
		a.report(engine.UpdateFailed, info.Version, f.reason)
		return 1
	}
	a.st.Misses, a.st.Slot = 0, slot
	if running { // Windows: the MSI replaces this program, then runs the updater again
		return 0
	}
	if !a.finish() || a.st.Last.Failed != "" {
		return 1
	}
	return 0
}

// finish sees how an update that was being installed ended: the service has
// to be running, on the new version, and recording. If it isn't, it's started
// once more; after that it's told. False means it's too early to say.
func (a *autoUpdater) finish() bool {
	p := a.st.Pending
	at := time.Unix(p.At, 0)
	if autoInstalling(at) {
		return false
	}
	good := func(wait time.Duration) bool {
		for end := time.Now().Add(wait); ; time.Sleep(2 * time.Second) {
			if a.recordingOn(p.Version, at) {
				return true
			}
			if !time.Now().Before(end) {
				return false
			}
		}
	}
	// A new version that isn't in place at all won't be by waiting.
	inPlace := installedVersion() == p.Version
	ok := inPlace && good(autoSettle)
	if !ok && (inPlace || platform.ServiceStateText() != "running") {
		fmt.Println("The service isn't recording, so it's started once more.")
		if err := restartService(); err != nil {
			fmt.Println("Starting it failed:", err)
		}
		ok = inPlace && good(autoSettleAgain)
	}
	a.st.Pending = nil
	a.st.Last = &update.AutoResult{At: time.Now().Unix(), From: p.From, Version: p.Version}
	defer a.save()
	if ok {
		fmt.Println(updatedText(p.Version)) // the service has logged it, and raised the event
		return true
	}
	reason := "installer"
	if inPlace {
		reason = "not-running"
	}
	a.st.Last.Failed = reason
	a.st.Fail(p.Version, reason)
	fmt.Fprintf(os.Stderr, "%s: the automatic update to %s failed: %s\n", about.Name, p.Version, engine.UpdateFailReasons[reason])
	a.failed(p, reason, at)
	return true
}

// recordingOn says whether the service is running version, started since at,
// and writing its log.
func (a *autoUpdater) recordingOn(version string, at time.Time) bool {
	if platform.ServiceStateText() != "running" {
		return false
	}
	st, fresh := engine.ReadStatus(a.cfg.LogDir)
	if !fresh || st.Version != version || st.Started < at.Unix()-1 {
		return false
	}
	logs, _ := filepath.Glob(filepath.Join(a.cfg.LogDir, logstore.FilePrefix+"*"+logstore.RawExt))
	for _, l := range logs {
		if fi, err := os.Lstat(l); err == nil && fi.ModTime().Unix() >= st.Started {
			return true
		}
	}
	return false
}

// failed tells of an update that failed once its installer had started. The
// service that has started again on the old version since has told of it from
// the update's note; one that's running otherwise is told; and with none
// recording, the alert is sent from here and the note says so, for the
// service's next start to log.
func (a *autoUpdater) failed(p *update.AutoResult, reason string, at time.Time) {
	note := autoNote(a.cfgPath, p.Version)
	st, fresh := engine.ReadStatus(a.cfg.LogDir)
	switch {
	case fresh && platform.ServiceStateText() == "running" && st.Started >= at.Unix()-1 && st.Version != p.Version && note != 0:
	case fresh && platform.ServiceStateText() == "running" && reason != "not-running":
		noteUpdateStepFrom(engine.UpdateFromAuto, engine.UpdateFailed, p.Version, reason)
		config.MarkUpdateReported(a.cfgPath, note)
	default:
		config.MarkUpdateFailed(a.cfgPath, note, reason)
		a.alert(config.CondUpdateFailed, engine.UpdateFailedText(p.From, p.Version, reason))
	}
}

// autoNote is when the note of the automatic update to version was left
// beside cfgPath, or 0.
func autoNote(cfgPath, version string) int64 {
	notes, _ := config.ReadChangeNotes(cfgPath)
	for i := len(notes) - 1; i >= 0; i-- {
		if n := notes[i]; n.How == config.ChangeUpdate && n.From == config.UpdateFromAuto && n.To == version {
			return n.At
		}
	}
	return 0
}

// report puts a step in the system log, through the service, which raises
// its event. With no service to do it, a failure or a release held back is
// alerted from here.
func (a *autoUpdater) report(step, to, reason string) {
	if platform.ServiceStateText() == "running" {
		noteUpdateStepFrom(engine.UpdateFromAuto, step, to, reason)
		return
	}
	switch step {
	case engine.UpdateFailed:
		a.alert(config.CondUpdateFailed, engine.UpdateFailedText(about.Version, to, reason))
	case engine.UpdateHeld:
		a.alert(config.CondUpdateHeld, engine.UpdateHeldText(to, reason))
	}
}

func (a *autoUpdater) alert(cond, detail string) {
	analyser.SendNow(a.cfg, cond, detail, func(s string) { fmt.Println("Alert:", s) })
}

// Settings ------------------------------------------------------------------------

// syncAutoUpdate makes the updater's timer, or takes it away, as the settings
// say: while any profile the service can be switched to has UPDATE_AUTO on
// (the updater goes by the monitored one's). It says what changed.
func syncAutoUpdate() {
	if platform.UserMode() {
		return // a system install's timer isn't this copy's
	}
	avail, _ := update.AutoAvailable()
	cfgArg, on := "", false
	if svc := installedServiceConfig(); svc != "" {
		cfgArg, on = " --config "+svc, config.AutoUpdateOn(svc)
	} else {
		for _, p := range config.ListProfiles() {
			on = on || config.AutoUpdateOn(config.ProfileConfigPath(p))
		}
	}
	changed, err := system.SyncAutoUpdate(avail && on, cfgArg)
	switch {
	case err != nil:
		platform.LogWarn("automatic updates: " + err.Error())
	case changed && avail && on:
		platform.LogInfo("Automatic updates are on: DropTrace looks for a release every few hours")
	case changed:
		platform.LogInfo("Automatic updates are off: their timer was removed")
	}
}

// autoUpdateRefused says why changes may not turn automatic updates on here:
// nil when they don't, or may.
func autoUpdateRefused(changes map[string]string) error {
	v, ok := changes["UPDATE_AUTO"]
	if !ok || strings.EqualFold(strings.TrimSpace(v), config.AutoOff) {
		return nil
	}
	if avail, why := update.AutoAvailable(); !avail {
		return errors.New(why)
	}
	return nil
}
