// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// A laptop for the tests: a monitor that's stopped and started again on
// whatever profile is active, as the service is, and a network to move.
type laptop struct {
	t      *testing.T
	now    time.Time
	m      *Monitor
	router string // the gateway's address, "" for none
	mac    string // what's read for it, "" when it can't be
	wifi   string
	online bool // the targets answer
	down   bool // the Wi-Fi is off: no router either
	fail   error
	asked  []string // what was asked of the helper
	again  bool     // it wants the monitor restarted
}

const (
	homeMAC = "aa:aa:aa:aa:aa:01"
	workMAC = "bb:bb:bb:bb:bb:02"
	cafeMAC = "cc:cc:cc:cc:cc:03"
)

func newLaptop(t *testing.T) *laptop {
	profileEnv(t)
	l := &laptop{t: t, now: time.Now().Truncate(time.Second).Add(-6 * time.Hour), router: "192.168.1.1", mac: homeMAC, wifi: "HomeNet", online: true}
	gw, fresh, read, av := defaultGateway, freshRouterMAC, readRouterMAC, autoAvailable
	t.Cleanup(func() {
		defaultGateway, freshRouterMAC, readRouterMAC, autoAvailable = gw, fresh, read, av
		if l.m != nil {
			l.m.Live.Stop() // left running, its timer races with tests that set time.Local
			l.m.Store.Close()
		}
	})
	defaultGateway = func(string) net.IP {
		if l.down {
			return nil
		}
		return net.ParseIP(l.router).To4()
	}
	freshRouterMAC = func(net.IP) (string, bool) {
		if l.down {
			return "", true
		}
		return l.mac, true
	}
	readRouterMAC = func(net.IP) string { return l.mac }
	autoAvailable = func() (bool, string) { return true, "" }
	if err := config.SaveConfigSet(config.ProfileConfigPath(config.DefaultProfile), map[string]string{"DYNAMIC_SETUP": "off", "ISP_NAME": "HomeISP", "TCP_EVERY": "0", "DNS_EVERY": "0"}, true); err != nil {
		t.Fatal(err)
	}
	if err := config.SetAutoSwitch(true); err != nil {
		t.Fatal(err)
	}
	l.start()
	return l
}

func (l *laptop) start() {
	l.t.Helper()
	cfg, _, err := config.LoadConfig(config.DefaultConfigPath())
	if err != nil {
		l.t.Fatal(err)
	}
	auto := PrepareAuto(cfg)
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		l.t.Fatal(err)
	}
	m := NewMonitor(cfg, store, nil)
	m.Auto = auto
	m.Live = analyser.StartLive(cfg, nil, analyser.LiveOut{Events: store.Events, System: store.System})
	auto.Do = l.helper
	l.m = m
	m.Started, m.day, m.Minute = l.now, l.now.Format(human.DayFormat), l.now.Unix()/60*60
	m.startAuto(l.now)
	store.StartRaw(l.now, logstore.SettingsLine(cfg, false))
	m.logAuto(l.now)
	m.refreshGateway(l.now)
	m.Wifi = WifiLive{Adapter: "wlan0", SSID: l.wifi, Connected: l.wifi != ""}
}

func (l *laptop) stop() {
	l.m.stop(l.now)
	l.m.Live.Stop()
	l.m.WriteFinalStatus()
	l.m.Store.Close()
}

func (l *laptop) restart() { l.stop(); l.now = l.now.Add(2 * time.Second); l.start() }

func (l *laptop) helper(action, name string) (string, error) {
	l.asked = append(l.asked, action+" "+name)
	if l.fail != nil {
		return "", l.fail
	}
	var err error
	switch action {
	case AutoUse:
		_, err = system.AutoProfileUse(name)
	case AutoNew:
		err = system.AutoProfileNew(name)
	case AutoDrop:
		return "", system.AutoProfileDrop(name)
	}
	l.again = err == nil
	return "", err
}

