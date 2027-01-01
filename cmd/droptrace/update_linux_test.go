// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"os"
	"path/filepath"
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
		"openrc":  openrcScriptText("/usr/local/lib/droptrace/droptrace-service", " --config "+cfg, true),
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

// From the desktop app's Install update the updater runs under pkexec; the
// downloaded program mustn't see PKEXEC_UID, or its pkexec guard refuses
// even "version" and the update fails.
func TestNewProgramWithoutPkexec(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "droptrace-new")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n[ -z \"$PKEXEC_UID$SUDO_USER\" ]\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PKEXEC_UID", "1001")
	t.Setenv("SUDO_USER", "someone")
	if _, err := newRuns(bin); err != nil {
		t.Errorf("the new program saw pkexec's variables: %v", err)
	}
	if err := runNew(bin); err != nil {
		t.Errorf("runNew passed on pkexec's variables: %v", err)
	}
}
