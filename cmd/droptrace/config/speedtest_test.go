package config

import "testing"

// SPEEDTEST_PROVIDER and SPEEDTEST_SERVER (#39).
func TestSpeedTestSettings(t *testing.T) {
	for _, c := range []struct {
		provider, server string
		ok               bool
	}{
		{"cloudflare", "", true},
		{"Cloudflare", "https://speed.example.com/backend/", true},
		{"librespeed", "https://speed.example.com/backend/", true},
		{"librespeed", "http://192.168.1.5/", true}, // check warns
		{"librespeed", "", false},
		{"ookla", "", true}, // #54: the CLI is looked for when a test runs
		{"speedof", "", false},
		{"cloudflare", "speed.example.com", false},
		{"cloudflare", "ftp://speed.example.com/", false},
		{"cloudflare", "https://user:pass@speed.example.com/", false},
		{"cloudflare", "https://speed.example.com/backend/garbage.php", false},
		{"cloudflare", "https://speed.example.com/?x=1", false},
	} {
		_, err := BuildConfig(map[string]string{"SPEEDTEST_PROVIDER": c.provider, "SPEEDTEST_SERVER": c.server}, false)
		if (err == nil) != c.ok {
			t.Errorf("%q, %q: %v", c.provider, c.server, err)
		}
	}
}

// SPEEDTEST_OOKLA_ACCEPT is off unless turned on; SPEEDTEST_OOKLA_SERVER is
// an ID or empty (#54).
func TestOoklaSettings(t *testing.T) {
	cfg, err := BuildConfig(map[string]string{}, false)
	if err != nil || cfg.OoklaAccept || cfg.OoklaServer != "" {
		t.Fatalf("defaults: %v %v %q", err, cfg.OoklaAccept, cfg.OoklaServer)
	}
	cfg, err = BuildConfig(map[string]string{"SPEEDTEST_OOKLA_ACCEPT": "on", "SPEEDTEST_OOKLA_SERVER": " 12345 "}, false)
	if err != nil || !cfg.OoklaAccept || cfg.OoklaServer != "12345" {
		t.Errorf("on, 12345: %v %v %q", err, cfg.OoklaAccept, cfg.OoklaServer)
	}
	for _, bad := range []string{"abc", "0", "-5", "+5", "1234567890", "12 34", "--accept-license"} {
		if _, err := BuildConfig(map[string]string{"SPEEDTEST_OOKLA_SERVER": bad}, false); err == nil {
			t.Errorf("server %q accepted", bad)
		}
	}
	if _, err := BuildConfig(map[string]string{"SPEEDTEST_OOKLA_ACCEPT": "maybe"}, false); err == nil {
		t.Errorf("accept maybe accepted")
	}
}
