// SPDX-License-Identifier: GPL-3.0-or-later

package backend

import (
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The web page doesn't start without a login (WEB_USER and a password) unless
// WEB_NO_LOGIN is yes. WEB_USER alone isn't a login (#9).
func TestWebNeedsLogin(t *testing.T) {
	cases := []struct {
		port          int
		user, hash    string
		noLogin, want bool
	}{
		{0, "", "", false, false},
		{443, "", "", false, true},
		{443, "", "", true, false},
		{443, "paul", "", false, true},
		{443, "paul", "", true, false},
		{443, "paul", "pbkdf2-sha256$x", false, false},
	}
	for _, c := range cases {
		cfg := &config.Config{WebPort: c.port, WebUser: c.user, WebPassHash: c.hash, WebNoLogin: c.noLogin}
		if got := web.WebNeedsLogin(cfg); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
		if c.want {
			if stop, err := web.StartWebServer(cfg, nil); err == nil || stop != nil {
				t.Errorf("%+v: the page started without a login", c)
			}
		}
	}
	if _, err := config.BuildConfig(map[string]string{"WEB_NO_LOGIN": "maybe"}, false); err == nil {
		t.Error("WEB_NO_LOGIN=maybe should be refused")
	}
}
