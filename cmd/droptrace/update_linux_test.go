//go:build linux

package main

import (
	"testing"
)

// The update keeps a service installed with --config on that config: it
// finds it in whichever definition install wrote.
func TestServiceConfigArgFound(t *testing.T) {
	const cfg = "/srv/droptrace/site-a/droptrace.conf"
	for name, text := range map[string]string{
		"systemd": systemdUnitText(" --config "+cfg, true),
		"sysv":    sysvScriptText("/usr/local/bin/droptrace", " --config "+cfg, true),
		"sysv su": sysvScriptText("/usr/local/bin/droptrace", " --config "+cfg, false),
		"runit":   "#!/bin/sh\nexec 2>&1\nexec chpst -u droptrace:droptrace /usr/local/lib/droptrace/droptrace-service service --config " + cfg + "\n",
	} {
		m := serviceConfigArg.FindStringSubmatch(text)
		if m == nil || m[1] != cfg {
			t.Errorf("%s: found %v, want %s", name, m, cfg)
		}
	}
	if m := serviceConfigArg.FindStringSubmatch(systemdUnitText("", true)); m != nil {
		t.Errorf("a service on the active profile was read as --config %s", m[1])
	}
}

func TestUpdateOptions(t *testing.T) {
	for _, bad := range [][]string{{"--check", "--yes"}, {"--check", "--reinstall"}, {"--force"}, {"now"}} {
		if code := cmdUpdate("", bad); code != 2 {
			t.Errorf("update %v: exit %d, want 2 (refused before going online)", bad, code)
		}
	}
}
