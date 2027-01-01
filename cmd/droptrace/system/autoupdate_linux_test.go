// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The updater's units (#148) are ones systemd accepts, and run the installed
// program with the service's own config.
func TestUpdateUnits(t *testing.T) {
	text := updateServiceText(" --config /etc/other.conf")
	if !strings.Contains(text, "ExecStart="+platform.BinPath+" update --auto --config /etc/other.conf\n") {
		t.Errorf("the updater's command isn't right:\n%s", text)
	}
	analyze, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("no systemd-analyze here")
	}
	dir := t.TempDir()
	service, timer := filepath.Join(dir, "droptrace-update.service"), filepath.Join(dir, "droptrace-update.timer")
	// verify wants a program that's there.
	os.WriteFile(service, []byte(strings.Replace(text, platform.BinPath, "/bin/true", 1)), 0o644)
	os.WriteFile(timer, []byte(updateTimerText), 0o644)
	out, err := exec.Command(analyze, "verify", "--man=no", service, timer).CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "droptrace-update") {
			t.Errorf("systemd-analyze: %s", line)
		}
	}
	if err != nil {
		t.Logf("systemd-analyze verify: %v\n%s", err, out) // other units on this machine count too
	}
}