// run lets time pass: a round of pings a second, a look at the router every
// five, and a restart when the helper asked for one.
func (l *laptop) run(d time.Duration) {
	l.t.Helper()
	for end := l.now.Add(d); l.now.Before(end); {
		l.now = l.now.Add(time.Second)
		var res []PingResult
		for _, p := range l.m.Probes {
			ok := l.online && p.Kind != "gateway" || p.Kind == "gateway" && l.mac != "" && !l.down
			res = append(res, PingResult{P: p, IP: p.IP, OK: ok, RTT: 5})
		}
		l.m.Mu.Lock()
		l.m.ProcessRound(l.now, res)
		l.m.Mu.Unlock()
		if l.now.Unix()%5 == 0 {
			if do := l.m.autoTick(l.now); do != nil {
				do()
			}
		}
		if l.now.Unix()%60 == 0 {
			l.m.checkNetwork(l.now)
		}
		if l.again {
			l.again = false
			l.restart()
		}
	}
}

func (l *laptop) wifiDrops() {
	l.online, l.down = false, true
	l.m.Link(l.now, LinkEvent{Adapter: "wlan0", Kind: "wifi"})
}

func (l *laptop) joins(router, mac, wifi string) {
	l.router, l.mac, l.wifi, l.online, l.down = router, mac, wifi, true, false
	l.m.Link(l.now, LinkEvent{Adapter: "wlan0", Kind: "wifi", Up: true})
	l.m.WifiSignal(WifiLive{Adapter: "wlan0", SSID: wifi, Connected: wifi != ""})
}

// moves takes the laptop to another network: a minute with no Wi-Fi between.
func (l *laptop) moves(router, mac, wifi string) {
	l.wifiDrops()
	l.run(time.Minute)
	l.joins(router, mac, wifi)
	l.run(30 * time.Second)
}

// raw is a profile's raw log, every day of it.
func (l *laptop) raw(profile string) string {
	l.t.Helper()
	return l.files(profile, logstore.RawExt)
}

func (l *laptop) files(profile, ext string) string {
	out := ""
	dir, _ := logDirAndZone(profile)
	for _, d := range logstore.ListDays(dir) {
		if b, err := os.ReadFile(filepath.Join(dir, logstore.FilePrefix+d.Day+ext)); err == nil {
			out += string(b)
		}
	}
	return out
}

// pings is each second with a PING line, and fails on one that's there twice
// or out of order.
func (l *laptop) pings(profile string) map[int64]bool {
	l.t.Helper()
	got, last := map[int64]bool{}, int64(0)
	logstore.ReadRaw(strings.NewReader(l.raw(profile)), func(e logstore.RawEntry) bool {
		if e.Kind == "PING" {
			if e.T.Unix() <= last {
				l.t.Errorf("%s: a PING line at %s after one at %s", profile, e.T, time.Unix(last, 0))
			}
			last = e.T.Unix()
			got[last] = true
		}
		return true
	})
	return got
}

// allThere checks that every second but restarts' is in exactly one profile.
func (l *laptop) allThere(from time.Time, restarts int, profiles ...string) {
	l.t.Helper()
	missing, all := 0, map[int64]string{}
	for _, p := range profiles {
		for u := range l.pings(p) {
			if q := all[u]; q != "" {
				l.t.Errorf("the ping at %d is in %s and %s", u, q, p)
			}
			all[u] = p
		}
	}
	for u := from.Unix() + 1; u <= l.now.Unix(); u++ {
		if all[u] == "" {
			missing++
		}
	}
	if missing != 2*restarts { // restart takes two seconds
		l.t.Errorf("%d seconds have no pings, want %d", missing, 2*restarts)
	}
	if h := holdDir(); human.FileExists(filepath.Join(h, holdFileName)) != (l.m.Auto.hold != nil) {
		l.t.Errorf("the hold's folder and the monitor don't agree")
	}
}

func (l *laptop) active(want string) {
	l.t.Helper()
	if got := config.ActiveProfile(); got != want || l.m.Cfg.Profile != want {
		l.t.Fatalf("monitoring %s (%s), want %s; asked %q\n%s", got, l.m.Cfg.Profile, want, l.asked, l.files(l.m.Cfg.Profile, logstore.SystemExt))
	}
}

// knows makes a profile that has been used on a network.
func (l *laptop) knows(name, mac string) {
	l.t.Helper()
	if _, err := system.ProfileNew(name, config.DefaultProfile); err != nil {
		l.t.Fatal(err)
	}
	dir, _ := logDirAndZone(name)
	os.MkdirAll(dir, 0o750)
	if err := saveNetworks(dir, []knownNetwork{{MAC: mac, Router: "10.0.0.1"}}); err != nil {
		l.t.Fatal(err)
	}
}

