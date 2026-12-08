package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testPasswordHash makes a WEB_PASSWORD_HASH for tests.
func testPasswordHash(t *testing.T, pw string) string {
	t.Helper()
	h, err := hashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// copyAlpha puts ALPHA-v0.1.0's config files (testdata/v0.1.0-alpha) in a
// new folder, with a password and a webhook as a real install would have.
func copyAlpha(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range configFileNames {
		b, err := os.ReadFile(filepath.Join("testdata", "v0.1.0-alpha", f))
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		switch f {
		case fileSecrets:
			text = strings.Replace(text, `WEB_PASSWORD=""`, `WEB_PASSWORD="hunter2"`, 1)
			text = strings.Replace(text, `WEBHOOK_URL=""`, `WEBHOOK_URL="https://ntfy.sh/my-topic"`, 1)
		case fileCore:
			text = strings.Replace(text, `WEB_USER=""`, `WEB_USER="paul"`, 1)
			text = strings.Replace(text, `KEEP_DAYS="90"`, `KEEP_DAYS="45"`, 1)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DT_LOG_DIR", dir)
	return filepath.Join(dir, fileCore)
}

// ALPHA-v0.1.0's files are read as they are, and an upgrade keeps every
// setting, hashes the password and numbers the files.
func TestUpgradeFromAlpha(t *testing.T) {
	path := copyAlpha(t)
	dir := filepath.Dir(path)
	for _, f := range configFileNames {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		if fileFormat(string(b)) != 0 {
			t.Fatalf("%s: the alpha's files have no CONFIG_VERSION", f)
		}
	}
	before, warn, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("the alpha's config doesn't load: %v", err)
	}
	if len(warn) != 0 {
		t.Errorf("warnings reading the alpha's config: %v", warn)
	}
	if before.WebPassPlain != "hunter2" || before.KeepDays != 45 || before.WebhookURL != "https://ntfy.sh/my-topic" {
		t.Fatalf("alpha config read wrongly: %+v", before)
	}
	notes, err := upgradeConfigSet(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) < 5 {
		t.Errorf("expected a note per file and one for the password: %v", notes)
	}
	for _, f := range configFileNames {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		if fileFormat(string(b)) != configVersion {
			t.Errorf("%s wasn't upgraded:\n%s", f, b)
		}
		if strings.Contains(string(b), "hunter2") {
			t.Errorf("%s still has the password in the clear", f)
		}
		bak := filepath.Join(dir, f+".v0.bak")
		if f == fileSecrets {
			if fileExists(bak) {
				t.Error("secrets.conf mustn't be backed up (the old one has the password in the clear)")
			}
		} else if !fileExists(bak) {
			t.Errorf("no backup of %s", f)
		}
	}
	after, warn, err := LoadConfig(path)
	if err != nil || len(warn) != 0 {
		t.Fatalf("after the upgrade: %v %v", err, warn)
	}
	if after.WebPassPlain != "" || after.WebPassHash == "" {
		t.Fatalf("password not hashed: %+v", after)
	}
	if !newWebCredentials(after.WebUser, after.WebPassHash, "").check("paul", "hunter2") {
		t.Error("the same password should still log in")
	}
	for k, v := range before.Raw {
		if k == plainPasswordKey || k == "WEB_PASSWORD_HASH" {
			continue
		}
		if after.Raw[k] != v {
			t.Errorf("%s changed in the upgrade: %q -> %q", k, v, after.Raw[k])
		}
	}
	// A second upgrade does nothing.
	if notes, err := upgradeConfigSet(path); err != nil || len(notes) != 0 {
		t.Errorf("second upgrade: %v %v", notes, err)
	}
	// And a save keeps working.
	if err := applySettings(path, map[string]string{"KEEP_DAYS": "60"}); err != nil {
		t.Fatal(err)
	}
}

// The files a new install writes are numbered, and a number is put right
// after a file's opening comments.
func TestConfigFormatLine(t *testing.T) {
	for _, f := range append(configFileNames, fileScripts) {
		if n := fileFormat(defaultConfigText(f, nil)); n != configVersion {
			t.Errorf("default %s has CONFIG_VERSION %d", f, n)
		}
	}
	got := withFormat("# header\n# more\n\nKEEP_DAYS=\"5\"\n", 1)
	want := "# header\n# more\n\n" + versionComment + "\nCONFIG_VERSION=\"1\"\n\nKEEP_DAYS=\"5\"\n"
	if got != want {
		t.Errorf("withFormat:\n%q\nwant\n%q", got, want)
	}
	if got := withFormat("KEEP_DAYS=\"5\"\r\n", 1); !strings.Contains(got, "CONFIG_VERSION=\"1\"\r\n") || !strings.HasSuffix(got, "KEEP_DAYS=\"5\"\r\n") {
		t.Errorf("withFormat with CRLF: %q", got)
	}
	vals, warn := parseConfigText(defaultConfigText(fileCore, nil))
	if _, ok := vals[versionKey]; ok || len(warn) != 0 {
		t.Errorf("CONFIG_VERSION isn't a setting: %v %v", vals[versionKey], warn)
	}
}

// A file from a newer version is read, never written.
func TestNewerConfigNotWritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileCore)
	text := "CONFIG_VERSION=\"99\"\nKEEP_DAYS=\"30\"\n"
	os.WriteFile(path, []byte(text), 0o644)
	if c, _, err := LoadConfig(path); err != nil || c.KeepDays != 30 {
		t.Fatalf("a newer file should still be read: %v", err)
	}
	if err := applySettings(path, map[string]string{"KEEP_DAYS": "10"}); err == nil || !strings.Contains(err.Error(), "newer DropTrace") {
		t.Fatalf("saving over a newer file: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != text {
		t.Errorf("the newer file was changed:\n%s", b)
	}
}

// A password in the clear in a current file isn't used.
func TestPlainPasswordIgnoredInCurrentFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileCore)
	os.WriteFile(path, []byte(defaultConfigText(fileCore, map[string]string{"WEB_USER": "paul"})), 0o644)
	os.WriteFile(filepath.Join(dir, fileSecrets), []byte(defaultConfigText(fileSecrets, nil)+"WEB_PASSWORD=\"hunter2\"\n"), 0o600)
	c, warn, err := LoadConfig(path)
	if err != nil || c.webHasLogin() || !strings.Contains(strings.Join(warn, "\n"), "web-password") {
		t.Fatalf("expected no login (WEB_USER alone) and a warning: %v %v", err, warn)
	}
	// Setting it hashes it and removes the old line.
	if err := applySettings(path, map[string]string{plainPasswordKey: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, fileSecrets))
	if strings.Contains(string(b), "hunter2") || strings.Contains(string(b), "s3cret") || !strings.Contains(string(b), "WEB_PASSWORD_HASH=\"pbkdf2-sha256$") {
		t.Fatalf("secrets.conf after set:\n%s", b)
	}
	c, _, err = LoadConfig(path)
	if err != nil || !newWebCredentials("paul", c.WebPassHash, "").check("paul", "s3cret") {
		t.Fatalf("the new password doesn't log in: %v", err)
	}
}

