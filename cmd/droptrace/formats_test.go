// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The files a new install writes are numbered, and CONFIG_VERSION isn't a
// setting.
func TestConfigFormatLine(t *testing.T) {
	for _, f := range config.ConfigFileNames {
		if n := config.FileFormat(config.DefaultConfigText(f, nil)); n != config.ConfigVersion {
			t.Errorf("default %s has CONFIG_VERSION %d", f, n)
		}
	}
	vals, warn := config.ParseConfigText(config.DefaultConfigText(config.FileCore, nil))
	if _, ok := vals[config.VersionKey]; ok || len(warn) != 0 {
		t.Errorf("CONFIG_VERSION isn't a setting: %v %v", vals[config.VersionKey], warn)
	}
}

// A config file in another format (newer, or the first test release's with no number)
// is refused with what to do, and never written.
func TestOtherConfigFormatsRefused(t *testing.T) {
	for _, c := range []struct{ file, text, want string }{
		{config.FileCore, "CONFIG_VERSION=\"99\"\nKEEP_DAYS=\"30\"\n", "config format 99"},
		{config.FileCore, "KEEP_DAYS=\"30\"\n", "no CONFIG_VERSION line"},
		{config.FileEvents, "EVENT_DROPOUT=\"3\"\n", "no CONFIG_VERSION line"},
		{config.FileSecrets, "CONFIG_VERSION=\"2\"\nWEBHOOK_URL=\"https://ntfy.sh/my-topic\"\n", "config format 2"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, config.FileCore)
		if c.file != config.FileCore {
			os.WriteFile(path, []byte(config.DefaultConfigText(config.FileCore, nil)), 0o644)
		}
		other := filepath.Join(dir, c.file)
		os.WriteFile(other, []byte(c.text), 0o600)
		if _, _, err := config.LoadConfig(path); err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), other) {
			t.Errorf("%s %q: loading gave %v, want %q", c.file, c.text, err, c.want)
		}
		if err := config.ApplySettings(path, map[string]string{"KEEP_DAYS": "10"}); err == nil {
			t.Errorf("%s %q: saved over", c.file, c.text)
		}
		if b, _ := os.ReadFile(other); string(b) != c.text {
			t.Errorf("%s was changed:\n%s", c.file, b)
		}
	}
}

// A password in the clear in a current file isn't used.
func TestPlainPasswordIgnoredInCurrentFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileCore)
	os.WriteFile(path, []byte(config.DefaultConfigText(config.FileCore, map[string]string{"WEB_USER": "paul"})), 0o644)
	os.WriteFile(filepath.Join(dir, config.FileSecrets), []byte(config.DefaultConfigText(config.FileSecrets, nil)+"WEB_PASSWORD=\"hunter2\"\n"), 0o600)
	c, warn, err := config.LoadConfig(path)
	if err != nil || c.WebHasLogin() || !strings.Contains(strings.Join(warn, "\n"), "web-password") {
		t.Fatalf("expected no login (WEB_USER alone) and a warning: %v %v", err, warn)
	}
	// Setting it hashes it and removes the old line.
	if err := config.ApplySettings(path, map[string]string{config.PlainPasswordKey: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, config.FileSecrets))
	if strings.Contains(string(b), "hunter2") || strings.Contains(string(b), "s3cret") || !strings.Contains(string(b), "WEB_PASSWORD_HASH=\"pbkdf2-sha256$") {
		t.Fatalf("secrets.conf after set:\n%s", b)
	}
	c, _, err = config.LoadConfig(path)
	if err != nil || !web.NewWebCredentials("paul", c.WebPassHash, "").Check("paul", "s3cret") {
		t.Fatalf("the new password doesn't log in: %v", err)
	}
}

// RFC 7914's PBKDF2-HMAC-SHA256 test vector.
func TestPBKDF2(t *testing.T) {
	got := hex.EncodeToString(config.Pbkdf2SHA256([]byte("passwd"), []byte("salt"), 1, 64))
	want := "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783"
	if got != want {
		t.Fatalf("pbkdf2 = %s", got)
	}
}