// A Wi-Fi drop at home goes straight back into home's logs, line for line,
// and the live analyser never notices.
func TestAutoSwitchSameNetwork(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.run(time.Minute)
	l.active("default")
	if n := LoadNetworks(l.m.Cfg.LogDir); len(n) != 1 || n[0].MAC != homeMAC {
		t.Fatalf("home's network wasn't learned: %+v", n)
	}
	l.wifiDrops()
	l.run(20 * time.Second)
	if l.m.Auto.hold == nil || !strings.Contains(l.files("default", logstore.SystemExt)+readHold(t), "the Wi-Fi wlan0 disconnected") {
		t.Fatal("no hold while the Wi-Fi is down")
	}
	if strings.Contains(l.raw("default"), "DROPOUT DETECTED") {
		t.Fatal("results during the hold went in home's logs")
	}
	l.m.Live.State(l.now)
	l.joins("192.168.1.1", homeMAC, "HomeNet")
	l.run(time.Minute)
	l.active("default")
	raw := l.raw("default")
	if !strings.Contains(raw, "DROPOUT DETECTED") || !strings.Contains(raw, "CONNECTION RESTORED") {
		t.Errorf("the dropout in the hold isn't in home's logs:\n%s", raw)
	}
	if strings.Count(raw, " START ") != 1 || strings.Contains(raw, " STOP ") || strings.Count(raw, " DROPTRACE ") != 1 {
		t.Error("coming back to the same network should leave one unbroken run")
	}
	if len(l.asked) != 0 {
		t.Errorf("asked the helper: %q", l.asked)
	}
	l.allThere(from, 0, "default")

	// Sleep, on the same network: misses while waking aren't counted.
	l.m.Suspend(l.now)
	l.now = l.now.Add(time.Hour)
	l.online = false
	l.m.Resume(l.now)
	l.run(10 * time.Second)
	if l.m.Auto.hold != nil {
		t.Error("holding before the network is back after waking")
	}
	l.online = true
	l.run(30 * time.Second)
	l.active("default")
	if l.m.Auto.hold != nil || strings.Count(l.raw("default"), "DROPOUT DETECTED") != 1 {
		t.Error("waking on the same network should change nothing")
	}
}

func readHold(t *testing.T) string {
	t.Helper()
	out := ""
	for _, d := range logstore.ListDays(holdDir()) {
		for _, f := range d.Files {
			b, _ := os.ReadFile(f)
			out += string(b)
		}
	}
	return out
}

// Between two known networks, with the same router address: only the MAC
// tells them apart.
func TestAutoSwitchKnownNetworks(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.knows("work", workMAC)
	l.run(time.Minute)
	l.moves("192.168.1.1", workMAC, "WorkNet")
	l.active("work")
	raw := l.raw("work")
	if !strings.Contains(raw, "WIFI wlan0 disconnected") {
		t.Errorf("work's logs don't say why nothing answered at first:\n%s", raw)
	}
	i, j := strings.Index(raw, " START "), strings.Index(raw, " PING ")
	if i < 0 || j < i || strings.Count(raw, " START ") != 2 || strings.Count(raw, " STOP ") != 1 {
		t.Errorf("work's logs should have the held run and the new one:\n%s", raw)
	}
	if h := l.raw("default"); strings.Count(h, " STOP ") != 1 || strings.Contains(h, "DROPOUT") {
		t.Errorf("home's run should end where the hold began:\n%s", h)
	}
	for _, p := range []string{"default", "work"} {
		if strings.Contains(l.raw(p), workMAC) || strings.Contains(l.raw(p), "WorkNet") {
			t.Errorf("%s's raw log names the network", p)
		}
	}
	l.moves("192.168.1.1", homeMAC, "HomeNet")
	l.active("default")
	l.allThere(from, 2, "default", "work")
	if len(l.asked) != 2 || l.asked[0] != "use work" || l.asked[1] != "use default" {
		t.Errorf("asked %q", l.asked)
	}
	if l.m.autoLive().Prompt != "" {
		t.Error("nothing to ask about on a known network")
	}
}

