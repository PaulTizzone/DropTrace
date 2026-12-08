package main

import (
	"fmt"
	"path/filepath"
	"strconv"
)

// The web page needs an inbound firewall rule on Windows. There's one rule,
// named firewallRule, for the service's own program and only WEB_PORT (and
// WEB_REDIRECT_PORT with HTTPS), on
// private and domain networks (never public ones). It
// follows WEB_PORT: install, the MSI and every settings change put it in step,
// and uninstall removes it. WEB_FIREWALL=off removes it and adds none.

const firewallRule = "DropTrace-web-page"

// syncFirewall makes the rule match the config: removed when the web page is
// off (or cfg is nil), otherwise (re)added for its port.
func syncFirewall(cfg *Config) error {
	hiddenCommand(sysTool("netsh.exe"), "advfirewall", "firewall", "delete", "rule", "name="+firewallRule).Run()
	if cfg == nil || cfg.WebPort == 0 {
		return nil
	}
	// The HTTPS page needs its certificate; this runs as an administrator,
	// who can save it where the service can read it.
	if _, err := ensureSelfSigned(cfg); err != nil {
		logWarn("making the web page's certificate failed: " + err.Error())
	}
	if !cfg.WebFirewall { // WEB_FIREWALL=off: the firewall is left to the administrator
		return nil
	}
	ports := strconv.Itoa(cfg.WebPort)
	if cfg.WebTLS && cfg.WebRedirect != 0 {
		ports += "," + strconv.Itoa(cfg.WebRedirect)
	}
	exe := filepath.Join(programDir(), progName+".exe")
	out, err := hiddenCommand(sysTool("netsh.exe"), "advfirewall", "firewall", "add", "rule", "name="+firewallRule,
		"dir=in", "action=allow", "protocol=TCP", "localport="+ports,
		"profile=private,domain", "program="+exe, "enable=yes").CombinedOutput()
	if err != nil {
		return fmt.Errorf("adding the firewall rule for the web page failed: %v %s", err, out)
	}
	return nil
}
