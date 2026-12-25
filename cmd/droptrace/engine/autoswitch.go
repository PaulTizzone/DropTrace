// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// Switching profiles automatically when the network changes (#118,
// dev-docs/design/config.md), while it's turned on (config.AutoSwitch).
//
// When the network may have changed (an adapter or Wi-Fi went down, the
// computer woke, the router or the Wi-Fi's name changed), results are held in
// a folder of their own. Recording, the live status and the alerts carry on.
// The hold ends when the router's MAC address is read, which alone decides
// whose the results are, as in the wrong-network check (network.go):
//
//   - the monitored profile knows it: they go on the end of its logs, and
//     nothing was interrupted;
//   - another profile knows it: that one is monitored from now on, and they
//     go in its logs;
//   - none does: an automatic profile is made, and they go in it. The front
//     ends ask what to do with it: name it, or add it to another profile.
//
// With no router to identify (a VPN, PPP, a dead router) for noRouterAfter
// while connected, they go in an automatic profile too.
//
// Switching needs an administrator's rights, which the service doesn't have:
// the settings helper does it (system.SubmitWebSave) and restarts the
// service, whose next start finishes the merge (PrepareAuto).

const (
	autoEvery     = 5 * time.Second
	noRouterAfter = 10 * time.Minute // connected this long with no router identified
	longGone      = 2 * time.Minute  // not running this long: the network may have changed
	switchTries   = 3                // failed switches before it's left alone until the next change
	switchWait    = 2 * time.Minute  // between them, and for the restart to come
)

// What Monitor.Auto asks for (AutoSwitch.Do).
const (
	AutoUse  = "use"  // monitor an existing profile
	AutoNew  = "new"  // make an automatic profile from the monitored one, and monitor it
	AutoDrop = "drop" // delete an automatic profile's settings: its logs were merged away
)

// AutoSwitch is the automatic switching of a running monitor. The monitor's
// lock (Mu) guards it.
type AutoSwitch struct {
	// Do switches profiles, as whoever may: the settings helper, or this
	// process itself in user mode. The monitor is restarted soon after it
	// returns. warn is what couldn't be done with it (the firewall).
	Do func(action, name string) (warn string, err error)
	// Says is what PrepareAuto did, for the system log.
	Says []string

	avail   bool // it can be done here (AutoSwitchAvailable)
	st      autoState
	hold    *heldRun
	pending string // why a hold begins once the network is back after a pause

	mac       string    // the network it's settled on
	connected time.Time // connected with no router identified since then
	heard     time.Time // when anything last answered a ping
	busy      time.Time // a switch was asked for then, and hasn't happened yet
	failed    int
	retry     time.Time
	stuck     bool // the switch can't be made: warn as with it off
}

// AutoLive is switching automatically, for the dashboard.
type AutoLive struct {
	Hold     int64  `json:"hold,omitempty"`      // results have been held since then
	HoldWhy  string `json:"hold_why,omitempty"`  // why
	Prompt   string `json:"prompt,omitempty"`    // the automatic profile to ask about: the monitored one
	PromptAt int64  `json:"prompt_at,omitempty"` // when it was made
	Suggest  string `json:"suggest,omitempty"`   // a profile that has seen the same Wi-Fi name
	NoRouter bool   `json:"no_router,omitempty"` // it was made with no router identified
	Warn     string `json:"warn,omitempty"`      // what a switch couldn't do
}

// Tests swap these.
var (
	defaultGateway = netprobe.DefaultGateway
	freshRouterMAC = netprobe.FreshRouterMAC
	autoAvailable  = system.AutoSwitchAvailable
)

