// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	releases "github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// SecurityUpdate raises EVENT_SECURITY_UPDATE when a newer release fixes a
// security issue (#147): once for each such release, remembered beside the
// logs across restarts. Only the process running the monitor calls it, after
// its own check, so the event's text never comes from a request. With
// UPDATE_CHECK off, whoever asked has the answer already.
func (m *Monitor) SecurityUpdate(t time.Time, info *releases.ReleaseInfo) {
	if !m.Cfg.UpdateCheck {
		return
	}
	m.Mu.Lock()
	defer m.Mu.Unlock()
	st := readAlertState(m.Cfg.LogDir)
	if !st.NeedsAlert(info, t) {
		return
	}
	text := info.SecurityAlert()
	m.Systemf(t, "SECURITY UPDATE %s", text)
	m.signal(t, config.WatchSystem, config.CondSecurityUpdate, false, true, text)
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := platform.WriteNewThenReplace(filepath.Join(m.Cfg.LogDir, config.UpdatesFile), append(b, '\n'), 0o640); err != nil {
		m.Systemf(t, "WARNING couldn't note that the security update was alerted, so the next start may alert again: %v", err)
	}
}

// readAlertState is what's been alerted. One that's missing, damaged or in
// another format counts as nothing alerted: an alert too many beats one
// missed.
func readAlertState(logDir string) releases.AlertState {
	var st releases.AlertState
	b, err := os.ReadFile(filepath.Join(logDir, config.UpdatesFile))
	if err != nil || json.Unmarshal(b, &st) != nil || st.Format != config.StateFormat {
		return releases.AlertState{}
	}
	return st
}

// UpdateCheckResult is a check's result as the system log tells it.
func UpdateCheckResult(asked bool, from string, info *releases.ReleaseInfo, err error) UpdateCheck {
	u := UpdateCheck{Asked: asked, From: from, Result: "current"}
	switch {
	case err != nil || info == nil:
		u.Result = "failed"
		return u
	case info.Newer():
		u.Result = "available"
		switch {
		case len(info.Fixes) > 0:
			u.Security = SecurityYes
		case info.FixesUnknown != nil:
			u.Security = SecurityUnknown
		}
	}
	u.Latest = info.Version
	return u
}