func TestPasswordHash(t *testing.T) {
	h := testPasswordHash(t, "correct horse")
	ph, err := config.ParsePasswordHash(h)
	if err != nil {
		t.Fatal(err)
	}
	if !ph.Matches("correct horse") || ph.Matches("correct hors") {
		t.Error("matches is wrong")
	}
	for _, bad := range []string{"", "hunter2", "pbkdf2-sha256$5$AAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAA", "md5$1$a$b"} {
		if _, err := config.ParsePasswordHash(bad); err == nil {
			t.Errorf("%q accepted as a hash", bad)
		}
	}
	if _, err := config.BuildConfig(map[string]string{"WEB_USER": "paul", "WEB_PASSWORD_HASH": "nope"}, false); err == nil {
		t.Error("a broken hash should be a config error")
	}
	// A remembered login is still checked for the user name.
	w := web.NewWebCredentials("paul", h, "")
	first := w.Check("paul", "correct horse")
	remembered := w.Check("paul", "correct horse") // from the cache this time
	if !first || !remembered || w.Check("other", "correct horse") || w.Check("paul", "x") {
		t.Error("webCredentials.check is wrong")
	}
	// DT_WEB_PASSWORD in the clear (Docker) still works.
	if c, err := config.BuildConfig(map[string]string{"WEB_USER": "paul", config.PlainPasswordKey: "pw"}, false); err != nil || !web.NewWebCredentials("paul", c.WebPassHash, c.WebPassPlain).Check("paul", "pw") {
		t.Errorf("plain password: %v", err)
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v0.1.0", "v0.1.0-alpha", true},
		{"v0.1.0-alpha.2", "v0.1.0-alpha", true},
		{"v0.1.0-alpha.10", "v0.1.0-alpha.9", true},
		{"v0.1.0-beta", "v0.1.0-alpha.3", true},
		{"v0.2.0", "v0.1.0", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.0-alpha", "v0.1.0", false},
		{"v1.0.0", "dev", false},
	} {
		if got := update.NewerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

// State files beside the logs in another format are refused, and never
// written over; a damaged one is replaced.
func TestStateFormats(t *testing.T) {
	dir := t.TempDir()
	sp := filepath.Join(dir, config.SpeedFile)
	if err := analyser.AppendSpeedTest(dir, &logstore.SpeedResult{}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(sp)
	var d analyser.SpeedFileData
	if json.Unmarshal(b, &d) != nil || d.Format != config.StateFormat || len(d.Tests) != 1 {
		t.Fatalf("speedtests.json:\n%s", b)
	}
	for _, other := range []string{`{"format":99,"tests":[{}]}`, `{"tests":[{}]}`} {
		os.WriteFile(sp, []byte(other), 0o640)
		if got := analyser.LoadSpeedTests(dir); got != nil {
			t.Errorf("%s was read: %v", other, got)
		}
		if err := analyser.AppendSpeedTest(dir, &logstore.SpeedResult{}); err == nil || !strings.Contains(err.Error(), "another DropTrace version") {
			t.Errorf("%s: %v", other, err)
		}
		if b, _ := os.ReadFile(sp); string(b) != other {
			t.Errorf("%s was written over", other)
		}
	}
	os.WriteFile(sp, []byte(`[{"down_mbps":100}]`), 0o640) // the first test release's bare list: damaged now
	if err := analyser.AppendSpeedTest(dir, &logstore.SpeedResult{}); err != nil || len(analyser.LoadSpeedTests(dir)) != 1 {
		t.Errorf("a damaged speedtests.json wasn't replaced: %v", err)
	}
	for _, other := range []string{`{"format":99}`, `{"measured":1}`} {
		os.WriteFile(analyser.BaselinePath(dir), []byte(other), 0o640)
		if _, err := analyser.LoadBaseline(dir); err == nil || !strings.Contains(err.Error(), "another DropTrace version") {
			t.Errorf("baseline.json %s: %v", other, err)
		}
	}
}

// "Check for updates now" always answers; a development build doesn't ask
// GitHub at all (#11).
func TestCheckUpdateNowDev(t *testing.T) {
	old := about.Version
	about.Version = "dev"
	defer func() { about.Version = old }()
	a := update.CheckUpdateNow()
	if a.Newer || a.Failed || a.Info != nil || !strings.Contains(a.Text, "development build") {
		t.Errorf("dev build: %+v", a)
	}
}

// testPasswordHash makes a WEB_PASSWORD_HASH for tests.
func testPasswordHash(t *testing.T, pw string) string {
	t.Helper()
	h, err := config.HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	return h
}
