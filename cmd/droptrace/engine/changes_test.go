// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// systemLog is everything in the system logs, oldest day first: a test that
// writes an hour back runs into yesterday's file just after midnight.
func systemLog(t *testing.T, logDir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(logDir, logstore.FilePrefix+"*"+logstore.SystemExt))
	var s strings.Builder
	for _, f := range files {
		b, _ := os.ReadFile(f)
		s.Write(b)
	}
	return s.String()
}

func startMonitor(t *testing.T, path string, now time.Time) *Monitor {
	t.Helper()
	cfg, _, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(cfg.LogDir, 0o750)
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := &Monitor{Cfg: cfg, Store: store, ClockOK: -1, linkDown: map[string]bool{}}
	m.logChanges(now)
	return m
}

// #48: each start compares the settings and version with the last run's.
func TestLogChanges(t *testing.T) {
	profileEnv(t)
	path := config.ProfileConfigPath(config.DefaultProfile)
	if err := config.SaveConfigSet(path, nil, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)

	// The first run has nothing to compare with.
	m := startMonitor(t, path, now)
	if s := systemLog(t, m.Cfg.LogDir); strings.Contains(s, "CHANGED") || strings.Contains(s, "UPDATED") {
		t.Fatalf("the first run wrote a change:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(m.Cfg.LogDir, config.SettingsRecordFile)); err != nil {
		t.Fatal("no .settings.json:", err)
	}

	// Saved through DropTrace: how and by whom, and a secret never shown.
	if err := config.ApplySettingsNoted(path, map[string]string{"KEEP_DAYS": "60", "ALERT_1_URL": "https://ntfy.sh/very-secret-topic"}, config.ChangeSettings); err != nil {
		t.Fatal(err)
	}
	m = startMonitor(t, path, now.Add(time.Minute))
	s := systemLog(t, m.Cfg.LogDir)
	for _, want := range []string{"SETTINGS CHANGED since the last start (saved from the desktop app's Settings page", "KEEP_DAYS: 90 → 60", "ALERT_1_URL: set (a secret: not shown)"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "very-secret-topic") {
		t.Fatalf("a secret reached the system log:\n%s", s)
	}
	b, _ := os.ReadFile(filepath.Join(m.Cfg.LogDir, config.SettingsRecordFile))
	if strings.Contains(string(b), "very-secret-topic") {
		t.Fatal("a secret reached .settings.json")
	}

	// Edited by hand: no note, so it says so.
	if err := config.SaveConfigSet(path, map[string]string{"PING_EVERY": "2"}, false); err != nil {
		t.Fatal(err)
	}
	m = startMonitor(t, path, now.Add(2*time.Minute))
	s = systemLog(t, m.Cfg.LogDir)
	if !strings.Contains(s, "PING_EVERY: 1 → 2") || !strings.Contains(s, "not saved through DropTrace") {
		t.Fatalf("a change with no note isn't logged as such:\n%s", s)
	}

	// Nothing changed: nothing written.
	before := strings.Count(systemLog(t, m.Cfg.LogDir), "SETTINGS CHANGED")
	m = startMonitor(t, path, now.Add(3*time.Minute))
	if n := strings.Count(systemLog(t, m.Cfg.LogDir), "SETTINGS CHANGED"); n != before {
		t.Fatalf("an unchanged start wrote a change")
	}
}

func TestChangeLines(t *testing.T) {
	at := time.Date(2026, 12, 11, 9, 58, 0, 0, time.Local)
	prev := &settingsRecord{Version: "v0.4.0-beta", Started: at.Add(-time.Hour).Unix(),
		Settings: map[string]string{"TARGETS": "1.1.1.1 Cloudflare", "OLD_KEY": "x"},
		Secrets:  map[string]bool{"ALERT_1_URL": true, "WEB_PASSWORD_HASH": true}, SecretsFile: &fileStamp{Size: 10, Mod: 1}}
	cur := &settingsRecord{Version: "v0.4.1-beta",
		Settings: map[string]string{"TARGETS": "1.1.1.1 Cloudflare, 9.9.9.9 Quad9", "NEW_KEY": ""},
		Secrets:  map[string]bool{"ALERT_1_URL": true, "WEB_PASSWORD_HASH": false}, SecretsFile: &fileStamp{Size: 12, Mod: 2}}
	notes := []config.ChangeNote{
		{At: at.Unix(), How: config.ChangeUpdate, By: "paul"},
		{At: at.Unix(), How: config.ChangeInstall, By: "SYSTEM"},
		{At: at.Unix(), How: config.ChangeCommand, By: "root", Keys: []string{"ALERT_1_URL", "WEB_PASSWORD_HASH"}},
	}
	got := strings.Join(changeLines(prev, cur, notes), "\n")
	for _, want := range []string{
		"saved from the command line by root at 2026-12-11 09:58",
		"not saved through DropTrace", // TARGETS has no note
		`TARGETS: "1.1.1.1 Cloudflare" → "1.1.1.1 Cloudflare, 9.9.9.9 Quad9"`,
		"NEW_KEY: (empty) (new in this version)",
		"OLD_KEY: was x (no longer a setting)",
		"ALERT_1_URL: changed (a secret: not shown)",
		"WEB_PASSWORD_HASH: cleared",
		"UPDATED DropTrace v0.4.0-beta → v0.4.1-beta (installed by DropTrace's updater by paul at 2026-12-11 09:58)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	if !strings.Contains(got, "DropTrace's version changed: v0.4.0-beta → v0.4.1-beta") {
		t.Errorf("new and dropped settings don't name the version change:\n%s", got)
	}

	// An update that only brings a new setting (#88): the version explains it,
	// not an edit.
	got = strings.Join(changeLines(&settingsRecord{Version: "v0.5.1-beta", Settings: map[string]string{"A": "1"}},
		&settingsRecord{Version: "v0.6.0-beta", Settings: map[string]string{"A": "1", "WEB_SETTINGS": "on"}}, nil), "\n")
	if !strings.Contains(got, "SETTINGS CHANGED since the last start (DropTrace's version changed: v0.5.1-beta → v0.6.0-beta):\n  WEB_SETTINGS: on (new in this version)") ||
		strings.Contains(got, "not saved through DropTrace") {
		t.Errorf("a setting new in the version:\n%s", got)
	}

	// secrets.conf changed with no note: it says the file changed, not which.
	got = strings.Join(changeLines(prev, &settingsRecord{Version: prev.Version, Settings: prev.Settings,
		Secrets: prev.Secrets, SecretsFile: &fileStamp{Size: 11, Mod: 3}}, nil), "\n")
	if !strings.Contains(got, "secrets.conf changed (its values aren't shown)") || strings.Contains(got, "ALERT_1_URL") {
		t.Errorf("an unnoted secrets.conf change:\n%s", got)
	}

	// Removed settings' lines taken out (#107): nothing that runs changed, so
	// only the save's note names them.
	same := &settingsRecord{Version: prev.Version, Settings: prev.Settings, Secrets: prev.Secrets, SecretsFile: prev.SecretsFile}
	got = strings.Join(changeLines(prev, same, []config.ChangeNote{{At: at.Unix(), How: config.ChangeWeb, By: "tester", Keys: []string{"DROP_AFTER", "TARGET"}}}), "\n")
	if !strings.Contains(got, "SETTINGS CHANGED since the last start (saved from the web page by tester at 2026-12-11 09:58):\n  DROP_AFTER: its line was taken out (no longer a setting)\n  TARGET: its line was taken out") {
		t.Errorf("removed settings taken out:\n%s", got)
	}

	// An earlier version says so; the installer's note says how.
	got = strings.Join(changeLines(cur, &settingsRecord{Version: "v0.4.0-beta", Settings: cur.Settings, Secrets: cur.Secrets, SecretsFile: cur.SecretsFile},
		[]config.ChangeNote{{At: at.Unix(), How: config.ChangeInstall, By: "root"}}), "\n")
	if !strings.Contains(got, "UPDATED DropTrace v0.4.1-beta → v0.4.0-beta, an earlier version (installed by the installer by root at 2026-12-11 09:58)") {
		t.Errorf("a downgrade:\n%s", got)
	}
}

func TestUpdateOutcomeLines(t *testing.T) {
	at := time.Date(2026, 12, 11, 9, 58, 0, 0, time.Local)
	rec := func(v string) *settingsRecord {
		return &settingsRecord{Version: v, Started: at.Add(-time.Hour).Unix(), Settings: map[string]string{}, Secrets: map[string]bool{}}
	}
	update := func(from, to string) config.ChangeNote {
		return config.ChangeNote{At: at.Unix(), How: config.ChangeUpdate, By: "paul", Version: "v0.5.0-beta", From: from, To: to}
	}
	inner := config.ChangeNote{At: at.Unix(), How: config.ChangeUpdate, By: "root", Version: "v0.5.1-beta"} // the new program's install --update
	for _, tc := range []struct {
		name      string
		prev, cur string
		notes     []config.ChangeNote
		want      string
	}{
		{"from the app", "v0.5.0-beta", "v0.5.1-beta", []config.ChangeNote{update(config.UpdateFromApp, "v0.5.1-beta"), inner},
			"UPDATED DropTrace v0.5.0-beta → v0.5.1-beta (from the desktop app's Install update by paul at 2026-12-11 09:58)"},
		{"from the command line", "v0.5.0-beta", "v0.5.1-beta", []config.ChangeNote{update(config.UpdateFromCommand, "v0.5.1-beta"), inner},
			"UPDATED DropTrace v0.5.0-beta → v0.5.1-beta (from the command line (droptrace update) by paul at 2026-12-11 09:58)"},
		{"an earlier version's updater", "v0.5.0-beta", "v0.5.1-beta", []config.ChangeNote{inner},
			"UPDATED DropTrace v0.5.0-beta → v0.5.1-beta (installed by DropTrace's updater by root at 2026-12-11 09:58)"},
		{"a reinstall", "v0.5.0-beta", "v0.5.0-beta", []config.ChangeNote{update(config.UpdateFromCommand, "v0.5.0-beta")},
			"REINSTALLED DropTrace v0.5.0-beta (from the command line (droptrace update) by paul at 2026-12-11 09:58)"},
		{"didn't install", "v0.5.0-beta", "v0.5.0-beta", []config.ChangeNote{update(config.UpdateFromApp, "v0.5.1-beta")},
			"UPDATE FAILED DropTrace v0.5.0-beta → v0.5.1-beta (from the desktop app's Install update by paul at 2026-12-11 09:58): DropTrace started again on v0.5.0-beta"},
		{"its failure already logged", "v0.5.0-beta", "v0.5.0-beta", []config.ChangeNote{func() config.ChangeNote {
			n := update(config.UpdateFromCommand, "v0.5.1-beta")
			n.Reported = true
			return n
		}()}, ""},
		{"a plain restart", "v0.5.0-beta", "v0.5.0-beta", nil, ""},
	} {
		got := strings.Join(changeLines(rec(tc.prev), rec(tc.cur), tc.notes), "\n")
		if got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func TestUpdateStepRequests(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"update_step":{"step":"started","from":"app","to":"v0.5.1-beta"}}`, true},
		{`{"update_step":{"step":"cancelled","from":"app","to":"v0.5.1-beta"}}`, true},
		{`{"update_step":{"step":"failed","from":"command","to":"v0.5.1-beta","reason":"download"}}`, true},
		{`{"update_step":{"step":"failed","from":"command","to":"v0.5.1-beta"}}`, false},
		{`{"update_step":{"step":"failed","from":"command","to":"v0.5.1-beta","reason":"made up"}}`, false},
		{`{"update_step":{"step":"started","from":"app","to":"v0.5.1-beta","reason":"download"}}`, false},
		{`{"update_step":{"step":"started","from":"elsewhere","to":"v0.5.1-beta"}}`, false},
		{`{"update_step":{"step":"started","from":"app","to":"v0.5.1 and some text"}}`, false},
		{`{"update_step":{"step":"hacked","from":"app","to":"v0.5.1-beta"}}`, false},
		{`{"test":"quick","update_step":{"step":"started","from":"app","to":"v0.5.1-beta"}}`, false},
		{`{"update":{"result":"failed"},"update_step":{"step":"started","from":"app","to":"v0.5.1-beta"}}`, false},
	} {
		_, err := ParseSpeedRequest([]byte(tc.body))
		if (err == nil) != tc.ok {
			t.Errorf("%s: ok=%v, err %v", tc.body, tc.ok, err)
		}
	}
	for u, want := range map[UpdateStep]string{
		{Step: UpdateStarted, From: UpdateFromApp, To: "v0.5.1-beta"}:                     "UPDATE STARTED DropTrace v0.5.0-beta → v0.5.1-beta (from the desktop app's Install update)",
		{Step: UpdateStarted, From: UpdateFromCommand, To: "v0.5.0-beta"}:                 "UPDATE STARTED reinstalling DropTrace v0.5.0-beta (from the command line)",
		{Step: UpdateCancelled, From: UpdateFromApp, To: "v0.5.1-beta"}:                   "UPDATE CANCELLED DropTrace v0.5.0-beta → v0.5.1-beta (from the desktop app's Install update): the administrator prompt was cancelled; nothing was changed",
		{Step: UpdateFailed, From: UpdateFromCommand, To: "v0.5.1-beta", Reason: "check"}: "UPDATE FAILED DropTrace v0.5.0-beta → v0.5.1-beta (from the command line): the download didn't pass its check against the release's signed SHA256SUMS; nothing was changed",
	} {
		if got := UpdateStepLine(u, "v0.5.0-beta"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	// At most a few a minute are logged.
	profileEnv(t)
	path := config.ProfileConfigPath(config.DefaultProfile)
	config.SaveConfigSet(path, nil, true)
	m := startMonitor(t, path, time.Now())
	now := time.Now()
	for i := 0; i < maxUpdateSteps+3; i++ {
		m.UpdateStepped(now.Add(time.Duration(i)*time.Second), UpdateStep{Step: UpdateStarted, From: UpdateFromApp, To: "v9.0.0"})
	}
	m.UpdateStepped(now.Add(61*time.Second), UpdateStep{Step: UpdateStarted, From: UpdateFromApp, To: "v9.0.0"})
	if n := strings.Count(systemLog(t, m.Cfg.LogDir), "UPDATE STARTED"); n != maxUpdateSteps+1 {
		t.Fatalf("%d update steps logged, want %d", n, maxUpdateSteps+1)
	}
}

func TestUpdateCheckRequests(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"update":{"asked":true,"result":"current","latest":"v0.4.1-beta"}}`, true},
		{`{"update":{"result":"available","latest":"v1.0.0"}}`, true},
		{`{"update":{"result":"failed"}}`, true},
		{`{"update":{"result":"failed","latest":"v1.0.0"}}`, false},
		{`{"update":{"result":"available","latest":"v1.0.0 and some text"}}`, false},
		{`{"update":{"result":"available"}}`, false},
		{`{"update":{"result":"hacked","latest":"v1.0.0"}}`, false},
		{`{"test":"quick","update":{"result":"failed"}}`, false},
		{`{"update":{"result":"failed","from":"command"}}`, true},
		{`{"update":{"result":"failed","from":"somewhere"}}`, false},
		{`{"update":{"result":"failed","from":"service"}}`, false}, // only the service itself logs its own (#81)
		{`{"update":{"result":"available","latest":"v1.0.0","security":"yes"}}`, true},
		{`{"update":{"result":"available","latest":"v1.0.0","security":"unknown"}}`, true},
		{`{"update":{"result":"available","latest":"v1.0.0","security":"fixes a bug in"}}`, false},
		{`{"update":{"result":"current","latest":"v1.0.0","security":"yes"}}`, false},
	} {
		_, err := ParseSpeedRequest([]byte(tc.body))
		if (err == nil) != tc.ok {
			t.Errorf("%s: ok=%v, err %v", tc.body, tc.ok, err)
		}
	}
	for u, want := range map[UpdateCheck]string{
		{Asked: false, Result: "available", Latest: "v0.4.1-beta"}:            "UPDATE CHECK (automatic, from the desktop app): v0.4.1-beta is available (running v0.4.0-beta)",
		{Asked: true, Result: "current", Latest: "v0.4.0-beta"}:               "UPDATE CHECK (asked, from the desktop app): up to date (running v0.4.0-beta)",
		{Asked: true, Result: "failed"}:                                       "UPDATE CHECK (asked, from the desktop app): failed: GitHub couldn't be asked",
		{Asked: true, Result: "failed", From: UpdateFromCommand}:              "UPDATE CHECK (asked, from the command line): failed: GitHub couldn't be asked",
		{Result: "available", Latest: "v0.4.1-beta", From: UpdateFromService}: "UPDATE CHECK (automatic, by the service): v0.4.1-beta is available (running v0.4.0-beta)",
	} {
		if got := UpdateCheckLine(u, "v0.4.0-beta"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	// At most one a minute is logged.
	profileEnv(t)
	path := config.ProfileConfigPath(config.DefaultProfile)
	config.SaveConfigSet(path, nil, true)
	m := startMonitor(t, path, time.Now())
	now := time.Now()
	m.UpdateChecked(now, UpdateCheck{Result: "failed"})
	m.UpdateChecked(now.Add(10*time.Second), UpdateCheck{Result: "failed"})
	m.UpdateChecked(now.Add(61*time.Second), UpdateCheck{Result: "failed"})
	if n := strings.Count(systemLog(t, m.Cfg.LogDir), "UPDATE CHECK"); n != 2 {
		t.Fatalf("%d update checks logged, want 2", n)
	}
}

// #88: a save that moves the log folder still says what changed, in the new
// folder's system log and the old one's.
func TestLogChangesLogDirMoved(t *testing.T) {
	profileEnv(t)
	path := config.ProfileConfigPath(config.DefaultProfile)
	if err := config.SaveConfigSet(path, nil, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)
	m := startMonitor(t, path, now)
	oldDir := m.Cfg.LogDir
	m.Store.Close()

	newDir := filepath.Join(t.TempDir(), "moved")
	if err := config.ApplySettingsNotedBy(path, map[string]string{"LOG_DIR": newDir}, config.ChangeWeb, "tester from 192.0.2.7"); err != nil {
		t.Fatal(err)
	}
	m = startMonitor(t, path, now.Add(time.Minute))
	if m.Cfg.LogDir != newDir {
		t.Fatalf("LOG_DIR is %s", m.Cfg.LogDir)
	}
	want := "LOG_DIR: (empty) → " + newDir
	for _, dir := range []string{newDir, oldDir} {
		s := systemLog(t, dir)
		if !strings.Contains(s, "SETTINGS CHANGED since the last start (saved from the web page by tester from 192.0.2.7") || !strings.Contains(s, want) {
			t.Errorf("%s's system log:\n%s", dir, s)
		}
	}
	if _, err := os.Stat(filepath.Join(oldDir, config.SettingsRecordFile)); !os.IsNotExist(err) {
		t.Error("the old folder kept its .settings.json")
	}
	if _, err := os.Stat(filepath.Join(newDir, config.SettingsRecordFile)); err != nil {
		t.Error("no .settings.json in the new folder:", err)
	}
}
