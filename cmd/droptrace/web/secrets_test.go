// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// Secrets are written to secrets.conf only, readable by its owner alone, and
// move there from the other files on any save.
func TestSecretsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileCore)
	t.Setenv("DT_LOG_DIR", dir)
	// An events.conf with the webhook URL in it, and the password's hash in droptrace.conf.
	hash, err := config.HashPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, config.FileEvents), []byte(`CONFIG_VERSION="1"`+"\n"+`ALERT_1_URL="https://ntfy.sh/old-topic"`+"\n"), 0o644)
	os.WriteFile(path, []byte(`CONFIG_VERSION="1"`+"\n"+`WEB_USER="paul"`+"\n"+`WEB_PASSWORD_HASH="`+hash+`"`+"\n"), 0o644)

	set, _ := config.ReadConfigSet(path)
	if len(set.Warnings) < 2 || !strings.Contains(strings.Join(set.Warnings, "\n"), "is a secret") {
		t.Errorf("secrets outside secrets.conf should be pointed out: %v", set.Warnings)
	}
	if err := config.ApplySettings(path, map[string]string{"KEEP_DAYS": "30"}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{config.FileCore, config.FileEvents} {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		if strings.Contains(string(b), "old-topic") || strings.Contains(string(b), hash) {
			t.Errorf("%s still has a secret:\n%s", f, b)
		}
	}
	sp := filepath.Join(dir, config.FileSecrets)
	b, err := os.ReadFile(sp)
	if err != nil || !strings.Contains(string(b), `ALERT_1_URL="https://ntfy.sh/old-topic"`) || !strings.Contains(string(b), `WEB_PASSWORD_HASH="`+hash+`"`) {
		t.Fatalf("secrets.conf: %v\n%s", err, b)
	}
	if fi, _ := os.Stat(sp); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("secrets.conf is %v, want 0600", fi.Mode().Perm())
	}
	c, _, err := config.LoadConfig(path)
	if err != nil || c.Raw["ALERT_1_URL"] != "https://ntfy.sh/old-topic" || c.WebPassHash == "" || c.WebPassPlain != "" || c.KeepDays != 30 {
		t.Fatalf("after the move: %v %+v", err, c)
	}

	// A new secret goes straight to secrets.conf; "" removes it.
	if err := config.ApplySettings(path, map[string]string{"ALERT_1_URL": "https://ntfy.sh/new-topic"}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := config.LoadConfig(path); c.Raw["ALERT_1_URL"] != "https://ntfy.sh/new-topic" {
		t.Errorf("webhook = %q", c.Raw["ALERT_1_URL"])
	}
	if err := config.ApplySettings(path, map[string]string{"ALERT_1_URL": ""}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := config.LoadConfig(path); c.Raw["ALERT_1_URL"] != "" {
		t.Errorf("webhook should be gone: %q", c.Raw["ALERT_1_URL"])
	}

	// check doesn't print the password.
	if c, _, _ := config.LoadConfig(path); strings.Contains(c.Describe(), "hunter2") {
		t.Error("describe shows the password")
	}

	// The Settings page never gets a secret's value, only whether it's set.
	a := NewApp(path)
	rw := httptest.NewRecorder()
	a.settingsGet(rw, httptest.NewRequest("GET", "/app/settings", nil))
	if strings.Contains(rw.Body.String(), "hunter2") {
		t.Error("the Settings page was sent the password")
	}
	var p SettingsPayload
	json.Unmarshal(rw.Body.Bytes(), &p)
	if p.Secrets["WEB_PASSWORD_HASH"] != "set" || p.Secrets["ALERT_1_URL"] != "not set" {
		t.Errorf("secrets = %v", p.Secrets)
	}
	if _, ok := p.Values["WEB_PASSWORD_HASH"]; ok {
		t.Error("WEB_PASSWORD_HASH in the page's values")
	}
}

// The page sends a secret only when one is typed (or "" to remove it); one it
// doesn't send is never a change, and one it can't read is always a change.
func TestSecretChanges(t *testing.T) {
	file := map[string]string{"ALERT_1_URL": "https://ntfy.sh/x", "KEEP_DAYS": "30"}
	if ch := config.SettingsChanges(file, map[string]string{"KEEP_DAYS": "30"}, false); len(ch) != 0 {
		t.Errorf("no secret sent: %v", ch)
	}
	if ch := config.SettingsChanges(file, map[string]string{"ALERT_1_URL": "https://ntfy.sh/x"}, false); len(ch) != 0 {
		t.Errorf("same secret: %v", ch)
	}
	if ch := config.SettingsChanges(map[string]string{}, map[string]string{"ALERT_1_URL": ""}, true); ch["ALERT_1_URL"] != "" || len(ch) != 1 {
		t.Errorf("removing a secret that can't be read: %v", ch)
	}
}

// #9: the login set the documented ways. WEB_USER on its own saves (the page
// stays off until the password comes); web-password then saves both; a
// password with no user name, or a colon in the name, is refused.
func TestWebLoginInSteps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileCore)
	t.Setenv("DT_LOG_DIR", dir)
	os.WriteFile(path, []byte(config.DefaultConfigText(config.FileCore, nil)), 0o644)

	if err := config.ApplySettings(path, map[string]string{config.PlainPasswordKey: "pw"}); err == nil {
		t.Error("a password with no WEB_USER should be refused")
	}
	if err := config.ApplySettings(path, map[string]string{"WEB_USER": "a:b"}); err == nil {
		t.Error("a colon in WEB_USER should be refused")
	}
	if err := config.ApplySettings(path, map[string]string{"WEB_PORT": "443", "WEB_USER": "paul"}); err != nil {
		t.Fatalf("WEB_USER alone should save: %v", err)
	}
	c, _, err := config.LoadConfig(path)
	if err != nil || c.WebHasLogin() || !WebNeedsLogin(c) || !strings.Contains(WebLoginNotice(c), "web-password") {
		t.Fatalf("WEB_USER alone: the page should stay off and say why (%v)", err)
	}
	// What `web-password` hands to `set`.
	if err := config.ApplySettings(path, map[string]string{"WEB_USER": "paul", config.PlainPasswordKey: "pw"}); err != nil {
		t.Fatal(err)
	}
	c, _, err = config.LoadConfig(path)
	if err != nil || !c.WebHasLogin() || WebNeedsLogin(c) || WebLoginNotice(c) != "" ||
		!NewWebCredentials(c.WebUser, c.WebPassHash, c.WebPassPlain).Check("paul", "pw") {
		t.Fatalf("after web-password the login should work (%v)", err)
	}
	for _, u := range []string{"", "a:b", "a\nb"} {
		if WebUserProblem(u) == "" {
			t.Errorf("%q should be refused as a user name", u)
		}
	}
}

