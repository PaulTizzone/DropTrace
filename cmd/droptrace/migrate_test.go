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
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// copyAlpha puts ALPHA-v0.1.0's config files (testdata/v0.1.0-alpha) in a
// new folder, with a password and a webhook as a real install would have.
func copyAlpha(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range config.ConfigFileNames {
		b, err := os.ReadFile(filepath.Join("testdata", "v0.1.0-alpha", f))
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		switch f {
		case config.FileSecrets:
			text = strings.Replace(text, `WEB_PASSWORD=""`, `WEB_PASSWORD="hunter2"`, 1)
			text = strings.Replace(text, `WEBHOOK_URL=""`, `WEBHOOK_URL="https://ntfy.sh/my-topic"`, 1)
		case config.FileCore:
			text = strings.Replace(text, `WEB_USER=""`, `WEB_USER="paul"`, 1)
			text = strings.Replace(text, `KEEP_DAYS="90"`, `KEEP_DAYS="45"`, 1)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DT_LOG_DIR", dir)
	return filepath.Join(dir, config.FileCore)
}

// ALPHA-v0.1.0's files are read as they are, and an upgrade keeps every
// setting, hashes the password and numbers the files.
func TestUpgradeFromAlpha(t *testing.T) {
	path := copyAlpha(t)
	dir := filepath.Dir(path)
	for _, f := range config.ConfigFileNames {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		if config.FileFormat(string(b)) != 0 {
			t.Fatalf("%s: the alpha's files have no CONFIG_VERSION", f)
		}
	}
	before, warn, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("the alpha's config doesn't load: %v", err)
	}
	if len(warn) != 0 {
		t.Errorf("warnings reading the alpha's config: %v", warn)
	}
	if before.WebPassPlain != "hunter2" || before.KeepDays != 45 || before.WebhookURL != "https://ntfy.sh/my-topic" {
		t.Fatalf("alpha config read wrongly: %+v", before)
	}
	notes, err := config.UpgradeConfigSet(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) < 5 {
		t.Errorf("expected a note per file and one for the password: %v", notes)
	}
	for _, f := range config.ConfigFileNames {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		if config.FileFormat(string(b)) != config.ConfigVersion {
			t.Errorf("%s wasn't upgraded:\n%s", f, b)
		}
		if strings.Contains(string(b), "hunter2") {
			t.Errorf("%s still has the password in the clear", f)
		}
		bak := filepath.Join(dir, f+".v0.bak")
		if f == config.FileSecrets {
			if human.FileExists(bak) {
				t.Error("secrets.conf mustn't be backed up (the old one has the password in the clear)")
			}
		} else if !human.FileExists(bak) {
			t.Errorf("no backup of %s", f)
		}
	}
	after, warn, err := config.LoadConfig(path)
	if err != nil || len(warn) != 0 {
		t.Fatalf("after the upgrade: %v %v", err, warn)
	}
	if after.WebPassPlain != "" || after.WebPassHash == "" {
		t.Fatalf("password not hashed: %+v", after)
	}
	if !web.NewWebCredentials(after.WebUser, after.WebPassHash, "").Check("paul", "hunter2") {
		t.Error("the same password should still log in")
	}
	for k, v := range before.Raw {
		if k == config.PlainPasswordKey || k == "WEB_PASSWORD_HASH" {
			continue
		}
		if after.Raw[k] != v {
			t.Errorf("%s changed in the upgrade: %q -> %q", k, v, after.Raw[k])
		}
	}
	// A second upgrade does nothing.
	if notes, err := config.UpgradeConfigSet(path); err != nil || len(notes) != 0 {
		t.Errorf("second upgrade: %v %v", notes, err)
	}
	// And a save keeps working.
	if err := config.ApplySettings(path, map[string]string{"KEEP_DAYS": "60"}); err != nil {
		t.Fatal(err)
	}
}

// The files a new install writes are numbered, and a number is put right
// after a file's opening comments.
func TestConfigFormatLine(t *testing.T) {
	for _, f := range append(config.ConfigFileNames, config.FileScripts) {
		if n := config.FileFormat(config.DefaultConfigText(f, nil)); n != config.ConfigVersion {
			t.Errorf("default %s has CONFIG_VERSION %d", f, n)
		}
	}
	got := config.WithFormat("# header\n# more\n\nKEEP_DAYS=\"5\"\n", 1)
	want := "# header\n# more\n\n" + config.VersionComment + "\nCONFIG_VERSION=\"1\"\n\nKEEP_DAYS=\"5\"\n"
	if got != want {
		t.Errorf("withFormat:\n%q\nwant\n%q", got, want)
	}
	if got := config.WithFormat("KEEP_DAYS=\"5\"\r\n", 1); !strings.Contains(got, "CONFIG_VERSION=\"1\"\r\n") || !strings.HasSuffix(got, "KEEP_DAYS=\"5\"\r\n") {
		t.Errorf("withFormat with CRLF: %q", got)
	}
	vals, warn := config.ParseConfigText(config.DefaultConfigText(config.FileCore, nil))
	if _, ok := vals[config.VersionKey]; ok || len(warn) != 0 {
		t.Errorf("CONFIG_VERSION isn't a setting: %v %v", vals[config.VersionKey], warn)
	}
}

// A file from a newer version is read, never written.
func TestNewerConfigNotWritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileCore)
	text := "CONFIG_VERSION=\"99\"\nKEEP_DAYS=\"30\"\n"
	os.WriteFile(path, []byte(text), 0o644)
	if c, _, err := config.LoadConfig(path); err != nil || c.KeepDays != 30 {
		t.Fatalf("a newer file should still be read: %v", err)
	}
	if err := config.ApplySettings(path, map[string]string{"KEEP_DAYS": "10"}); err == nil || !strings.Contains(err.Error(), "newer DropTrace") {
		t.Fatalf("saving over a newer file: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != text {
		t.Errorf("the newer file was changed:\n%s", b)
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
		{"v0.1.0-alpha", "ALPHA-v0.1.0", false},
		{"v0.1.0-alpha.1", "ALPHA-v0.1.0", true},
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

// The alpha's speedtests.json (a bare list) is read, and rewritten in the
// current format; a newer baseline.json isn't used.
func TestStateFormats(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, config.SpeedFile), []byte(`[{"down_mbps":100}]`), 0o640)
	if got := analyser.LoadSpeedTests(dir); len(got) != 1 {
		t.Fatalf("old speedtests.json: %v", got)
	}
	if err := analyser.AppendSpeedTest(dir, &logstore.SpeedResult{}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, config.SpeedFile))
	var d analyser.SpeedFileData
	if json.Unmarshal(b, &d) != nil || d.Format != config.StateFormat || len(d.Tests) != 2 {
		t.Fatalf("speedtests.json not upgraded:\n%s", b)
	}
	os.WriteFile(filepath.Join(dir, config.SpeedFile), []byte(`{"format":99,"tests":[]}`), 0o640)
	if err := analyser.AppendSpeedTest(dir, &logstore.SpeedResult{}); err == nil {
		t.Error("a newer speedtests.json was written over")
	}
	os.WriteFile(analyser.BaselinePath(dir), []byte(`{"format":99}`), 0o640)
	if _, err := analyser.LoadBaseline(dir); err == nil {
		t.Error("a newer baseline.json was used")
	}
	os.WriteFile(analyser.BaselinePath(dir), []byte(`{"measured":1}`), 0o640) // the alpha's, no format
	if _, err := analyser.LoadBaseline(dir); err != nil {
		t.Errorf("the alpha's baseline.json: %v", err)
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
