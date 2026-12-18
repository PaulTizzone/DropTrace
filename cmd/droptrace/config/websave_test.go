// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The web page's save is fenced (#80): what it may never change, what it may
// change only one way, and LOG_DIR only inside the standard logs folder.
func TestWebSaveCheck(t *testing.T) {
	_, logs := profileEnv(t)
	cur := map[string]string{"WEB_SETTINGS": "on", "WEB_CERT": "", "WEB_KEY": "", "WEB_PASSWORD_HASH": "pbkdf2-sha256$600000$x$y", "WEB_TLS": "on", "WEB_PORT": "443", "WEB_FIREWALL": "on"}
	for _, tc := range []struct {
		key, val string
		ok       bool
	}{
		{"KEEP_DAYS", "60", true},
		{"WEBHOOK_URL", "https://ntfy.sh/x", true},
		{"WEB_PORT", "8443", false}, // the firewall rule follows it
		{"WEB_PORT", "443", true},   // unchanged
		{"WEB_REDIRECT_PORT", "8080", false},
		{"WEB_FIREWALL", "off", false},
		{"WEB_FIREWALL", "on", true},
		{"WEB_USER", "someone", true},
		{"EVENT_HEAVY_PACKET_LOSS", "medium | loss > 10% for 1m", true},
		{"WEB_PASSWORD", "a new password", true},
		{"WEB_PASSWORD", "", false},
		{"WEB_SETTINGS", "off", false},
		{"WEB_SETTINGS", "on", true}, // unchanged
		{"WEB_CERT", "/etc/shadow", false},
		{"WEB_KEY", "/etc/shadow", false},
		{"WEB_PASSWORD_HASH", "pbkdf2-sha256$600000$a$b", false},
		{"WEB_TLS", "off", false},
		{"WEB_TLS", "on", true}, // unchanged
		{"WEB_NO_LOGIN", "yes", false},
		{"WEB_NO_LOGIN", "no", true},
		{"NOT_A_SETTING", "x", false},
		{"LOG_DIR", "", true},
		{"LOG_DIR", filepath.Join(logs, "elsewhere"), true},
		{"LOG_DIR", filepath.Join(logs, "a", "b"), false}, // one level only
		{"LOG_DIR", logs, false},
		{"LOG_DIR", filepath.Join(logs, "..", "etc"), false},
		{"LOG_DIR", filepath.Join(logs, "x") + string(filepath.Separator) + ".." + string(filepath.Separator) + "y", false},
		{"LOG_DIR", filepath.Dir(logs), false},
		{"LOG_DIR", "relative/logs", false},
		{"LOG_DIR", filepath.Join(logs, "%TEMP%"), false},
		{"LOG_DIR", filepath.Join(logs, "$HOME"), false},
	} {
		bad := WebSaveCheck(map[string]string{tc.key: tc.val}, cur)
		if (len(bad) == 0) != tc.ok {
			t.Errorf("%s=%q: refused %v, want ok=%v", tc.key, tc.val, bad, tc.ok)
		}
	}
}

// A link on the way to LOG_DIR is refused: root would follow it.
func TestWebLogDirNoLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need an administrator on Windows")
	}
	_, logs := profileEnv(t)
	os.MkdirAll(logs, 0o755)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(logs, "link")); err != nil {
		t.Fatal(err)
	}
	if err := WebLogDirOK(filepath.Join(logs, "link")); err == nil {
		t.Error("a link was allowed")
	}
	os.WriteFile(filepath.Join(logs, "file"), nil, 0o644)
	if err := WebLogDirOK(filepath.Join(logs, "file")); err == nil {
		t.Error("a file was allowed")
	}
	os.MkdirAll(filepath.Join(logs, "real"), 0o755)
	if err := WebLogDirOK(filepath.Join(logs, "real")); err != nil {
		t.Errorf("a plain folder: %v", err)
	}
}