// A new network gets an automatic profile. Ignored, it's a profile like any
// other; coming back finds it again.
func TestAutoSwitchNewNetworkIgnored(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.run(time.Minute)
	l.moves("10.0.0.138", cafeMAC, "Café WiFi!")
	l.active("Caf-WiFi")
	if !config.IsAutomatic("Caf-WiFi") {
		t.Error("it should be marked automatic")
	}
	if l.m.Cfg.Service.ISP != "" {
		t.Errorf("home's service details were copied: %q", l.m.Cfg.Service.ISP)
	}
	if a := l.m.autoLive(); a.Prompt != "Caf-WiFi" || a.Suggest != "" {
		t.Errorf("the prompt: %+v", a)
	}
	l.moves("192.168.1.1", homeMAC, "HomeNet")
	l.active("default")
	if _, _, err := AskMerge("default"); err == nil {
		t.Error("the offer to merge should be gone after leaving")
	}
	l.moves("10.0.0.138", cafeMAC, "Café WiFi!")
	l.active("Caf-WiFi")
	if a := l.m.autoLive(); a.Prompt != "" {
		t.Error("coming back shouldn't ask again")
	}
	if n := len(config.ListProfiles()); n != 2 {
		t.Errorf("%d profiles, want 2", n)
	}
	l.allThere(from, 3, "default", "Caf-WiFi")
}

// The prompt answered "add to": the logs, speed tests, Diagnostics and
// network go to the other profile, and the automatic one is gone.
func TestAutoSwitchAddToExisting(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.knows("road", workMAC)
	if _, err := l.m.Diagnose(l.now, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{Notes: "at home"}}, logstore.DiagFromApp); err != nil {
		t.Fatal(err)
	}
	l.run(time.Minute)
	l.moves("10.0.0.138", cafeMAC, "Cafe")
	l.active("Cafe")
	id, err := l.m.Diagnose(l.now, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{Notes: "at the cafe"}}, logstore.DiagFromApp)
	if err != nil || id != 2 {
		t.Fatalf("an automatic profile's entries carry on from the others' numbers: %d %v", id, err)
	}
	if err := RecordSpeedTest(l.m.Store, l.m.Store.WriteDir(), &logstore.SpeedResult{At: l.now.Unix(), DownMbps: 50, UpMbps: 20, Mode: "quick", Provider: "Cloudflare"}); err != nil {
		t.Fatal(err)
	}
	l.run(time.Minute)
	for _, bad := range []string{"nope", "Cafe"} {
		if _, _, err := AskMerge(bad); err == nil {
			t.Errorf("merging into %s should be refused", bad)
		}
	}
	if _, _, err := AskMerge("road"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := system.ProfileUse("road"); err != nil {
		t.Fatal(err)
	}
	l.restart()
	l.run(time.Minute)
	l.active("road")
	if config.FindProfile(config.ConfigRoot(), "Cafe") != "" {
		t.Error("the automatic profile is still there")
	}
	if n := LoadNetworks(l.m.Cfg.LogDir); len(n) != 2 || n[1].MAC != cafeMAC {
		t.Errorf("road's networks: %+v", n)
	}
	if s := analyser.LoadSpeedTests(l.m.Cfg.LogDir); len(s) != 1 {
		t.Errorf("speed tests: %+v", s)
	}
	if d := analyser.LoadDiagnostics(l.m.Cfg.LogDir); len(d) != 1 || d[0].ID != 2 || d[0].Notes != "at the cafe" {
		t.Errorf("Diagnostics: %+v", d)
	}
	if l.m.Auto.st.Picked {
		t.Error("answering the prompt isn't picking a profile by hand")
	}
	l.allThere(from, 2, "default", "road")
}

// The prompt answered with a name.
func TestAutoSwitchNamed(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.run(time.Minute)
	l.moves("10.0.0.138", cafeMAC, "")
	auto := "Network-" + l.now.Format("2006-01-02")
	l.active(auto)
	l.stop()
	if err := config.RenameProfile(auto, "Cafe"); err != nil {
		t.Fatal(err)
	}
	l.now = l.now.Add(2 * time.Second)
	l.start()
	l.run(time.Minute)
	l.active("Cafe")
	if config.IsAutomatic("Cafe") || l.m.autoLive().Prompt != "" || l.m.Auto.st.Picked {
		t.Errorf("a named profile isn't automatic: %+v", l.m.Auto.st)
	}
	l.allThere(from, 2, "default", "Cafe")
}

// The same Wi-Fi name with another MAC (a hotspot): a new profile, with the
// other one suggested.
func TestAutoSwitchHotspotHint(t *testing.T) {
	l := newLaptop(t)
	l.run(time.Minute)
	l.moves("172.20.10.1", cafeMAC, "HomeNet")
	l.active("HomeNet")
	if a := l.m.autoLive(); a.Suggest != "default" {
		t.Errorf("home should be suggested: %+v", a)
	}
}

