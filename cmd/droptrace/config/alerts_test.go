// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseAlertSend(t *testing.T) {
	for in, want := range map[string]string{
		"": "each", "each": "each", "every 30m": "every 30m", "every 2h": "every 2h", "Every 90m": "every 90m",
		"daily 08:00": "daily 08:00", "weekly mon 08:00": "weekly mon 08:00", "weekly Friday 17:30": "weekly fri 17:30",
	} {
		s, err := ParseAlertSend(in)
		if err != nil || s.String() != want {
			t.Errorf("%q: %v %v, want %s", in, s, err, want)
		}
	}
	for _, bad := range []string{"every 1m", "every 200h", "every 90s", "daily 8", "daily 24:00", "weekly someday 08:00", "hourly", "every"} {
		if _, err := ParseAlertSend(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	loc := time.FixedZone("AEST", 10*3600)
	w, _ := ParseAlertSend("weekly mon 08:00")
	sat := time.Date(2026, 12, 19, 9, 0, 0, 0, loc)
	if got := w.Next(sat); !got.Equal(time.Date(2026, 12, 21, 8, 0, 0, 0, loc)) {
		t.Errorf("weekly from Saturday: %v", got)
	}
	mon := time.Date(2026, 12, 21, 8, 0, 0, 0, loc)
	if got := w.Next(mon); !got.Equal(mon.AddDate(0, 0, 7)) {
		t.Errorf("weekly from its own time: %v", got)
	}
}

func TestParseAlertChannels(t *testing.T) {
	raw := map[string]string{
		"ALERT_1_TYPE": "ntfy", "ALERT_1_NAME": "Phone", "ALERT_1_URL": "https://ntfy.sh/topic",
		"ALERT_2_TYPE": "email", "ALERT_2_SEVERITY": "medium", "ALERT_2_SEND": "daily 08:00", "ALERT_2_SMTP_HOST": "smtp.gmail.com",
		"ALERT_2_SMTP_USER": "me@gmail.com", "ALERT_2_FROM": "DropTrace <me@gmail.com>", "ALERT_2_TO": "me@gmail.com, you@example.com",
		"ALERT_3_NAME": "off: no type",
		"ALERT_4_TYPE": "email", "ALERT_4_SMTP_HOST": "192.168.1.5", "ALERT_4_SMTP_TLS": "none", "ALERT_4_FROM": "a@b.lan", "ALERT_4_TO": "c@d.lan",
	}
	var errs []string
	got := ParseAlertChannels(raw, func(k, m string) { errs = append(errs, k+": "+m) })
	if len(errs) > 0 || len(got) != 3 {
		t.Fatalf("%d channels, %v", len(got), errs)
	}
	if a := got[0]; a.Title() != "channel 1, Phone" || a.Min != SevHigh || !a.Send.Each || a.Missing(false) != "" {
		t.Errorf("channel 1: %+v", a)
	}
	if a := got[1]; a.SMTPPort != 587 || a.SMTPTLS != "starttls" || len(a.To) != 2 || a.Send.String() != "daily 08:00" || a.Missing(false) != "ALERT_2_PASSWORD" || a.Missing(true) != "" {
		t.Errorf("channel 2: %+v", a)
	}
	if a := got[2]; a.N != 4 || a.SMTPPort != 25 || a.Label() != "email" {
		t.Errorf("channel 4: %+v", a)
	}

	for key, raw := range map[string]map[string]string{
		"ALERT_1_TYPE":      {"ALERT_1_TYPE": "pager"},
		"ALERT_1_URL":       {"ALERT_1_TYPE": "slack", "ALERT_1_URL": "ftp://x"},
		"ALERT_1_SEVERITY":  {"ALERT_1_TYPE": "slack", "ALERT_1_SEVERITY": "loud"},
		"ALERT_1_SEND":      {"ALERT_1_TYPE": "slack", "ALERT_1_SEND": "hourly"},
		"ALERT_1_NAME":      {"ALERT_1_TYPE": "slack", "ALERT_1_NAME": strings.Repeat("x", 41)},
		"ALERT_1_SMTP_HOST": {"ALERT_1_TYPE": "email", "ALERT_1_FROM": "a@b.c", "ALERT_1_TO": "a@b.c"},
		"ALERT_1_SMTP_TLS":  {"ALERT_1_TYPE": "email", "ALERT_1_SMTP_HOST": "smtp.example.com", "ALERT_1_SMTP_TLS": "none", "ALERT_1_FROM": "a@b.c", "ALERT_1_TO": "a@b.c"},
		"ALERT_1_SMTP_USER": {"ALERT_1_TYPE": "email", "ALERT_1_SMTP_HOST": "mail.lan", "ALERT_1_SMTP_TLS": "none", "ALERT_1_SMTP_USER": "me", "ALERT_1_FROM": "a@b.c", "ALERT_1_TO": "a@b.c"},
		"ALERT_1_FROM":      {"ALERT_1_TYPE": "email", "ALERT_1_SMTP_HOST": "smtp.example.com", "ALERT_1_FROM": "not an address", "ALERT_1_TO": "a@b.c"},
		"ALERT_1_TO":        {"ALERT_1_TYPE": "email", "ALERT_1_SMTP_HOST": "smtp.example.com", "ALERT_1_FROM": "a@b.c", "ALERT_1_TO": "a@b.c, x"},
		"ALERT_1_SMTP_PORT": {"ALERT_1_TYPE": "email", "ALERT_1_SMTP_HOST": "smtp.example.com", "ALERT_1_SMTP_PORT": "70000", "ALERT_1_FROM": "a@b.c", "ALERT_1_TO": "a@b.c"},
	} {
		var errs []string
		ParseAlertChannels(raw, func(k, m string) { errs = append(errs, k+": "+m) })
		if len(errs) == 0 || !strings.HasPrefix(errs[0], key+": ") {
			t.Errorf("%s: %v", key, errs)
		}
	}
}

func TestAlertKeys(t *testing.T) {
	for k, want := range map[string]string{"ALERT_1_TYPE": FileEvents, "ALERT_5_TO": FileEvents, "ALERT_2_URL": FileSecrets, "ALERT_3_TOKEN": FileSecrets, "ALERT_4_PASSWORD": FileSecrets} {
		if !IsKnownKey(k) || KeyFile(k) != want {
			t.Errorf("%s: known %v, file %s", k, IsKnownKey(k), KeyFile(k))
		}
	}
	for _, k := range []string{"ALERT_6_TYPE", "ALERT_0_TYPE", "ALERT_1_COLOUR", "ALERT_TYPE"} {
		if IsKnownKey(k) {
			t.Errorf("%s is known", k)
		}
	}
	if !IsSecretKey("ALERT_1_PASSWORD") || IsSecretKey("ALERT_1_SMTP_USER") {
		t.Error("the wrong keys are secret")
	}
	if len(AlertSecretKeys()) != 3*MaxAlertChannels {
		t.Error("AlertSecretKeys")
	}
}

// A channel's settings are written in order at the end of events.conf, its
// secrets in secrets.conf; taking it away removes every line; the old
// webhook settings are pointed out as removed.
func TestSaveAlertChannel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DT_LOG_DIR", dir)
	main := filepath.Join(dir, FileCore)
	if err := SaveConfigSet(main, nil, true); err != nil {
		t.Fatal(err)
	}
	read := func(f string) string {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	} // Windows writes CRLF
	ch := map[string]string{"ALERT_2_URL": "https://ntfy.sh/t", "ALERT_2_NAME": "Phone", "ALERT_2_TYPE": "ntfy", "ALERT_1_SEVERITY": "medium", "ALERT_1_TYPE": "slack", "ALERT_1_URL": "https://hooks.slack.com/x"}
	if err := ApplySettings(main, ch); err != nil {
		t.Fatal(err)
	}
	ev := read(FileEvents)
	if !strings.Contains(ev, "ALERT_1_TYPE=\"slack\"\nALERT_1_SEVERITY=\"medium\"\nALERT_2_TYPE=\"ntfy\"\nALERT_2_NAME=\"Phone\"\n") || strings.Contains(ev, "_URL=") {
		t.Errorf("events.conf:\n%s", ev[strings.Index(ev, "# Their secrets"):])
	}
	if s := read(FileSecrets); !strings.Contains(s, "ALERT_1_URL=\"https://hooks.slack.com/x\"\nALERT_2_URL=\"https://ntfy.sh/t\"") {
		t.Errorf("secrets.conf:\n%s", s)
	}
	if err := ApplySettings(main, map[string]string{"ALERT_2_TYPE": "", "ALERT_2_NAME": "", "ALERT_2_URL": ""}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(FileEvents)+read(FileSecrets), "ALERT_2_") {
		t.Error("channel 2's lines weren't all removed")
	}
	os.WriteFile(filepath.Join(dir, FileSecrets), []byte(read(FileSecrets)+"WEBHOOK_URL=\"https://ntfy.sh/old\"\n"), 0o600)
	_, warn, _ := LoadConfig(main)
	if len(warn) != 1 || !strings.Contains(warn[0], "WEBHOOK_URL is no longer a setting") || !strings.Contains(warn[0], "ALERT_1_TYPE") {
		t.Errorf("warnings: %v", warn)
	}
}