// PrepareAuto gets switching ready before the monitor starts on cfg's
// profile: merges and holds the last run left are finished, or the hold is
// carried on. It's nil where profiles aren't switched: --config, Docker, or
// `run` in a terminal beside the service.
func PrepareAuto(cfg *config.Config) *AutoSwitch {
	if cfg.Profile == "" || platform.Docker() || !(about.Service || platform.UserMode()) {
		return nil
	}
	a := &AutoSwitch{st: loadAutoState()}
	a.avail, _ = autoAvailable()
	say := func(s string, err error) {
		if err != nil {
			s = "WARNING " + err.Error()
			platform.LogWarn(err.Error())
		}
		if s != "" {
			a.Says = append(a.Says, s)
		}
	}
	own, on := cfg.Profile, a.on()
	exists := func(p string) bool { return p != "" && config.FindProfile(config.ConfigRoot(), p) == p }

	// An automatic profile to add to another one.
	h := loadHold()
	merged := ""
	var ask mergeAsk
	if readState(filepath.Join(config.LogRoot(), mergeAskName), &ask) == nil && exists(ask.From) && exists(ask.To) && ask.From != ask.To && config.IsAutomatic(ask.From) {
		src, _ := logDirAndZone(ask.From)
		if ask.To == own || (mergeBegun(src) && ask.From != own) {
			s, err := finishMerge(ask)
			say(s, err)
			if err == nil {
				merged = ask.From
				a.st.Drop = append(a.st.Drop, ask.From)
				if h != nil && h.From == ask.From {
					h.From = ask.To
				}
			}
		}
	}
	CancelMerge()

	// Another profile than last time, that switching didn't choose, was
	// picked by hand. (One that's gone was renamed.)
	if on && exists(a.st.Active) && a.st.Active != own && merged == "" {
		a.st.Picked, a.st.PickMAC = true, ""
	}
	if a.st.Active != own {
		a.st.Warn = ""
	}
	if a.st.Prompt != own || !config.IsAutomatic(own) {
		a.st.Prompt, a.st.Suggest, a.st.NoRouter = "", "", false
	}

	if h != nil {
		switch {
		case exists(h.To) && (h.To == own || mergeBegun(holdDir())):
			say(finishHold(h, h.To))
		case on:
			h.To = "" // the switch didn't happen, or someone picked another: carry on holding
			a.hold = h
		default:
			to := own
			if exists(h.From) {
				to = h.From
			}
			say(finishHold(h, to))
		}
	} else if on && merged == "" {
		// Not running for a while (the computer was off): it may have moved.
		if st, _ := ReadStatus(cfg.LogDir); st != nil && a.st.Active == own && time.Since(time.Unix(st.Now, 0)) > longGone {
			a.hold = &heldRun{From: own, Why: "the monitor wasn't running for a while"}
		}
	}
	if a.st.Prompt == own {
		// Its Diagnostics entries get numbers no other profile has.
		if _, err := os.Stat(analyser.DiagnosticsPath(cfg.LogDir)); os.IsNotExist(err) && os.MkdirAll(cfg.LogDir, 0o750) == nil {
			analyser.SaveDiagnostics(cfg.LogDir, &analyser.DiagFile{Next: nextDiagID()})
		}
	}
	a.st.Active = own
	a.st.Used[own] = time.Now().Unix()
	for p := range a.st.Used {
		if !exists(p) {
			delete(a.st.Used, p)
		}
	}
	if on || len(a.st.Drop) > 0 {
		say("", a.st.save())
	}
	return a
}

func (a *AutoSwitch) on() bool { return a != nil && a.avail && config.AutoSwitch() }

// startAuto sets the monitor up with what PrepareAuto left, before it writes
// anything.
func (m *Monitor) startAuto(t time.Time) {
	a := m.Auto
	if a == nil || a.hold == nil {
		return
	}
	h := a.hold
	if h.Since.IsZero() { // it begins with this run
		a.hold = nil
		m.openHold(t, h.Why, "", time.Time{}, "")
		return
	}
	m.Store.StartHold(holdDir(), h.Since)
	if m.Live != nil {
		m.Live.Hold(holdDir())
	}
}

// logAuto writes what PrepareAuto did in the system log.
func (m *Monitor) logAuto(t time.Time) {
	if m.Auto != nil {
		for _, s := range m.Auto.Says {
			m.Systemf(t, "%s", s)
		}
	}
}

// networkMayHaveChanged begins a hold (m.Mu held). line is the raw line that
// says why, already written, if there is one.
func (m *Monitor) networkMayHaveChanged(t time.Time, why, line string) {
	a := m.Auto
	if a == nil || !a.on() {
		return
	}
	a.mac, a.stuck, a.failed, a.retry, a.connected = "", false, 0, time.Time{}, time.Time{}
	if a.hold != nil || !a.busy.IsZero() {
		return
	}
	if m.pause.Asleep() || m.pause.Waiting() {
		// Misses aren't counted until the network is back after a pause, and
		// the hold begins when they are: they'd be a dropout in another
		// profile's logs, which don't show the pause.
		a.pending = why
		return
	}
	m.openHold(t, why, line, m.Started, "")
}

