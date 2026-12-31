// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"reflect"
	"testing"
)

// SPEEDTEST_PROVIDER, SPEEDTEST_LIBRESPEED and SPEEDTEST_SERVER (#39, #60):
// the default must be Cloudflare or a provider that's on, and LibreSpeed's
// server is needed, and checked, only while it's on.
func TestSpeedTestSettings(t *testing.T) {
	for _, c := range []struct {
		provider, libre, ookla, server string
		ok                             bool
	}{
		{"cloudflare", "", "", "", true},
		{"Cloudflare", "on", "", "https://speed.example.com/backend/", true},
		{"librespeed", "on", "", "https://speed.example.com/backend/", true},
		{"librespeed", "on", "", "http://192.168.1.5/", true}, // check warns
		{"librespeed", "on", "", "", false},
		{"cloudflare", "on", "", "", false}, // on needs its server
		{"librespeed", "off", "", "https://speed.example.com/backend/", false},
		{"librespeed", "", "", "https://speed.example.com/backend/", false},
		{"ookla", "", "on", "", true}, // #54: the CLI is looked for when a test runs
		{"ookla", "", "off", "", false},
		{"speedof", "", "", "", false},
		{"cloudflare", "", "maybe", "", false},
		{"cloudflare", "on", "", "speed.example.com", false},
		{"cloudflare", "on", "", "ftp://speed.example.com/", false},
		{"cloudflare", "on", "", "https://user:pass@speed.example.com/", false},
		{"cloudflare", "on", "", "https://speed.example.com/backend/garbage.php", false},
		{"cloudflare", "on", "", "https://speed.example.com/?x=1", false},
		{"cloudflare", "off", "", "ftp://speed.example.com/", true}, // kept while it's off, not used
	} {
		cfg, err := BuildConfig(map[string]string{"SPEEDTEST_PROVIDER": c.provider, "SPEEDTEST_LIBRESPEED": c.libre, "SPEEDTEST_OOKLA": c.ookla, "SPEEDTEST_SERVER": c.server}, false)
		if (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
		if err == nil && (cfg.SpeedLibre != (c.libre == "on") || cfg.SpeedOokla != (c.ookla == "on")) {
			t.Errorf("%+v: LibreSpeed %v, Ookla %v", c, cfg.SpeedLibre, cfg.SpeedOokla)
		}
	}
}

// SPEEDTEST_OOKLA_ACCEPT is off unless turned on; SPEEDTEST_OOKLA_SERVER is
// an ID or empty, checked while Ookla is on (#54, #60).
func TestOoklaSettings(t *testing.T) {
	cfg, err := BuildConfig(map[string]string{}, false)
	if err != nil || cfg.OoklaAccept || cfg.OoklaServer != "" || cfg.SpeedOokla || cfg.SpeedLibre {
		t.Fatalf("defaults: %v %+v", err, cfg)
	}
	cfg, err = BuildConfig(map[string]string{"SPEEDTEST_OOKLA": "on", "SPEEDTEST_OOKLA_ACCEPT": "on", "SPEEDTEST_OOKLA_SERVER": " 12345 "}, false)
	if err != nil || !cfg.OoklaAccept || cfg.OoklaServer != "12345" {
		t.Errorf("on, 12345: %v %v %q", err, cfg.OoklaAccept, cfg.OoklaServer)
	}
	for _, bad := range []string{"abc", "0", "-5", "+5", "1234567890", "12 34", "--accept-license"} {
		if _, err := BuildConfig(map[string]string{"SPEEDTEST_OOKLA": "on", "SPEEDTEST_OOKLA_SERVER": bad}, false); err == nil {
			t.Errorf("server %q accepted", bad)
		}
		if _, err := BuildConfig(map[string]string{"SPEEDTEST_OOKLA_SERVER": bad}, false); err != nil {
			t.Errorf("server %q, with Ookla off: %v", bad, err)
		}
	}
	if _, err := BuildConfig(map[string]string{"SPEEDTEST_OOKLA_ACCEPT": "maybe"}, false); err == nil {
		t.Errorf("accept maybe accepted")
	}
}

// SPEEDTEST_TIMES, SPEEDTEST_SCHEDULE_TEST and the plan's speeds (#162).
func TestSpeedScheduleSettings(t *testing.T) {
	cfg, err := BuildConfig(map[string]string{}, false)
	if err != nil || cfg.SpeedSchedule || cfg.SpeedFull || !reflect.DeepEqual(cfg.SpeedTimes, []int{450, 780, 1170, 1290}) {
		t.Fatalf("defaults: %v, on %v, full %v, %v", err, cfg.SpeedSchedule, cfg.SpeedFull, cfg.SpeedTimes)
	}
	for in, want := range map[string][]int{
		"21:30, 7:30":  {450, 1290}, // in order
		"00:00, 23:30": {0, 1410},
		"":             nil,
	} {
		if got, err := ParseSpeedTimes(in); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"7", "24:00", "7:30pm", "07:30, 07:45", "00:10, 23:50", "07:30, 07:30", "1:00,2:00,3:00,4:00,5:00,6:00,7:00,8:00,9:00"} {
		if got, err := ParseSpeedTimes(bad); err == nil {
			t.Errorf("%q accepted as %v", bad, got)
		}
	}
	if _, err := BuildConfig(map[string]string{"SPEEDTEST_SCHEDULE": "on", "SPEEDTEST_TIMES": " "}, false); err == nil {
		t.Error("a schedule with no times was accepted")
	}
	if cfg, err := BuildConfig(map[string]string{"SPEEDTEST_SCHEDULE": "on", "SPEEDTEST_SCHEDULE_TEST": "Full"}, false); err != nil || !cfg.SpeedSchedule || !cfg.SpeedFull {
		t.Errorf("on, full: %v %+v", err, cfg)
	}
	if _, err := BuildConfig(map[string]string{"SPEEDTEST_SCHEDULE_TEST": "standard"}, false); err == nil {
		t.Error("SPEEDTEST_SCHEDULE_TEST=standard accepted")
	}

	if cfg, err := BuildConfig(map[string]string{"PLAN_DOWN": "100", "PLAN_UP": " 17.5 "}, false); err != nil || cfg.Service.Plan() != "100 Mbps down, 17.5 Mbps up" || cfg.Service.Empty() {
		t.Errorf("plan: %v %q", err, cfg.Service.Plan())
	}
	for _, bad := range []string{"0", "-5", "fast", "NaN", "Inf", "100/20", "200000"} {
		if _, err := BuildConfig(map[string]string{"PLAN_DOWN": bad}, false); err == nil {
			t.Errorf("PLAN_DOWN=%q accepted", bad)
		}
	}
}
