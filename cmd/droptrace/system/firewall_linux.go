package system

import (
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
// closes them. Other firewalls (plain nftables or iptables) are left alone.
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
		if out, err := exec.Command(p, "--state").Output(); err == nil && strings.TrimSpace(string(out)) == "running" {
			return "firewalld"
		}
	}
	if p, err := exec.LookPath("ufw"); err == nil {
		if out, err := exec.Command(p, "status").Output(); err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "Status: active") {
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
		if exec.Command("firewall-cmd", "--permanent", "--query-port="+port).Run() == nil {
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
		if out, err = exec.Command("firewall-cmd", "--permanent", "--add-port="+port).CombinedOutput(); err == nil {
			out, err = exec.Command("firewall-cmd", "--add-port="+port).CombinedOutput()
		}
	case "ufw":
		out, err = exec.Command("ufw", "allow", port, "comment", "DropTrace web page").CombinedOutput()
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
		if out, err = exec.Command("firewall-cmd", "--permanent", "--remove-port="+port).CombinedOutput(); err == nil {
			out, err = exec.Command("firewall-cmd", "--remove-port="+port).CombinedOutput()
		}
	case "ufw":
		out, err = exec.Command("ufw", "delete", "allow", port).CombinedOutput()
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
	if err := writeFirewallState(state); err != nil {
		failed = append(failed, "saving "+FirewallStatePath()+": "+err.Error())
	}
	if len(failed) > 0 {
		return did, fmt.Errorf("the firewall for the web page: %s", strings.Join(failed, "; "))
	}
	return did, nil
}