// RFC 7914's PBKDF2-HMAC-SHA256 test vector.
func TestPBKDF2(t *testing.T) {
	got := hex.EncodeToString(pbkdf2SHA256([]byte("passwd"), []byte("salt"), 1, 64))
	want := "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783"
	if got != want {
		t.Fatalf("pbkdf2 = %s", got)
	}
}

func TestPasswordHash(t *testing.T) {
	h := testPasswordHash(t, "correct horse")
	ph, err := parsePasswordHash(h)
	if err != nil {
		t.Fatal(err)
	}
	if !ph.matches("correct horse") || ph.matches("correct hors") {
		t.Error("matches is wrong")
	}
	for _, bad := range []string{"", "hunter2", "pbkdf2-sha256$5$AAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAA", "md5$1$a$b"} {
		if _, err := parsePasswordHash(bad); err == nil {
			t.Errorf("%q accepted as a hash", bad)
		}
	}
	if _, err := buildConfig(map[string]string{"WEB_USER": "paul", "WEB_PASSWORD_HASH": "nope"}, false); err == nil {
		t.Error("a broken hash should be a config error")
	}
	// A remembered login is still checked for the user name.
	w := newWebCredentials("paul", h, "")
	first := w.check("paul", "correct horse")
	remembered := w.check("paul", "correct horse") // from the cache this time
	if !first || !remembered || w.check("other", "correct horse") || w.check("paul", "x") {
		t.Error("webCredentials.check is wrong")
	}
	// DT_WEB_PASSWORD in the clear (Docker) still works.
	if c, err := buildConfig(map[string]string{"WEB_USER": "paul", plainPasswordKey: "pw"}, false); err != nil || !newWebCredentials("paul", c.WebPassHash, c.WebPassPlain).check("paul", "pw") {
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
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

// The alpha's speedtests.json (a bare list) is read, and rewritten in the
// current format; a newer baseline.json isn't used.
func TestStateFormats(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, speedFile), []byte(`[{"down_mbps":100}]`), 0o640)
	if got := loadSpeedTests(dir); len(got) != 1 {
		t.Fatalf("old speedtests.json: %v", got)
	}
	if err := appendSpeedTest(dir, &SpeedResult{}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, speedFile))
	var d speedFileData
	if json.Unmarshal(b, &d) != nil || d.Format != stateFormat || len(d.Tests) != 2 {
		t.Fatalf("speedtests.json not upgraded:\n%s", b)
	}
	os.WriteFile(filepath.Join(dir, speedFile), []byte(`{"format":99,"tests":[]}`), 0o640)
	if err := appendSpeedTest(dir, &SpeedResult{}); err == nil {
		t.Error("a newer speedtests.json was written over")
	}
	os.WriteFile(baselinePath(dir), []byte(`{"format":99}`), 0o640)
	if _, err := loadBaseline(dir); err == nil {
		t.Error("a newer baseline.json was used")
	}
	os.WriteFile(baselinePath(dir), []byte(`{"measured":1}`), 0o640) // the alpha's, no format
	if _, err := loadBaseline(dir); err != nil {
		t.Errorf("the alpha's baseline.json: %v", err)
	}
}

// "Check for updates now" always answers; a development build doesn't ask
// GitHub at all (#11).
func TestCheckUpdateNowDev(t *testing.T) {
	old := version
	version = "dev"
	defer func() { version = old }()
	a := checkUpdateNow()
	if a.Newer || a.Failed || a.Info != nil || !strings.Contains(a.Text, "development build") {
		t.Errorf("dev build: %+v", a)
	}
}
