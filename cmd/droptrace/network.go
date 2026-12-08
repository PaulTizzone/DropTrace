package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The wrong-network warning (#15). Each profile remembers the networks it's
// used on, by the router's hardware (MAC) address: the first one it sees is
// learned by itself, and more are added on purpose (`droptrace profile
// network add`, or the dashboard's "Remember this network"), up to
// maxNetworks. When there are two or more profiles and the router isn't one
// of the monitored profile's networks, EVENT_WRONG_NETWORK fires and the
// dashboard says so, naming another profile that has seen it. Recording
// carries on, and the profile is never switched by itself. The event fires
// once when the network stops matching (the banner stays while it doesn't).
//
// Only the MAC address decides a match, on every system: Linux can't read
// the Wi-Fi name yet (#21). On Windows the Wi-Fi name is kept and shown as
// extra detail. Docker and --config have no profiles, so no check.

const (
	networksFile = "networks.json"
	maxNetworks  = 4
)

// knownNetwork is one network a profile has been used on.
type knownNetwork struct {
	MAC     string `json:"mac"`            // the router's, aa:bb:cc:dd:ee:ff
	Router  string `json:"router"`         // its IP address when it was seen
	Wifi    string `json:"wifi,omitempty"` // the Wi-Fi name (Windows)
	Learned int64  `json:"learned"`        // when it was remembered (Unix)
}

// networksState is networks.json beside a profile's logs.
type networksState struct {
	Format   int            `json:"format"` // stateFormat (migrate.go)
	Networks []knownNetwork `json:"networks"`
}

// readRouterMAC is routerMAC; tests swap it.
var readRouterMAC = routerMAC

// NetworkLive is the network the monitor sees now, for the dashboard.
type NetworkLive struct {
	Router string `json:"router"`
	MAC    string `json:"mac"`
	Wifi   string `json:"wifi,omitempty"`
	Known  bool   `json:"known"`           // one of this profile's networks
	Wrong  bool   `json:"wrong,omitempty"` // not, and there are other profiles: the warning is on
	Match  string `json:"match,omitempty"` // another profile that has seen it
	Count  int    `json:"count"`           // networks this profile remembers
}

// normalMAC is a MAC address as aa:bb:cc:dd:ee:ff, or "" for one that can't
// be a router's (all zeros, broadcast, or not a MAC address).
func normalMAC(s string) string {
	hw, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(hw) != 6 {
		return ""
	}
	zero, bcast := true, true
	for _, b := range hw {
		zero = zero && b == 0
		bcast = bcast && b == 0xff
	}
	if zero || bcast {
		return ""
	}
	return strings.ToLower(hw.String())
}

func loadNetworks(logDir string) []knownNetwork {
	b, err := os.ReadFile(filepath.Join(logDir, networksFile))
	if err != nil {
		return nil
	}
	var st networksState
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	var out []knownNetwork
	for _, n := range st.Networks { // a newer format is read for what it shares
		if n.MAC = normalMAC(n.MAC); n.MAC != "" {
			out = append(out, n)
		}
	}
	return out
}

func saveNetworks(logDir string, nets []knownNetwork) error {
	if len(nets) > maxNetworks {
		nets = nets[len(nets)-maxNetworks:]
	}
	b, _ := json.MarshalIndent(networksState{Format: stateFormat, Networks: nets}, "", "  ")
	return writeNewThenReplace(filepath.Join(logDir, networksFile), append(b, '\n'), 0o640)
}

// writeNewThenReplace writes path through a temporary file that must not
// exist yet (O_EXCL, which also refuses a link), then renames it over path
// (which replaces a link rather than following it). `profile network add`
// runs as root in a folder the service's user owns: a link planted there
// must never make root write somewhere else.
func writeNewThenReplace(path string, b []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	os.Remove(tmp) // a leftover, or a link: removing a link removes only the link
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return replaceFile(tmp, path)
}

func hasNetwork(nets []knownNetwork, mac string) bool {
	for _, n := range nets {
		if n.MAC == mac {
			return true
		}
	}
	return false
}

// otherProfileWith is the first other profile that remembers mac, or "".
func otherProfileWith(own, mac string) string {
	for _, p := range listProfiles() {
		if strings.EqualFold(p, own) {
			continue
		}
		dir := profileLogDir(p)
		if cfg, _, err := LoadConfig(profileConfigPath(p)); err == nil && cfg != nil {
			dir = cfg.LogDir
		}
		if hasNetwork(loadNetworks(dir), mac) {
			return p
		}
	}
	return ""
}

// networkText describes the router as measured: "192.168.1.1 (MAC
// aa:bb:cc:dd:ee:ff, Wi-Fi HomeNet)".
func networkText(router, mac, wifi string) string {
	s := router + " (MAC " + mac
	if wifi != "" {
		s += ", Wi-Fi " + wifi
	}
	return s + ")"
}

// checkNetwork runs every minute (maintenance): it reads the router's MAC
// address and compares it with the profile's networks.
func (m *Monitor) checkNetwork(t time.Time) {
	if m.cfg.Profile == "" {
		return
	}
	m.mu.RLock()
	gp := m.gatewayProbe()
	var gw net.IP
	if gp != nil && gp.lastOK {
		gw = gp.ip
	}
	wifi := ""
	if m.wifi.Connected {
		wifi = m.wifi.SSID
	}
	paused := !m.sleepAt.IsZero() || !m.graceUntil.IsZero()
	m.mu.RUnlock()
	if gw == nil || paused {
		return // the router isn't answering: its entry may be stale
	}
	mac := readRouterMAC(gw)
	if mac == "" {
		return // no ARP entry (a VPN, PPP): nothing to compare
	}
	own := m.cfg.Profile
	nets := loadNetworks(m.cfg.LogDir)
	learned := false
	if len(nets) == 0 {
		nets = []knownNetwork{{MAC: mac, Router: gw.String(), Wifi: wifi, Learned: t.Unix()}}
		learned = saveNetworks(m.cfg.LogDir, nets) == nil
	}
	known := hasNetwork(nets, mac)
	several := len(listProfiles()) > 1
	match := ""
	if !known && several {
		match = otherProfileWith(own, mac)
	}
	live := NetworkLive{Router: gw.String(), MAC: mac, Wifi: wifi, Known: known, Wrong: !known && several, Match: match, Count: len(nets)}

	m.mu.Lock()
	defer m.mu.Unlock()
	what := networkText(gw.String(), mac, wifi)
	if learned {
		m.logf(t, "NETWORK profile %s remembers this network: router %s", own, what)
	}
	switch {
	case live.Wrong && (m.network == nil || !m.network.Wrong):
		seen := "no other profile has seen it"
		if match != "" {
			seen = "profile " + match + " has seen it"
		}
		m.logf(t, "NETWORK router %s isn't one of profile %s's networks; %s", what, own, seen)
		m.eng.signal(t, watchRouter, condWrongNetwork, false, true, fmt.Sprintf("router %s isn't one of profile %s's networks; %s", what, own, seen))
	case !live.Wrong && m.network != nil && m.network.Wrong:
		m.logf(t, "NETWORK router %s is one of profile %s's networks", what, own)
	}
	m.network = &live
}

// addNetwork remembers the network the monitor sees now (from its status
// file) for profile, for `droptrace profile network add`.
func addNetwork(profile string) (knownNetwork, error) {
	p := findProfile(configRoot(), profile)
	if p == "" {
		return knownNetwork{}, fmt.Errorf("there's no profile called %s", profile)
	}
	active := activeProfile()
	acfg, _, err := LoadConfig(profileConfigPath(active))
	if err != nil {
		return knownNetwork{}, err
	}
	st, fresh := readStatus(acfg.LogDir)
	if st == nil || !fresh || st.Network == nil || st.Network.MAC == "" {
		return knownNetwork{}, fmt.Errorf("the service hasn't seen the router's MAC address yet (it checks once a minute while the router answers): try again in a minute")
	}
	cfg, _, err := LoadConfig(profileConfigPath(p))
	if err != nil {
		return knownNetwork{}, err
	}
	// The status file is the service user's: take only a real MAC and an IP
	// address from it, and a Wi-Fi name of at most 32 bytes (an SSID's limit).
	n := knownNetwork{MAC: normalMAC(st.Network.MAC), Learned: time.Now().Unix()}
	if ip := net.ParseIP(st.Network.Router); ip != nil {
		n.Router = ip.String()
	}
	if w := st.Network.Wifi; len(w) <= 32 && !strings.ContainsAny(w, "\r\n") {
		n.Wifi = w
	}
	if n.MAC == "" || n.Router == "" {
		return knownNetwork{}, fmt.Errorf("the service's status doesn't hold a usable router address")
	}
	nets := loadNetworks(cfg.LogDir)
	if hasNetwork(nets, n.MAC) {
		return n, nil
	}
	if err := os.MkdirAll(cfg.LogDir, 0o750); err != nil {
		return knownNetwork{}, err
	}
	if err := saveNetworks(cfg.LogDir, append(nets, n)); err != nil {
		return knownNetwork{}, err
	}
	fixServiceOwnership()
	return n, nil
}

// forgetNetworks clears a profile's networks: it learns the next one it's
// used on.
func forgetNetworks(profile string) error {
	p := findProfile(configRoot(), profile)
	if p == "" {
		return fmt.Errorf("there's no profile called %s", profile)
	}
	cfg, _, err := LoadConfig(profileConfigPath(p))
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(cfg.LogDir, networksFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
