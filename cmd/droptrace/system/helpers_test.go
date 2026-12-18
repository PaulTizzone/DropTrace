// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// profileEnv gives a test its own profiles folders, in user mode.
func profileEnv(t *testing.T) (cfgRoot, logs string) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("DT_CONFIG", "")
	t.Setenv("DT_LOG_DIR", "")
	os.Unsetenv("DT_CONFIG")
	os.Unsetenv("DT_LOG_DIR")
	return config.ConfigRoot(), config.LogRoot()
}