// A profile picked by hand stays while the network does.
func TestAutoSwitchPickedByHand(t *testing.T) {
	l := newLaptop(t)
	l.knows("work", workMAC)
	l.run(time.Minute)
	if _, _, err := system.ProfileUse("work"); err != nil {
		t.Fatal(err)
	}
	l.restart()
	l.run(2 * time.Minute)
	l.active("work")
	if l.m.Network == nil || !l.m.Network.Wrong {
		t.Error("the wrong-network warning should still say so")
	}
	l.wifiDrops()
	l.run(10 * time.Second)
	l.joins("192.168.1.1", homeMAC, "HomeNet")
	l.run(time.Minute)
	l.active("work")
	l.restart()
	l.run(time.Minute)
	l.active("work")
	l.moves("10.0.0.138", cafeMAC, "Cafe")
	l.active("Cafe")
	l.moves("192.168.1.1", homeMAC, "HomeNet")
	l.active("default")
}

// No router to identify: after 10 minutes connected, a profile of its own.
// Only while connected: with the Wi-Fi off it keeps holding.
func TestAutoSwitchNoRouter(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.run(time.Minute)
	l.wifiDrops()
	l.run(15 * time.Minute)
	l.active("default")
	l.joins("192.168.1.1", "", "HomeNet") // its router is hung
	l.online = false
	l.run(9 * time.Minute)
	l.active("default")
	if l.m.Auto.hold == nil {
		t.Fatal("not holding")
	}
	l.run(2 * time.Minute)
	l.active("HomeNet")
	if a := l.m.autoLive(); a.Prompt != "HomeNet" || !a.NoRouter {
		t.Errorf("the prompt: %+v", a)
	}
	l.restart() // saving a setting isn't another network
	l.run(15 * time.Minute)
	l.active("HomeNet")

	// The router comes back, and it's home's: the outage was home's too.
	l.mac, l.online = homeMAC, true
	l.run(30 * time.Second)
	l.active("default")
	if config.FindProfile(config.ConfigRoot(), "HomeNet") != "" {
		t.Error("the automatic profile is still there")
	}
	l.allThere(from, 3, "default")
}

// The computer was off, and starts somewhere else.
func TestAutoSwitchStartsElsewhere(t *testing.T) {
	l := newLaptop(t)
	l.knows("work", workMAC)
	l.run(time.Minute)
	l.stop()
	// The status says when it stopped by the real clock, hours after the test's.
	st, _ := ReadStatus(l.m.Cfg.LogDir)
	st.Now = time.Now().Add(-time.Hour).Unix()
	WriteStatus(StatusPath(l.m.Cfg.LogDir), *st)
	l.now, l.mac = l.now.Add(time.Hour), workMAC
	l.start()
	if l.m.Auto.hold == nil {
		t.Fatal("it should hold until it knows where it is")
	}
	l.run(30 * time.Second)
	l.active("work")
	if h := l.raw("default"); strings.Count(h, " START ") != 1 || strings.Count(h, " STOP ") != 1 {
		t.Errorf("home got lines from work:\n%s", h)
	}
	l.pings("work")
}

// The monitor is stopped, or killed, during a hold.
func TestAutoSwitchRestartInHold(t *testing.T) {
	for _, killed := range []bool{false, true} {
		l := newLaptop(t)
		from := l.now
		l.run(time.Minute)
		l.wifiDrops()
		l.run(20 * time.Second)
		if killed {
			l.m.Live.Stop()
			l.m.Store.Close()
			l.now = l.now.Add(2 * time.Second)
			l.start()
		} else {
			l.restart()
		}
		if l.m.Auto.hold == nil {
			t.Fatal("the hold should carry on")
		}
		l.run(20 * time.Second)
		l.joins("192.168.1.1", homeMAC, "HomeNet")
		l.run(30 * time.Second)
		l.active("default")
		l.allThere(from, 1, "default")
	}
}

// Turned off during a hold: everything goes where it would have.
func TestAutoSwitchTurnedOff(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.knows("work", workMAC)
	l.run(time.Minute)
	l.wifiDrops()
	l.run(20 * time.Second)
	config.SetAutoSwitch(false)
	l.run(10 * time.Second)
	l.joins("192.168.1.1", workMAC, "WorkNet")
	l.run(2 * time.Minute)
	l.active("default")
	if l.m.Network == nil || !l.m.Network.Wrong || l.m.Network.Match != "work" {
		t.Errorf("the wrong-network warning should be back: %+v", l.m.Network)
	}
	if l.m.autoLive() != nil {
		t.Error("the status still has switching in it")
	}
	l.allThere(from, 0, "default")
}

