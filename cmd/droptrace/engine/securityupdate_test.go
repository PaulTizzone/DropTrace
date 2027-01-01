// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	releases "github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// #147: a security update alerts once for each release that fixes something,
// across restarts, and only with UPDATE_CHECK on.
func TestSecurityUpdateAlertsOnce(t *testing.T) {
	old := about.Version
	about.Version = "v0.11.0-beta"
	t.Cleanup(func() { about.Version = old })
	profileEnv(t)
	path := config.ProfileConfigPath(config.DefaultProfile)
	config.SaveConfigSet(path, map[string]string{"UPDATE_CHECK": "on"}, true)
	now := time.Now()
	release := func(v, fix string) *releases.ReleaseInfo {
		r := &releases.ReleaseInfo{Version: v}
		if fix != "" {
			r.Fixes = []releases.SecurityFix{{Version: fix, Text: "What was wrong."}}
		}
		return r
	}
	alerts := 0
	start := func() *Monitor {
		m := startMonitor(t, path, now)
		m.Signal = func(_ time.Time, watch, cond string, on, once bool, detail string) {
			if watch != config.WatchSystem || cond != config.CondSecurityUpdate || on || !once || !strings.Contains(detail, "What was wrong.") {
				t.Errorf("signal %s %s %v %v %q", watch, cond, on, once, detail)
			}
			alerts++
		}
		return m
	}
	m := start()
	m.SecurityUpdate(now, release("v0.12.0-beta", ""))
	if alerts != 0 {
		t.Fatal("an ordinary update alerted")
	}
	m.SecurityUpdate(now, release("v0.12.0-beta", "v0.12.0-beta"))
	m.SecurityUpdate(now, release("v0.12.0-beta", "v0.12.0-beta"))
	m = start() // a restart
	m.SecurityUpdate(now, release("v0.12.0-beta", "v0.12.0-beta"))
	m.SecurityUpdate(now, release("v0.13.0-beta", "v0.12.0-beta"))
	if n := strings.Count(systemLog(t, m.Cfg.LogDir), "SECURITY UPDATE "); alerts != 1 || n != 1 {
		t.Fatalf("%d alerts and %d lines, want 1 of each", alerts, n)
	}
	m.SecurityUpdate(now, release("v0.14.0-beta", "v0.14.0-beta"))
	if alerts != 2 {
		t.Fatalf("%d alerts after another release with a fix, want 2", alerts)
	}

	// A damaged note alerts again rather than never.
	os.WriteFile(filepath.Join(m.Cfg.LogDir, config.UpdatesFile), []byte("{"), 0o600)
	m.SecurityUpdate(now, release("v0.14.0-beta", "v0.14.0-beta"))
	if alerts != 3 {
		t.Fatalf("%d alerts after a damaged note, want 3", alerts)
	}

	// Off: a check someone asked for answers them, and raises nothing.
	m.Cfg.UpdateCheck = false
	m.SecurityUpdate(now, release("v0.15.0-beta", "v0.15.0-beta"))
	if alerts != 3 {
		t.Fatal("alerted with UPDATE_CHECK off")
	}
}

func TestUpdateCheckResult(t *testing.T) {
	old := about.Version
	about.Version = "v0.11.0-beta"
	t.Cleanup(func() { about.Version = old })
	newer := &releases.ReleaseInfo{Version: "v0.12.0-beta"}
	fix := &releases.ReleaseInfo{Version: "v0.12.0-beta", Fixes: []releases.SecurityFix{{Version: "v0.12.0-beta"}}}
	unknown := &releases.ReleaseInfo{Version: "v0.12.0-beta", FixesUnknown: errors.New("no file")}
	for _, c := range []struct {
		info *releases.ReleaseInfo
		err  error
		want string
	}{
		{nil, errors.New("no answer"), "failed: GitHub couldn't be asked"},
		{&releases.ReleaseInfo{Version: "v0.11.0-beta"}, nil, "up to date (running v0.11.0-beta)"},
		{newer, nil, "v0.12.0-beta is available (running v0.11.0-beta)"},
		{fix, nil, "v0.12.0-beta is available (running v0.11.0-beta), a security update"},
		{unknown, nil, "v0.12.0-beta is available (running v0.11.0-beta); whether it fixes a security issue couldn't be checked"},
	} {
		u := UpdateCheckResult(false, UpdateFromService, c.info, c.err)
		if got := UpdateCheckLine(u, about.Version); got != "UPDATE CHECK (automatic, by the service): "+c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
