// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The web page's ports in a Linux firewall. With WEB_FIREWALL on (off by
// default), install, `set`, the desktop app's Settings and `profile use` open
// WEB_PORT (and WEB_REDIRECT_PORT with HTTPS) in firewalld, or in ufw when it's
// active, and close them again when the page moves or goes off; uninstall
// closes them. Plain nftables or iptables are never changed: their rules
// don't survive a restart without a distro's own way of saving them, so
// DropTrace prints the exact commands instead (manualFirewall, #38).
//
// Unlike Windows, these firewalls can't label a rule as DropTrace's, so the
// ports DropTrace opened are listed in <config root>/firewall ("firewalld
// 443/tcp"), and only those are ever closed. A port that was already open
// isn't listed, so DropTrace never closes what someone else opened.

// Variables so the tests can use a temporary folder and run without root.
var (
	FirewallStatePath = func() string { return filepath.Join(config.ConfigRoot(), "firewall") }
	FirewallAllowed   = func() bool { return !platform.UserMode() && os.Geteuid() == 0 }
)

// firewallTool finds a firewall DropTrace can manage: "firewalld" when it's
// running, "ufw" when it's active, otherwise "".
func firewallTool() string {
	if p, err := exec.LookPath("firewall-cmd"); err == nil {
		if out, err := exec.Command(p, "--state").Output(); err == nil && strings.TrimSpace(string(out)) == "running" { // #nosec G204 -- firewall-cmd found on PATH as root, fixed arguments
			return "firewalld"
		}
	}
	if p, err := exec.LookPath("ufw"); err == nil {
		if out, err := exec.Command(p, "status").Output(); err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "Status: active") { // #nosec G204 -- ufw found on PATH as root, fixed arguments
			return "ufw"
		}
	}
	return ""
}

// ReadFirewallState is the ports DropTrace opened, as "tool port/tcp" lines.
func ReadFirewallState() map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(FirewallStatePath())
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) == 2 && (f[0] == "firewalld" || f[0] == "ufw") && strings.HasSuffix(f[1], "/tcp") {
			out[f[0]+" "+f[1]] = true
		}
	}
	return out
}