// openHold begins holding. started is when the run began, or zero when it
// begins in the hold; to is whose the results are, if that's known.
func (m *Monitor) openHold(t time.Time, why, line string, started time.Time, to string) {
	a := m.Auto
	a.pending = ""
	dir := holdDir()
	if entries, _ := os.ReadDir(dir); len(entries) > 0 { // a merge that failed left it
		kept, err := setAside()
		if err != nil {
			m.Systemf(t, "WARNING results can't be held while the network is identified: %v", err)
			return
		}
		m.Systemf(t, "WARNING results that couldn't be added to a profile's logs are kept apart in %s", kept)
	}
	h := &heldRun{From: m.Cfg.Profile, Since: t, Why: why, Line: line, Started: started,
		Head: logstore.HeaderLine(t), Start: logstore.StartLine(), Settings: logstore.SettingsLine(m.Cfg, m.IPv6)}
	err := os.MkdirAll(dir, 0o750)
	if err == nil {
		err = h.save()
	}
	if err != nil {
		m.Systemf(t, "WARNING results can't be held while the network is identified: %v", err)
		return
	}
	a.hold = h
	m.Store.StartHold(dir, t)
	if m.Live != nil {
		m.Live.Hold(dir)
	}
	if to == "" {
		m.Systemf(t, "NETWORK %s: results are held apart until the router is identified", why)
	}
}

// closeHold puts the held results in the monitored profile's own logs, and
// recording carries on there (m.Mu held).
func (m *Monitor) closeHold(t time.Time) {
	a := m.Auto
	h := a.hold
	if h == nil {
		return
	}
	a.hold, a.connected = nil, time.Time{}
	own := m.Cfg.Profile
	h.To = own
	h.save()
	h.split(own)
	merge := func() (map[string]int64, error) { return m.Store.EndHold(h.text(own, time.Local)) }
	var err error
	if m.Live != nil {
		err = m.Live.EndHold(merge)
	} else {
		_, err = merge()
	}
	if err == nil {
		err = mergeSpeedTests(holdDir(), m.Cfg.LogDir)
	}
	if err == nil {
		err = os.RemoveAll(holdDir())
	}
	if err != nil {
		m.Systemf(t, "WARNING the results held since %s couldn't be added to %s's logs: %v", h.Since.Format("15:04:05"), own, err)
	} else {
		m.Systemf(t, "NETWORK the results held since %s are in %s's logs", h.Since.Format("15:04:05"), own)
	}
	if m.Coll != nil { // the baseline is this network's only
		m.Coll = NewCollector(t, analyser.BaselineFor(m.Cfg))
	}
}

func (m *Monitor) autoLoop(ctx context.Context) {
	tk := time.NewTicker(autoEvery)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-tk.C:
			if do := m.autoTick(t); do != nil {
				do()
			}
		}
	}
}

// autoTick looks at the router every few seconds. What it returns asks for a
// switch, and is run without the monitor's lock (the helper takes a while).
func (m *Monitor) autoTick(t time.Time) func() {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	a := m.Auto
	if a == nil {
		return nil
	}
	if !a.busy.IsZero() {
		if t.Sub(a.busy) < switchWait {
			return nil // the restart is on its way
		}
		a.busy = time.Time{}
		m.switchFailed(t, fmt.Errorf("the monitor wasn't restarted"))
	}
	if !a.on() {
		m.closeHold(t)
		a.pending, a.mac, a.stuck = "", "", false
		return nil
	}
	if len(a.st.Drop) > 0 {
		name := a.st.Drop[0]
		a.st.Drop = a.st.Drop[1:]
		a.st.save()
		return func() {
			if _, err := a.Do(AutoDrop, name); err != nil {
				m.Mu.Lock()
				defer m.Mu.Unlock()
				m.Systemf(t, "WARNING the settings of %s, whose logs were added to another profile, couldn't be deleted: %v", name, err)
			}
		}
	}
	if m.pause.Asleep() || m.pause.Waiting() || a.pending != "" {
		return nil
	}
	m.refreshGateway(t)
	gw, mac := m.identify(t)
	if mac == "" {
		return m.noRouter(t)
	}
	a.connected = time.Time{}
	if mac == a.mac && a.hold == nil || t.Before(a.retry) {
		return nil
	}
	return m.decide(t, gw, mac)
}