// #29: the desktop Settings' Web page section. It sends WEB_PASSWORD with the
// other values (the elevated save hashes it); the page learns whether the
// saved page is off, on (with its address) or waiting for a login, and never
// the password.
func TestSettingsWebPage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileCore)
	t.Setenv("DT_LOG_DIR", dir)
	os.WriteFile(path, []byte(config.DefaultConfigText(config.FileCore, nil)), 0o644)
	a := NewApp(path)
	state := func() SettingsPayload {
		rw := httptest.NewRecorder()
		a.settingsGet(rw, httptest.NewRequest("GET", "/app/settings", nil))
		if strings.Contains(rw.Body.String(), "s3cret-pw") {
			t.Fatal("the Settings page was sent the password")
		}
		var p SettingsPayload
		json.Unmarshal(rw.Body.Bytes(), &p)
		return p
	}
	if p := state(); p.WebState != "off" || p.WebURL != "" {
		t.Fatalf("off: %q %q", p.WebState, p.WebURL)
	}
	if err := config.ApplySettings(path, map[string]string{"WEB_PORT": "443", "WEB_USER": "paul"}); err != nil {
		t.Fatal(err)
	}
	if p := state(); p.WebState != "login" || p.WebURL != "" {
		t.Fatalf("no password: %q %q", p.WebState, p.WebURL)
	}
	// What the section sends when the password is typed twice.
	changes, check := config.PendingSettings(path, map[string]string{"WEB_PORT": "443", "WEB_USER": "paul", config.PlainPasswordKey: "s3cret-pw"})
	if changes[config.PlainPasswordKey] != "s3cret-pw" {
		t.Fatalf("the typed password should be a change: %v", changes)
	}
	if _, err := config.BuildConfig(check, false); err != nil {
		t.Fatal(err)
	}
	if err := config.ApplySettings(path, changes); err != nil {
		t.Fatal(err)
	}
	p := state()
	if p.WebState != "on" || !strings.HasPrefix(p.WebURL, "https://") || p.Secrets["WEB_PASSWORD_HASH"] != "set" {
		t.Fatalf("on: %q %q %v", p.WebState, p.WebURL, p.Secrets)
	}
	b, _ := os.ReadFile(filepath.Join(dir, config.FileSecrets))
	if strings.Contains(string(b), "s3cret-pw") || !strings.Contains(string(b), config.HashScheme) {
		t.Fatal("the password should be saved only as its hash")
	}
}
