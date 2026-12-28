// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// #87: from the web page, a profile whose page couldn't save isn't
// monitored, and one made with the standard settings keeps the page.
func TestWebSaveProfileKeepsThePage(t *testing.T) {
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("DT_LOG_DIR", "")
	os.Unsetenv("DT_LOG_DIR")
	t.Setenv("DT_CONFIG", "")
	os.Unsetenv("DT_CONFIG")

	active := config.ProfileConfigPath(config.DefaultProfile)
	if err := config.SaveConfigSet(active, map[string]string{"WEB_PORT": "8443", "WEB_USER": "tester", config.PlainPasswordKey: "a-long-password-1"}, true); err != nil {
		t.Fatal(err)
	}
	// One made elsewhere with the standard settings: its page is off.
	if _, err := system.ProfileNew("Plain", ""); err != nil {
		t.Fatal(err)
	}
	do := func(req system.WebSaveRequest) system.WebSaveResult {
		req.Kind, req.By = system.WebSaveProfile, "tester from 192.0.2.7"
		var res system.WebSaveResult
		webSaveProfile(active, req, &res)
		return res
	}
	if res := do(system.WebSaveRequest{Action: "use", Name: "plain"}); res.OK || !strings.Contains(res.Error, "the web page is turned off") || !strings.Contains(res.Error, "profile use Plain") {
		t.Fatalf("monitoring a profile with the page off: %+v", res)
	}

	if res := do(system.WebSaveRequest{Action: "new", Name: "Home"}); !res.OK {
		t.Fatalf("new: %+v", res)
	}
	cfg, _, err := config.LoadConfig(config.ProfileConfigPath("Home"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WebPort != 8443 || cfg.WebUser != "tester" || cfg.WebPassHash == "" || cfg.WebSaveOff() != "" {
		t.Fatalf("the new profile's page: port %d, user %q, hash set %v, %q", cfg.WebPort, cfg.WebUser, cfg.WebPassHash != "", cfg.WebSaveOff())
	}
	if b, _ := os.ReadFile(config.ProfileConfigPath("Home")); strings.Contains(string(b), "\nWEB_PASSWORD_HASH=") {
		t.Fatal("the password's hash is in droptrace.conf, not secrets.conf")
	}
	if res := do(system.WebSaveRequest{Action: "use", Name: "Home"}); !res.OK || !res.Restart {
		t.Fatalf("monitoring the new profile: %+v", res)
	}

	// A copy keeps what it copies, and adds nothing.
	if res := do(system.WebSaveRequest{Action: "new", Name: "Copy", Profile: "Plain"}); !res.OK {
		t.Fatalf("copy: %+v", res)
	}
	if cfg, _, _ := config.LoadConfig(config.ProfileConfigPath("Copy")); cfg == nil || cfg.WebPort != 0 {
		t.Fatalf("a copy of Plain got a web page: %+v", cfg)
	}
}

// #109: the helper saves two-step sign-in's secret and recovery codes, and
// nothing else, from a two-step sign-in request.
func TestWebSaveMFA(t *testing.T) {
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	os.Unsetenv("DT_LOG_DIR")
	os.Unsetenv("DT_CONFIG")

	active := config.ProfileConfigPath(config.DefaultProfile)
	if err := config.SaveConfigSet(active, map[string]string{"WEB_PORT": "8443", "WEB_USER": "tester", config.PlainPasswordKey: "a-long-password-1"}, true); err != nil {
		t.Fatal(err)
	}
	do := func(changes map[string]string) system.WebSaveResult {
		var res system.WebSaveResult
		webSaveMFA(active, system.WebSaveRequest{Kind: system.WebSaveMFA, Profile: config.DefaultProfile, Changes: changes, By: "tester from 192.0.2.7"}, &res)
		return res
	}
	secret, _ := config.NewTOTPSecret()
	_, stored, _ := config.NewRecoveryCodes()
	for _, bad := range []map[string]string{
		{},
		{"WEB_TOTP_SECRET": secret, "WEB_RECOVERY_CODES": stored, "WEB_PORT": "1"}, // anything else: refused whole
		{"WEB_RECOVERY_CODES": stored},                                             // codes with no secret
		{"WEB_TOTP_SECRET": "nope", "WEB_RECOVERY_CODES": stored},                  // a bad secret
		{"WEB_TOTP_SECRET": secret, "WEB_RECOVERY_CODES": "x"},                     // bad codes
		{"WEB_TOTP_SECRET": secret},                                                // a secret with no codes
	} {
		if res := do(bad); res.OK {
			t.Errorf("%v was saved", bad)
		}
	}
	if res := do(map[string]string{"WEB_TOTP_SECRET": secret, "WEB_RECOVERY_CODES": stored}); !res.OK || !res.Restart {
		t.Fatalf("setup: %+v", res)
	}
	cfg, _, err := config.LoadConfig(active)
	if err != nil || cfg.WebTOTP != secret || cfg.WebRecovery != stored || cfg.WebPort != 8443 {
		t.Fatalf("after setup: %v %+v", err, cfg)
	}
	if b, _ := os.ReadFile(active); strings.Contains(string(b), secret) {
		t.Fatal("the secret is in droptrace.conf, not secrets.conf")
	}
	_, stored2, _ := config.NewRecoveryCodes()
	if res := do(map[string]string{"WEB_RECOVERY_CODES": stored2}); !res.OK {
		t.Fatalf("new codes: %+v", res)
	}
	if cfg, _, _ := config.LoadConfig(active); cfg.WebTOTP != secret || cfg.WebRecovery != stored2 {
		t.Fatal("new codes changed the secret, or weren't saved")
	}
	if res := do(map[string]string{"WEB_TOTP_SECRET": "", "WEB_RECOVERY_CODES": ""}); !res.OK {
		t.Fatalf("off: %+v", res)
	}
	if cfg, _, _ := config.LoadConfig(active); cfg.WebTOTP != "" || cfg.WebRecovery != "" {
		t.Fatal("still on after off")
	}
	// An ordinary settings save can't set them.
	var res system.WebSaveResult
	webSaveSettings(active, system.WebSaveRequest{Kind: system.WebSaveSettings, Profile: config.DefaultProfile, Changes: map[string]string{"WEB_TOTP_SECRET": secret}}, &res)
	if res.OK || res.Errors["WEB_TOTP_SECRET"] == "" {
		t.Errorf("a settings save set the secret: %+v", res)
	}
}
