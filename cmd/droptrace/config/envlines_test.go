// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os/exec"
	"strings"
	"testing"
)

// linesFor runs RunningChanges and EnvLines as the web page's Settings does.
func linesFor(t *testing.T, files, values map[string]string) map[string]EnvLine {
	t.Helper()
	cfg, err := BuildConfig(files, true)
	if err != nil {
		t.Fatal(err)
	}
	changes, check := cfg.RunningChanges(values)
	if _, err := BuildConfig(check, false); err != nil {
		t.Fatal(err)
	}
	out := map[string]EnvLine{}
	for _, l := range cfg.EnvLines(changes, files) {
		if _, twice := out[l.Name]; twice {
			t.Errorf("%s is there twice", l.Name)
		}
		out[l.Name] = l
	}
	return out
}

// Each change is a variable to add, one to replace, or one to remove, by
// what the container's environment and files have (#176).
func TestEnvLines(t *testing.T) {
	t.Setenv("DT_KEEP_DAYS", "30")
	t.Setenv("DT_DISK_MIN_FREE", "1G")
	t.Setenv("DT_MAX_LOG_SIZE", "500M")
	files := map[string]string{"IPV6": "off", "MAX_LOG_SIZE": "2G", "CUSTOMER_NAME": "A Person"}
	got := linesFor(t, files, map[string]string{
		"KEEP_DAYS":     "60",                            // set: replace
		"DISK_MIN_FREE": SettingDefault("DISK_MIN_FREE"), // back to the default: remove
		"MAX_LOG_SIZE":  "2G",                            // back to the file's: remove
		"IPV6":          SettingDefault("IPV6"),          // the file has another: the default must be said
		"CUSTOMER_NAME": "",                              // empty over the file's
		"ISP_NAME":      `It's $5 a \ month`,             // new, with what each format must escape
		"TARGETS":       SettingDefault("TARGETS"),       // unchanged
	})
	want := map[string]string{"DT_KEEP_DAYS": "replace", "DT_DISK_MIN_FREE": "remove", "DT_MAX_LOG_SIZE": "remove",
		"DT_IPV6": "add", "DT_CUSTOMER_NAME": "add", "DT_ISP_NAME": "add"}
	if len(got) != len(want) {
		t.Errorf("got %d lines, want %d: %+v", len(got), len(want), got)
	}
	for k, a := range want {
		if got[k].Action != a {
			t.Errorf("%s: %q, want %q", k, got[k].Action, a)
		}
	}
	if l := got["DT_KEEP_DAYS"]; l.Compose != `DT_KEEP_DAYS: "60"` || l.Run != `-e DT_KEEP_DAYS='60'` || l.Value != "60" {
		t.Errorf("%+v", l)
	}
	if l := got["DT_DISK_MIN_FREE"]; l.Compose != "" || l.Run != "" || l.Value != "" {
		t.Errorf("a variable to remove has a value: %+v", l)
	}
	l := got["DT_ISP_NAME"]
	if l.Compose != `DT_ISP_NAME: "It's $$5 a \\ month"` || l.Value != `It's $5 a \ month` {
		t.Errorf("%+v", l)
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		b, err := exec.Command(sh, "-c", "printf %s "+strings.TrimPrefix(l.Run, "-e ")).Output() // #nosec G204 -- a test's own text
		if err != nil || string(b) != `DT_ISP_NAME=It's $5 a \ month` {
			t.Errorf("a shell reads %s as %q (%v)", l.Run, b, err)
		}
	}
}

// A secret is never in the lines, only its place: its name in .env.
func TestEnvLinesSecrets(t *testing.T) {
	t.Setenv("DT_WEB_USER", "me")
	t.Setenv("DT_WEB_PASSWORD", "hunter2")
	t.Setenv("DT_ALERT_1_TYPE", "ntfy")
	t.Setenv("DT_ALERT_1_URL", "https://ntfy.sh/hunter2")
	t.Setenv("DT_ALERT_3_TYPE", "discord")
	t.Setenv("DT_ALERT_3_URL", "https://discord.example/hunter2")
	got := linesFor(t, nil, map[string]string{
		"WEB_PASSWORD":     "hunter2-new", // the page never sends one; ignored if it does
		"ALERT_1_SEVERITY": "high",        // an edit: its URL stays as it is
		"ALERT_1_URL":      "",
		"ALERT_2_TYPE":     "email", "ALERT_2_SMTP_HOST": "mail.example", "ALERT_2_SMTP_USER": "me@example.com",
		"ALERT_2_FROM": "me@example.com", "ALERT_2_TO": "me@example.com",
		"ALERT_3_TYPE": "", // removed
	})
	for name, l := range got {
		if strings.Contains(l.Compose+l.Run+l.Value, "hunter2") {
			t.Errorf("%s holds a secret: %+v", name, l)
		}
	}
	if _, ok := got["DT_WEB_PASSWORD"]; ok {
		t.Error("the web password is in the lines")
	}
	if _, ok := got["DT_ALERT_1_URL"]; ok {
		t.Error("an edited channel's URL is in the lines, though it didn't change")
	}
	if l := got["DT_ALERT_2_PASSWORD"]; l.Action != "add" || !l.Secret || l.Value != "" ||
		l.Compose != `DT_ALERT_2_PASSWORD: "${DROPTRACE_ALERT_2_PASSWORD}"` || l.Run != "-e DT_ALERT_2_PASSWORD" || l.Dotenv != "DROPTRACE_ALERT_2_PASSWORD" {
		t.Errorf("%+v", l)
	}
	for _, k := range []string{"DT_ALERT_3_TYPE", "DT_ALERT_3_URL"} {
		if got[k].Action != "remove" {
			t.Errorf("%s: %+v, want it removed", k, got[k])
		}
	}
}

// The printed variables do what the page showed: a container started with
// them runs with the same settings. A rule of the person's own is one too.
func TestEnvLinesRoundTrip(t *testing.T) {
	files := map[string]string{"EVENT_MINE": "low | any target | loss over 20% for 5m"}
	if _, err := BuildConfig(files, false); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"EVENT_MINE": "", "KEEP_DAYS": "45", "SPEEDTEST_SCHEDULE": "on", "TIMEZONE": "Australia/Perth"}
	for _, l := range linesFor(t, files, values) {
		t.Setenv(l.Name, l.Value)
	}
	cfg, err := BuildConfig(files, true)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range values {
		if cfg.Raw[k] != v {
			t.Errorf("%s = %q, want %q", k, cfg.Raw[k], v)
		}
	}
	if len(linesFor(t, files, values)) != 0 {
		t.Error("there's still something to change")
	}
}
