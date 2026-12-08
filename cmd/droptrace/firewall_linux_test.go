package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeFirewalld puts a firewall-cmd on PATH that keeps its open ports in a
// file and logs every call, with some ports open before DropTrace starts.
func fakeFirewalld(t *testing.T, preOpen ...string) (calls func() string) {
	t.Helper()
	dir := t.TempDir()
	ports := filepath.Join(dir, "ports")
	log := filepath.Join(dir, "calls")
	os.WriteFile(ports, []byte(strings.Join(preOpen, "\n")+"\n"), 0o644)
	script := `#!/bin/sh
echo "$*" >> '` + log + `'
case "$1" in
--state) echo running; exit 0 ;;
--permanent) shift ;;
*) exit 0 ;; # the runtime copy of a change
esac
case "$1" in
--query-port=*) grep -qx "${1#--query-port=}" '` + ports + `' ;;
--query-service=*) exit 1 ;;
--add-port=*) echo "${1#--add-port=}" >> '` + ports + `' ;;
--remove-port=*) grep -vx "${1#--remove-port=}" '` + ports + `' > '` + ports + `.new'; mv '` + ports + `.new' '` + ports + `' ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "firewall-cmd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	state := filepath.Join(t.TempDir(), "firewall")
	oldPath, oldAllowed := firewallStatePath, firewallAllowed
	firewallStatePath = func() string { return state }
	firewallAllowed = func() bool { return true }
	t.Cleanup(func() { firewallStatePath, firewallAllowed = oldPath, oldAllowed })
	return func() string { b, _ := os.ReadFile(log); return string(b) }
}

func TestFirewallOpensMovesAndClosesOnlyItsOwnPorts(t *testing.T) {
	calls := fakeFirewalld(t, "80/tcp") // someone already opened 80
	cfg := &Config{WebPort: 443, WebTLS: true, WebRedirect: 80, WebFirewall: true}

	did, err := syncFirewall(cfg)
	if err != nil || len(did) != 1 || !strings.Contains(did[0], "443/tcp") {
		t.Fatalf("install: did %v, err %v", did, err)
	}
	if !readFirewallState()["firewalld 443/tcp"] || readFirewallState()["firewalld 80/tcp"] {
		t.Fatalf("state should list 443 only: %v", readFirewallState())
	}
	// Running again changes nothing.
	if did, _ := syncFirewall(cfg); len(did) != 0 {
		t.Fatalf("second sync did %v", did)
	}
	// The page moves to 8443: 443 closed, 8443 opened, 80 still not ours.
	cfg.WebPort = 8443
	did, err = syncFirewall(cfg)
	if err != nil || len(did) != 2 {
		t.Fatalf("move: did %v, err %v", did, err)
	}
	// Uninstall closes 8443 only.
	if _, err := syncFirewall(nil); err != nil {
		t.Fatal(err)
	}
	log := calls()
	if strings.Contains(log, "--remove-port=80/tcp") {
		t.Fatalf("closed a port it didn't open:\n%s", log)
	}
	if !strings.Contains(log, "--permanent --remove-port=8443/tcp") || !strings.Contains(log, "--permanent --remove-port=443/tcp") {
		t.Fatalf("didn't close its own ports:\n%s", log)
	}
	if _, err := os.Stat(firewallStatePath()); !os.IsNotExist(err) {
		t.Fatalf("state file left behind: %v", err)
	}
}

func TestFirewallOff(t *testing.T) {
	calls := fakeFirewalld(t)
	cfg := &Config{WebPort: 443, WebTLS: true, WebRedirect: 80, WebFirewall: true}
	syncFirewall(cfg)
	cfg.WebFirewall = false // set WEB_FIREWALL=off later: what it opened is closed
	if _, err := syncFirewall(cfg); err != nil {
		t.Fatal(err)
	}
	if len(readFirewallState()) != 0 || !strings.Contains(calls(), "--remove-port=80/tcp") {
		t.Fatalf("WEB_FIREWALL=off should close its ports: %v\n%s", readFirewallState(), calls())
	}
	// Installed with --no-firewall: nothing touched at all.
	before := calls()
	syncFirewall(cfg)
	if calls() != before {
		t.Fatalf("touched the firewall with WEB_FIREWALL=off and nothing to close:\n%s", calls())
	}
}

func TestNoFirewallFlag(t *testing.T) {
	o := map[string]string{}
	installFlags(filepath.Join(t.TempDir(), "droptrace.conf"), []string{"--server", "--no-firewall"}, o)
	if o["WEB_FIREWALL"] != "off" || o["WEB_PORT"] != "443" {
		t.Fatalf("got %v", o)
	}
}
