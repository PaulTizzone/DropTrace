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
		{"ookla", "", false},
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