// identify is the router and its MAC address, when it's sure to be the
// network the computer is on now.
func (m *Monitor) identify(t time.Time) (net.IP, string) {
	a := m.Auto
	gw := defaultGateway(m.Cfg.Interface)
	if gw == nil {
		return nil, ""
	}
	mac, known := freshRouterMAC(gw)
	since := time.Time{}
	if a.hold != nil {
		since = a.hold.Since
	}
	if !known {
		// Only the table: an entry in it may be old, unless the router answers.
		if gp := m.gatewayProbe(); gp != nil && gp.LastOK && gp.IP.Equal(gw) && a.heard.After(since) {
			return gw, readRouterMAC(gw)
		}
		return gw, ""
	}
	if a.hold != nil && !a.heard.After(since) && t.Sub(since) < time.Minute {
		return gw, "" // nothing has answered yet: the entry can be from before the change
	}
	return gw, mac
}

func (m *Monitor) wifiName() string {
	if m.Wifi.Connected {
		return m.Wifi.SSID
	}
	return ""
}

// noRouter is a look with no router identified: after noRouterAfter of that
// while connected, a hold goes in an automatic profile.
func (m *Monitor) noRouter(t time.Time) func() {
	a := m.Auto
	online := len(m.linkDown) == 0 && (defaultGateway(m.Cfg.Interface) != nil || a.heard.After(t.Add(-3*autoEvery)))
	if a.hold == nil || !online {
		a.connected = time.Time{}
		return nil
	}
	if a.connected.IsZero() {
		a.connected = t
	}
	if t.Sub(a.connected) < noRouterAfter || t.Before(a.retry) {
		return nil
	}
	return m.switchTo(t, config.AutoProfileName(m.wifiName(), t), true, "no router could be identified for "+shortDur(noRouterAfter)+", so this network can't be matched to a profile", "")
}

func shortDur(d time.Duration) string { return fmt.Sprintf("%d minutes", int(d.Minutes())) }

// decide says whose network this is, and settles on it or switches.
func (m *Monitor) decide(t time.Time, gw net.IP, mac string) func() {
	a := m.Auto
	own, wifi := m.Cfg.Profile, m.wifiName()
	what := NetworkText(gw.String(), mac, wifi)
	stay := func() func() {
		a.mac = mac
		m.closeHold(t)
		return nil
	}
	nets := LoadNetworks(m.Cfg.LogDir)
	if a.st.Picked {
		if a.st.PickMAC == "" {
			a.st.PickMAC = mac
		} else if a.st.PickMAC != mac {
			a.st.Picked, a.st.PickMAC = false, ""
		}
		a.st.save()
	}
	if hasNetwork(nets, mac) {
		return stay()
	}
	learn := func() func() {
		if err := saveNetworks(m.Cfg.LogDir, append(nets, knownNetwork{MAC: mac, Router: gw.String(), Wifi: wifi, Learned: t.Unix()})); err != nil {
			m.Systemf(t, "WARNING this network couldn't be remembered for %s: %v", own, err)
		} else {
			m.Systemf(t, "NETWORK profile %s remembers this network: router %s", own, what)
		}
		if a.st.NoRouter {
			a.st.NoRouter = false
			a.st.save()
		}
		return stay()
	}
	if a.st.Picked {
		if len(nets) == 0 {
			return learn()
		}
		return stay() // the wrong-network warning says so (checkNetwork)
	}
	if to := a.knownTo(own, func(n knownNetwork) bool { return n.MAC == mac }); to != "" {
		why := "router " + what + " is one of profile " + to + "'s networks"
		if a.st.NoRouter && a.hold == nil && a.st.Prompt == own {
			// The router of this automatic profile's network turned out to be
			// known, with no change of network since: it was to's all along.
			if err := m.askMergeInto(own, to); err == nil {
				return m.switchTo(t, to, false, why+", and nothing has changed since "+own+" was made, so its logs are "+to+"'s", "")
			}
		}
		return m.switchTo(t, to, false, why, "")
	}
	if len(nets) == 0 {
		return learn()
	}
	suggest := ""
	if wifi != "" {
		suggest = a.knownTo("", func(n knownNetwork) bool { return n.Wifi == wifi })
	}
	return m.switchTo(t, config.AutoProfileName(wifi, t), true, "no profile knows router "+what, suggest)
}

