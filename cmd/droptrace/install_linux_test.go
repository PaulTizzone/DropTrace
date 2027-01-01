// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// supervise-daemon opens the output log as the service's user, so the script
// makes it first (#189); as root it needs no help.
func TestOpenrcMakesItsLog(t *testing.T) {
	asUser := openrcScriptText("/usr/local/lib/droptrace/droptrace-service", "", true)
	for _, want := range []string{
		"command_user=\"droptrace:droptrace\"\n",
		"output_log=\"" + platform.ServiceLog + "\"\n",
		"\nstart_pre() {\n\tcheckpath -f -o droptrace:droptrace -m 0640 \"$output_log\"\n}\n",
	} {
		if !strings.Contains(asUser, want) {
			t.Errorf("the OpenRC script has no %q:\n%s", want, asUser)
		}
	}
	if root := openrcScriptText("/usr/local/bin/droptrace", "", false); strings.Contains(root, "command_user") || strings.Contains(root, "start_pre") {
		t.Errorf("the OpenRC script for root has the user's parts:\n%s", root)
	}
}

// An install says it's running only when this version is recording, started
// by this install.
func TestWaitRecording(t *testing.T) {
	now := time.Now()
	good := engine.StatusSnapshot{Version: about.Version, Now: now.Unix(), Started: now.Unix()}
	oldVersion, before, stopped := good, good, good
	oldVersion.Version = "v0.0.1"
	before.Started -= 3600
	stopped.Stopped = true
	for name, c := range map[string]struct {
		st   *engine.StatusSnapshot
		want bool
	}{
		"no status":       {nil, false},
		"recording":       {&good, true},
		"another version": {&oldVersion, false},
		"from before":     {&before, false},
		"stopped again":   {&stopped, false},
	} {
		dir := t.TempDir()
		if c.st != nil {
			if err := engine.WriteStatus(engine.StatusPath(dir), *c.st); err != nil {
				t.Fatal(err)
			}
		}
		if got := waitRecording(dir, now, 0); got != c.want {
			t.Errorf("%s: recording %v, want %v", name, got, c.want)
		}
	}
}

func TestNotRecordingSaysWhereToLook(t *testing.T) {
	for initSys, want := range map[string]string{"systemd": "journalctl -u droptrace", "openrc": platform.ServiceLog, "sysv": platform.ServiceLog, "runit": "droptrace check"} {
		if got := notRecordingText(initSys); !strings.Contains(got, want) || !strings.Contains(got, "droptrace status") {
			t.Errorf("%s: %q doesn't name %s", initSys, got, want)
		}
	}
}
