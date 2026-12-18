// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// testPasswordHash makes a WEB_PASSWORD_HASH for tests.
func testPasswordHash(t *testing.T, pw string) string {
	t.Helper()
	h, err := config.HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// keepZone puts time.Local back after a test (the Viewer sets it).
func keepZone(t *testing.T) {
	loc := time.Local
	t.Cleanup(func() { time.Local = loc })
}

// writeTwoDropouts writes a raw log for an hour from 10:00 on 4 December
// 2026, as the program writes it, with two dropouts (11 and 33 seconds).
func writeTwoDropouts(t *testing.T, dir string) {
	t.Helper()
	cfg, err := config.BuildConfig(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := logstore.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	start := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	store.StartRaw(start, logstore.SettingsLine(cfg, false))
	for d := time.Second; d <= time.Hour; d += time.Second {
		down := (d >= 10*time.Minute && d < 10*time.Minute+11*time.Second) || (d >= 30*time.Minute && d < 30*time.Minute+33*time.Second)
		var rs []logstore.Reply
		for _, tg := range cfg.Targets {
			r := logstore.Reply{IP: tg.IP.String(), RTT: 12}
			if down {
				r = logstore.Reply{IP: tg.IP.String(), Fail: logstore.NoReply}
			}
			rs = append(rs, r)
		}
		store.Raw(start.Add(d), logstore.PingLine(rs))
	}
}
