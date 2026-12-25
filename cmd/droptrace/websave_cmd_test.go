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

// #118: what the service may ask for while switching automatically: with it
// on only, whatever the web page may do, an existing profile or an automatic
// one, and nothing that carries a setting or deletes logs.
func TestWebSaveAuto(t *testing.T) {
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	os.Unsetenv("DT_LOG_DIR")
	os.Unsetenv("DT_CONFIG")
	if err := config.SaveConfigSet(config.ProfileConfigPath(config.DefaultProfile), map[string]string{"KEEP_DAYS": "33", "ISP_NAME": "HomeISP", "ACCOUNT_NUMBER": "12345"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := system.ProfileNew("work", ""); err != nil {
		t.Fatal(err)
	}
	do := func(action, name string) system.WebSaveResult {
		var res system.WebSaveResult
		webSaveAuto(system.WebSaveRequest{Kind: system.WebSaveAuto, Action: action, Name: name, Changes: map[string]string{"WEB_PORT": "1"}}, &res)
		return res
	}
	for _, a := range []string{"use", "new", "drop"} {
		if res := do(a, "work"); res.OK || !strings.Contains(res.Error, "off") {
			t.Errorf("%s with it off: %+v", a, res)
		}
	}
	if err := config.SetAutoSwitch(true); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"use", "nope"}, {"use", "../work"}, {"use", ""}, {"new", "work"}, {"new", "../x"}, {"new", "default"}, {"new", "-x"},
		{"drop", "work"}, {"drop", "default"}, {"delete", "work"}, {"rename", "work"}, {"auto-off", ""}} {
		if res := do(bad[0], bad[1]); bad[0] == "drop" && bad[1] == "default" && res.OK || bad[1] != "default" && res.OK {
			t.Errorf("%q was done: %+v", bad, res)
		}
	}
	if config.ActiveProfile() != config.DefaultProfile || len(config.ListProfiles()) != 2 {
		t.Fatalf("a refused request changed something: %s, %v", config.ActiveProfile(), config.ListProfiles())
	}
	if res := do("new", "Cafe"); !res.OK || !res.Restart {
		t.Fatalf("new: %+v", res)
	}
	cfg, _, err := config.LoadConfig(config.ProfileConfigPath("Cafe"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KeepDays != 33 || cfg.Service.ISP != "" || cfg.WebPort != 0 || !config.IsAutomatic("Cafe") || config.ActiveProfile() != "Cafe" {
		t.Errorf("the automatic profile: keep %d, ISP %q, port %d, automatic %v, active %s", cfg.KeepDays, cfg.Service.ISP, cfg.WebPort, config.IsAutomatic("Cafe"), config.ActiveProfile())
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(config.ProfileConfigPath("Cafe")), config.FileReport)); strings.Contains(string(b), "12345") {
		t.Error("home's account number was copied")
	}
	if res := do("use", "work"); !res.OK || !res.Restart || config.ActiveProfile() != "work" {
		t.Errorf("use: %+v", res)
	}
	os.MkdirAll(config.ProfileLogDir("Cafe"), 0o750) // Windows makes it when the service starts
	if res := do("drop", "Cafe"); res.OK {
		t.Error("an automatic profile that still has its logs was deleted")
	}
	os.RemoveAll(config.ProfileLogDir("Cafe"))
	if res := do("drop", "Cafe"); !res.OK || res.Restart || config.FindProfile(config.ConfigRoot(), "Cafe") != "" {
		t.Errorf("drop: %+v", res)
	}
}

// From the web page, only an automatic profile can be named while it's
// monitored, and only after the page has its answer.
func TestWebSaveNameAutomatic(t *testing.T) {
	base := t.TempDir()
	t.Setenv("DT_USER_MODE", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	os.Unsetenv("DT_LOG_DIR")
	os.Unsetenv("DT_CONFIG")
	active := config.ProfileConfigPath(config.DefaultProfile)
	if err := config.SaveConfigSet(active, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := system.AutoProfileNew("Cafe"); err != nil {
		t.Fatal(err)
	}
	do := func(action, name, to string) (system.WebSaveResult, func()) {
		var res system.WebSaveResult
		f := webSaveProfile(active, system.WebSaveRequest{Kind: system.WebSaveProfile, Action: action, Name: name, NewName: to, By: "tester"}, &res)
		return res, f
	}
	for _, bad := range []string{"", "default", "a/b"} {
		if res, f := do("rename", "Cafe", bad); res.OK || f != nil {
			t.Errorf("named %q: %+v", bad, res)
		}
	}
	res, f := do("rename", "Cafe", "Corner")
	if !res.OK || f == nil || config.ActiveProfile() != "Cafe" {
		t.Fatalf("naming it: %+v, monitoring %s", res, config.ActiveProfile())
	}
	f()
	if config.ActiveProfile() != "Corner" || config.IsAutomatic("Corner") {
		t.Errorf("after: monitoring %s, automatic %v", config.ActiveProfile(), config.IsAutomatic("Corner"))
	}
	if res, _ := do("rename", "Corner", "Other"); res.OK {
		t.Error("an ordinary profile being monitored was renamed from the web page")
	}
	for _, on := range []bool{true, false} {
		if res, _ := do(map[bool]string{true: "auto-on", false: "auto-off"}[on], "", ""); !res.OK || config.AutoSwitch() != on {
			t.Errorf("turning it %v: %+v", on, res)
		}
	}
}
