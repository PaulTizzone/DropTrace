package main

import (
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// The wrong-network warning (#15): learn the first network, warn only with two
// or more profiles, name a profile that has seen the network, and say when
// it's back.
func TestWrongNetwork(t *testing.T) {
	profileEnv(t)
	path := profileConfigPath(defaultProfile)
	if err := saveConfigSet(path, nil, true); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(cfg.LogDir, 0o750)
	store, err := NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var events []string
	m := &Monitor{cfg: cfg, store: store, clockOK: -1, linkDown: map[string]*linkSpan{}}
	m.eng = newEngine(cfg, EngineOut{Line: func(_ time.Time, l string) { events = append(events, l) }, Shown: func(time.Time, Rule, subject, string, IncStep) {}, Incident: func(time.Time, Rec) {}})
	gw := &probe{key: "g:192.168.1.1", kind: "gateway", ip: net.ParseIP("192.168.1.1"), lastOK: true}
	m.probes = []*probe{gw}
	mac := "aa:aa:aa:aa:aa:01"
	old := readRouterMAC
	t.Cleanup(func() { readRouterMAC = old })
	readRouterMAC = func(net.IP) string { return mac }
	now := time.Now()
	step := func() { now = now.Add(time.Minute); m.checkNetwork(now) }

	// One profile: the first network is learned; no warning ever.
	step()
	if n := loadNetworks(cfg.LogDir); len(n) != 1 || n[0].MAC != mac || m.network == nil || !m.network.Known {
		t.Fatalf("first network not learned: %+v %+v", n, m.network)
	}
	mac = "bb:bb:bb:bb:bb:02"
	step()
	if m.network.Wrong || len(events) != 0 {
		t.Fatalf("one profile shouldn't warn: %+v %v", m.network, events)
	}

	// A second profile: now it warns, once.
	if _, err := createProfile("work", ""); err != nil {
		t.Fatal(err)
	}
	step()
	step()
	if !m.network.Wrong || len(events) != 1 || !strings.Contains(events[0], "EVENT medium Wrong network: router 192.168.1.1 (MAC bb:bb:bb:bb:bb:02) isn't one of profile default's networks; no other profile has seen it") {
		t.Fatalf("second profile should warn once: %+v %v", m.network, events)
	}

	// Another profile has seen it: named, for "Switch to work".
	wcfg, _, _ := LoadConfig(profileConfigPath("work"))
	os.MkdirAll(wcfg.LogDir, 0o750)
	saveNetworks(wcfg.LogDir, []knownNetwork{{MAC: mac, Router: "192.168.1.1"}})
	step()
	if m.network.Match != "work" || len(events) != 1 {
		t.Fatalf("work should be named: %+v %v", m.network, events)
	}

	// Remembered (the banner's button, through the status file): back to normal.
	st := m.Snapshot()
	b, _ := json.Marshal(st)
	os.WriteFile(statusPath(cfg.LogDir), b, 0o640)
	if _, err := addNetwork(defaultProfile); err != nil {
		t.Fatal(err)
	}
	step()
	if m.network.Wrong || !m.network.Known || m.network.Count != 2 {
		t.Fatalf("after remembering: %+v", m.network)
	}

	// No more than maxNetworks, the oldest going first.
	nets := loadNetworks(cfg.LogDir)
	for i := 0; i < maxNetworks+2; i++ {
		nets = append(nets, knownNetwork{MAC: normalMAC("cc:cc:cc:cc:cc:0" + string(rune('0'+i)))})
	}
	saveNetworks(cfg.LogDir, nets)
	if n := loadNetworks(cfg.LogDir); len(n) != maxNetworks || n[len(n)-1].MAC != "cc:cc:cc:cc:cc:05" {
		t.Fatalf("kept %d: %+v", len(n), n)
	}

	// Forgotten: the next one is learned.
	if err := forgetNetworks(defaultProfile); err != nil {
		t.Fatal(err)
	}
	mac = "dd:dd:dd:dd:dd:03"
	step()
	if n := loadNetworks(cfg.LogDir); len(n) != 1 || n[0].MAC != mac || m.network.Wrong {
		t.Fatalf("after forgetting: %+v %+v", n, m.network)
	}

	// No MAC (a VPN): nothing changes. --config: no check at all.
	mac = ""
	before := *m.network
	step()
	if *m.network != before {
		t.Fatal("no MAC should leave the state alone")
	}
	cfg.Profile = ""
	m.network = nil
	mac = "ee:ee:ee:ee:ee:04"
	step()
	if m.network != nil {
		t.Fatal("--config has no profiles to check")
	}
}

// Root writes networks.json in a folder the service's user owns: a link
// planted as its temporary file must not be followed.
func TestNetworksWriteRefusesLinks(t *testing.T) {
	dir := t.TempDir()
	victim := dir + "/victim"
	os.WriteFile(victim, []byte("keep"), 0o600)
	os.Mkdir(dir+"/logs", 0o750)
	if err := os.Symlink(victim, dir+"/logs/"+networksFile+".tmp"); err != nil {
		t.Skip("no symlinks here")
	}
	if err := saveNetworks(dir+"/logs", []knownNetwork{{MAC: "aa:aa:aa:aa:aa:01"}}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatal("the link was followed")
	}
	if n := loadNetworks(dir + "/logs"); len(n) != 1 {
		t.Fatalf("networks.json not written: %v", n)
	}
}