func writeFirewallState(s map[string]bool) error {
	if len(s) == 0 {
		err := os.Remove(FirewallStatePath())
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var lines []string
	for k := range s {
		lines = append(lines, k)
	}
	sort.Strings(lines)
	text := "# The firewall ports DropTrace opened for its web page (WEB_FIREWALL), which it\n# closes again when they're no longer needed. Don't change this file.\n" + strings.Join(lines, "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(FirewallStatePath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(FirewallStatePath(), []byte(text), 0o644)
}

// firewallPorts is what the config needs open: nothing when the page is off
// or WEB_FIREWALL is off (or cfg is nil, for uninstall).
func firewallPorts(cfg *config.Config) []string {
	if cfg == nil || cfg.WebPort == 0 || !cfg.WebFirewall {
		return nil
	}
	ports := []string{strconv.Itoa(cfg.WebPort) + "/tcp"}
	if cfg.WebTLS && cfg.WebRedirect != 0 {
		ports = append(ports, strconv.Itoa(cfg.WebRedirect)+"/tcp")
	}
	return ports
}

// portOpen says whether the firewall already lets port in, by DropTrace or not.
func portOpen(tool, port string) bool {
	switch tool {
	case "firewalld":
		if exec.Command("firewall-cmd", "--permanent", "--query-port="+port).Run() == nil { // #nosec G204 -- a port built from a checked number, no shell
			return true
		}
		svc := map[string]string{"443/tcp": "https", "80/tcp": "http"}[port]
		return svc != "" && exec.Command("firewall-cmd", "--permanent", "--query-service="+svc).Run() == nil
	case "ufw":
		out, err := exec.Command("ufw", "status").Output()
		if err != nil {
			return false
		}
		num := strings.TrimSuffix(port, "/tcp")
		for _, l := range strings.Split(string(out), "\n") {
			f := strings.Fields(l)
			if len(f) >= 2 && (f[0] == port || f[0] == num) && f[1] == "ALLOW" {
				return true
			}
		}
	}
	return false
}

func openPort(tool, port string) error {
	var out []byte
	var err error
	switch tool {
	case "firewalld":
		// The saved rule, then the running firewall, so no reload is needed
		// (a reload would drop other people's runtime-only rules).
		if out, err = exec.Command("firewall-cmd", "--permanent", "--add-port="+port).CombinedOutput(); err == nil { // #nosec G204 -- a port built from a checked number, no shell
			out, err = exec.Command("firewall-cmd", "--add-port="+port).CombinedOutput() // #nosec G204 -- a port built from a checked number, no shell
		}
	case "ufw":
		out, err = exec.Command("ufw", "allow", port, "comment", "DropTrace web page").CombinedOutput() // #nosec G204 -- a port built from a checked number, no shell
	}
	if err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func closePort(tool, port string) error {
	var out []byte
	var err error
	switch tool {
	case "firewalld":
		if out, err = exec.Command("firewall-cmd", "--permanent", "--remove-port="+port).CombinedOutput(); err == nil { // #nosec G204 -- a port built from a checked number, no shell
			out, err = exec.Command("firewall-cmd", "--remove-port="+port).CombinedOutput() // #nosec G204 -- a port built from a checked number, no shell
		}
	case "ufw":
		out, err = exec.Command("ufw", "delete", "allow", port).CombinedOutput() // #nosec G204 -- a port built from a checked number, no shell
	}
	if err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// SyncFirewall puts the firewall in step with the config (nil closes
// everything DropTrace opened). It returns what it did, for install to show,
// and an error when a change failed. Not in user mode (the Flatpak), which
// has no web page or root.
func SyncFirewall(cfg *config.Config) ([]string, error) {
	if !FirewallAllowed() {
		return nil, nil
	}
	state := ReadFirewallState()
	want := firewallPorts(cfg)
	if len(state) == 0 && len(want) == 0 {
		return nil, nil
	}
	tool := firewallTool()
	var did, failed []string
	// Close what DropTrace opened and no longer needs (in this firewall or one
	// that's since been turned off: those lines are just forgotten).
	for k := range state {
		t, port, _ := strings.Cut(k, " ")
		needed := false
		for _, w := range want {
			needed = needed || (t == tool && port == w)
		}
		if needed {
			continue
		}
		if t == tool {
			if err := closePort(t, port); err != nil {
				failed = append(failed, "closing "+port+": "+err.Error())
				continue
			}
			did = append(did, "Closed port "+port+" in "+t)
		}
		delete(state, k)
	}
	if tool != "" {
		for _, port := range want {
			if state[tool+" "+port] || portOpen(tool, port) {
				continue
			}
			if err := openPort(tool, port); err != nil {
				failed = append(failed, "opening "+port+": "+err.Error())
				continue
			}
			state[tool+" "+port] = true
			did = append(did, "Opened port "+port+" in "+tool+" for the web page")
		}
	}
	if tool == "" && len(want) > 0 {
		did = append(did, manualFirewall(want)...)
	}
	if err := writeFirewallState(state); err != nil {
		failed = append(failed, "saving "+FirewallStatePath()+": "+err.Error())
	}
	if len(failed) > 0 {
		return did, fmt.Errorf("the firewall for the web page: %s", strings.Join(failed, "; "))
	}
	return did, nil
}

// manualFirewall is what to tell the administrator when neither firewalld nor
// ufw is running: the exact commands for the nftables or iptables rules
// found, or that no rules were found. ports are "443/tcp" and so on.
func manualFirewall(ports []string) []string {
	var nums []string
	for _, p := range ports {
		nums = append(nums, strings.TrimSuffix(p, "/tcp"))
	}
	list := strings.Join(nums, ", ")
	if family, table, chain, ok := nftInputChain(); ok {
		out := []string{
			"No firewalld or ufw here, but nftables has an input chain (" + family + " " + table + " " + chain + "), and DropTrace doesn't change nftables. To let the web page in, run as root:",
			"  nft insert rule " + family + " " + table + " " + chain + " tcp dport { " + list + " } accept",
		}
		return append(out, nftSaveHint())
	}
	if iptablesFilters() {
		ports := strings.Join(nums, ",")
		out := []string{
			"No firewalld or ufw here, but iptables has INPUT rules, and DropTrace doesn't change iptables. To let the web page in, run as root:",
			"  iptables -I INPUT -p tcp -m multiport --dports " + ports + " -j ACCEPT",
		}
		if _, err := exec.LookPath("ip6tables"); err == nil {
			out = append(out, "  ip6tables -I INPUT -p tcp -m multiport --dports "+ports+" -j ACCEPT")
		}
		return append(out, iptablesSaveHint())
	}
	return []string{"No firewalld, ufw, nftables or iptables rules were found, so nothing here blocks the web page's ports (" + list + "/tcp). A firewall elsewhere (the router, a cloud provider) may still need them opened."}
}

// nftInputChain finds the first nftables chain hooked to input, from
// `nft -j list chains`.
func nftInputChain() (family, table, chain string, ok bool) {
	p, err := exec.LookPath("nft")
	if err != nil {
		return
	}
	b, err := exec.Command(p, "-j", "list", "chains").Output() // #nosec G204 -- nft found on PATH as root, fixed arguments
	if err != nil {
		return
	}
	var doc struct {
		Nftables []map[string]json.RawMessage `json:"nftables"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return
	}
	for _, item := range doc.Nftables {
		raw, found := item["chain"]
		if !found {
			continue
		}
		var c struct{ Family, Table, Name, Hook, Type string }
		if json.Unmarshal(raw, &c) == nil && c.Hook == "input" && (c.Type == "" || c.Type == "filter") {
			return c.Family, c.Table, c.Name, true
		}
	}
	return
}

// iptablesFilters says whether iptables' INPUT chain does anything: a rule,
// or a policy other than ACCEPT.
func iptablesFilters() bool {
	p, err := exec.LookPath("iptables")
	if err != nil {
		return false
	}
	b, err := exec.Command(p, "-S", "INPUT").Output() // #nosec G204 -- iptables found on PATH as root, fixed arguments
	if err != nil {
		return false
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" && l != "-P INPUT ACCEPT" {
			return true
		}
	}
	return false
}

func nftSaveHint() string {
	for _, f := range []string{"/etc/sysconfig/nftables.conf", "/etc/nftables.conf", "/etc/nftables.nft"} {
		if _, err := os.Stat(f); err == nil {
			return "That lasts until a restart. To keep it, add the same rule to the chain in " + f + " (loaded at boot by nftables.service), or save everything with: nft list ruleset > " + f
		}
	}
	return "That lasts until a restart. To keep it, add it to the file your system loads its nftables rules from at boot."
}

func iptablesSaveHint() string {
	has := func(name string) bool { _, err := exec.LookPath(name); return err == nil }
	switch {
	case has("netfilter-persistent"):
		return "That lasts until a restart. To keep it: netfilter-persistent save"
	case fileExists("/etc/sysconfig/iptables"):
		return "That lasts until a restart. To keep it: iptables-save > /etc/sysconfig/iptables (and ip6tables-save > /etc/sysconfig/ip6tables)"
	case fileExists("/etc/init.d/iptables") && has("rc-service"):
		return "That lasts until a restart. To keep it: rc-service iptables save (and rc-service ip6tables save)"
	case fileExists("/etc/iptables"):
		return "That lasts until a restart. To keep it: iptables-save > /etc/iptables/rules.v4 (and ip6tables-save > /etc/iptables/rules.v6)"
	}
	return "That lasts until a restart. To keep it, save the rules the way your distribution does (for example the iptables-persistent package on Debian and Ubuntu, or iptables-services on RHEL)."
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