// The helper refuses: nothing is lost, and after a few tries recording
// carries on where it was.
func TestAutoSwitchHelperFails(t *testing.T) {
	l := newLaptop(t)
	from := l.now
	l.knows("work", workMAC)
	l.run(time.Minute)
	l.fail = errors.New("no helper")
	l.moves("192.168.1.1", workMAC, "WorkNet")
	l.run(10 * time.Minute)
	l.active("default")
	if len(l.asked) != switchTries {
		t.Errorf("asked %d times, want %d", len(l.asked), switchTries)
	}
	if l.m.Auto.hold != nil || l.m.Network == nil || !l.m.Network.Wrong {
		t.Error("it should be back to warning")
	}
	l.allThere(from, 0, "default")
	l.fail = nil
	l.wifiDrops()
	l.run(10 * time.Second)
	l.joins("192.168.1.1", workMAC, "WorkNet")
	l.run(30 * time.Second)
	l.active("work")
}

// Past midnight in a hold: each day's lines go on that day's file.
func TestAutoSwitchPastMidnight(t *testing.T) {
	l := newLaptop(t)
	l.stop()
	y := time.Now().AddDate(0, 0, -3)
	l.now = time.Date(y.Year(), y.Month(), y.Day(), 23, 58, 0, 0, time.Local)
	from := l.now
	l.knows("work", workMAC)
	l.m.Auto.st.save()
	os.RemoveAll(l.m.Cfg.LogDir)
	l.start()
	l.run(time.Minute)
	l.wifiDrops()
	l.run(2 * time.Minute)
	l.joins("192.168.1.1", workMAC, "WorkNet")
	l.run(time.Minute)
	l.active("work")
	days := 0
	for _, d := range logstore.ListDays(l.m.Cfg.LogDir) {
		b, err := os.ReadFile(filepath.Join(l.m.Cfg.LogDir, logstore.FilePrefix+d.Day+logstore.RawExt))
		if err != nil {
			continue // only the analyser's note, dated by the real clock
		}
		days++
		if !strings.Contains(strings.SplitN(string(b), "\n", 2)[0], "DROPTRACE log format") {
			t.Errorf("%s doesn't start with its header", d.Day)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if strings.HasPrefix(line, "[") && !strings.HasPrefix(line, "["+d.Day) {
				t.Fatalf("%s holds %s", d.Day, line)
			}
		}
	}
	if days != 2 {
		t.Errorf("work has %d days", days)
	}
	l.allThere(from, 1, "default", "work")
}

// Off, nothing is any different: no hold, no files.
func TestAutoSwitchOff(t *testing.T) {
	l := newLaptop(t)
	l.stop()
	config.SetAutoSwitch(false)
	l.start()
	l.run(time.Minute)
	l.moves("192.168.1.1", cafeMAC, "Cafe")
	l.active("default")
	if _, err := os.Stat(holdDir()); err == nil || l.m.Auto.hold != nil || len(l.asked) != 0 {
		t.Error("something was held or asked for")
	}
}

// Held results older than what the profile already has (a clock put back)
// aren't merged: they're kept apart, and recording carries on.
func TestAutoSwitchOutOfOrder(t *testing.T) {
	l := newLaptop(t)
	l.knows("work", workMAC)
	dir, _ := logDirAndZone("work")
	st := &logstore.Store{Dir: dir}
	st.Raw(l.now.Add(3*time.Hour), "PING 1.1.1.1=5ms")
	st.Close()
	before := l.raw("work")
	l.run(time.Minute)
	l.moves("192.168.1.1", workMAC, "WorkNet")
	l.active("work")
	kept, _ := filepath.Glob(filepath.Join(config.LogRoot(), "held-*", logstore.FilePrefix+"*"+logstore.RawExt))
	if len(kept) == 0 || !strings.HasPrefix(l.raw("work"), before) || !strings.Contains(l.files("work", logstore.SystemExt), "kept apart in") {
		t.Errorf("kept %q; work's system log:\n%s", kept, l.files("work", logstore.SystemExt))
	}
}