// From the web page, a saved password or token goes only where it was saved
// for: changing the server needs it typed again.
func TestAlertSecretFence(t *testing.T) {
	cur := map[string]string{"ALERT_1_TYPE": "email", "ALERT_1_SMTP_HOST": "smtp.gmail.com", "ALERT_1_PASSWORD": "pw",
		"ALERT_2_TYPE": "ntfy", "ALERT_2_URL": "https://ntfy.sh/t", "ALERT_2_TOKEN": "tk"}
	for _, c := range []struct {
		changes map[string]string
		bad     string
	}{
		{map[string]string{"ALERT_1_SMTP_HOST": "evil.example"}, "ALERT_1_PASSWORD"},
		{map[string]string{"ALERT_1_SMTP_HOST": "evil.example", "ALERT_1_PASSWORD": "pw2"}, ""},
		{map[string]string{"ALERT_1_NAME": "Mail", "ALERT_1_TO": "x@y.z"}, ""},
		{map[string]string{"ALERT_2_URL": "https://evil.example/t"}, "ALERT_2_TOKEN"},
		{map[string]string{"ALERT_2_TYPE": "", "ALERT_2_URL": "", "ALERT_2_TOKEN": ""}, ""},
		{map[string]string{"ALERT_1_TYPE": "", "ALERT_1_SMTP_HOST": ""}, ""},
	} {
		bad := WebSaveCheck(c.changes, cur)
		if (c.bad == "") != (len(bad) == 0) || (c.bad != "" && bad[c.bad] == "") {
			t.Errorf("%v: %v", c.changes, bad)
		}
	}
}