// askMergeInto is AskMerge by the monitor itself.
func (m *Monitor) askMergeInto(from, to string) error {
	dst, _ := logDirAndZone(to)
	if err := logstore.CheckMerge(m.Cfg.LogDir, dst); err != nil {
		return err
	}
	return writeState(filepath.Join(config.LogRoot(), mergeAskName), mergeAsk{Format: config.StateFormat, From: from, To: to})
}

// knownTo is the profile (but not own) with a network that matches, the one
// monitored most recently when several have.
func (a *AutoSwitch) knownTo(own string, match func(knownNetwork) bool) string {
	best := ""
	for _, p := range config.ListProfiles() {
		if strings.EqualFold(p, own) {
			continue
		}
		dir, _ := logDirAndZone(p)
		for _, n := range LoadNetworks(dir) {
			if match(n) && (best == "" || a.st.Used[p] > a.st.Used[best]) {
				best = p
			}
		}
	}
	return best
}

// switchTo asks for another profile to be monitored (m.Mu held); the
// function it returns does the asking.
func (m *Monitor) switchTo(t time.Time, to string, make bool, why, suggest string) func() {
	a := m.Auto
	if a.Do == nil {
		return nil
	}
	if a.hold == nil && !human.FileExists(filepath.Join(config.LogRoot(), mergeAskName)) {
		m.openHold(t, "the router changed", "", m.Started, to)
	}
	old := a.st
	a.st.Active, a.st.Picked, a.st.PickMAC = to, false, ""
	a.st.Prompt, a.st.PromptAt, a.st.Suggest, a.st.NoRouter = "", 0, "", false
	action := AutoUse
	if make {
		action = AutoNew
		a.st.Prompt, a.st.PromptAt, a.st.Suggest, a.st.NoRouter = to, t.Unix(), suggest, strings.HasPrefix(why, "no router")
	}
	if a.hold != nil {
		a.hold.To = to
		a.hold.save()
	}
	a.st.save()
	a.busy = t
	how := "switching to it"
	if make {
		how = "making the automatic profile " + to + " for it"
	}
	m.Systemf(t, "NETWORK %s: %s", why, how)
	return func() {
		warn, err := a.Do(action, to)
		m.Mu.Lock()
		defer m.Mu.Unlock()
		if err != nil {
			CancelMerge()
			a.st = old
			if a.hold != nil {
				a.hold.To = ""
				a.hold.save()
			}
			a.st.save()
			a.busy = time.Time{}
			m.switchFailed(t, err)
			return
		}
		if warn != "" {
			m.Systemf(t, "WARNING %s", warn)
			a.st.Warn = warn
			a.st.save()
		}
	}
}

// switchFailed tries again later, and after a few times leaves the profile
// as it is, as with switching off.
func (m *Monitor) switchFailed(t time.Time, err error) {
	a := m.Auto
	a.failed++
	if a.failed < switchTries {
		a.retry = t.Add(switchWait)
		m.Systemf(t, "WARNING the profile couldn't be switched: %v. Trying again in %s", err, shortDur(switchWait))
		return
	}
	m.Systemf(t, "WARNING the profile couldn't be switched: %v. Recording carries on in %s's logs until the network changes again", err, m.Cfg.Profile)
	_, mac := m.identify(t)
	m.closeHold(t)
	a.mac, a.stuck, a.retry = mac, true, time.Time{}
}

// autoSettled says whether the wrong-network check should run (m.Mu held):
// always with switching off, otherwise only on a network it settled on.
func (m *Monitor) autoSettled() bool {
	a := m.Auto
	return a == nil || !a.on() || (a.hold == nil && a.busy.IsZero() && a.pending == "" && (a.mac != "" || a.stuck))
}

// autoLive is what the dashboard shows (m.Mu held).
func (m *Monitor) autoLive() *AutoLive {
	a := m.Auto
	if a == nil || !a.on() {
		return nil
	}
	l := &AutoLive{Warn: a.st.Warn}
	if a.hold != nil {
		l.Hold, l.HoldWhy = a.hold.Since.Unix(), a.hold.Why
	}
	if a.st.Prompt == m.Cfg.Profile && a.busy.IsZero() && config.IsAutomatic(a.st.Prompt) {
		l.Prompt, l.PromptAt, l.NoRouter = a.st.Prompt, a.st.PromptAt, a.st.NoRouter
		if config.FindProfile(config.ConfigRoot(), a.st.Suggest) != "" && a.st.Suggest != "" {
			l.Suggest = a.st.Suggest
		}
	}
	return l
}
