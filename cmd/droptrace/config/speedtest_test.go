// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "testing"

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
