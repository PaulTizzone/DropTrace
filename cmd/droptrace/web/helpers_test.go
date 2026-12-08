package web

import (
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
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

// scriptsDay is a day of the scripts' log, with two dropouts.
const scriptsDay = `[2026-12-04 10:00:00 +1100] MONITOR STARTED (DropTrace v0.2.0, scripts, log format 2; targets 8.8.8.8 (Google); ping every 1s, timeout 1s; traceroute every 300s, 20 hops max; dropout after 3 missed in a row)
[2026-12-04 10:00:01 +1100] TRACEROUTE (startup) to 8.8.8.8, 20 hops max: reached the target
     1  192.168.1.1      0.4 ms
     2  *
     3  8.8.8.8          11.9 ms
[2026-12-04 10:01:00 +1100] SUMMARY 10:00 8.8.8.8 (Google) - sent 59, replies 59, lost 0 (0.0%), rtt min/avg/max 10.1/12.4/20.0 ms, jitter 1.2 ms
[2026-12-04 10:01:10 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:11 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:12 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:12 +1100] *** DROPOUT DETECTED *** (first missed ping at 10:01:09)
[2026-12-04 10:01:13 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 10:01:20 +1100] *** CONNECTION RESTORED *** (down for 11s)
[2026-12-04 10:02:00 +1100] SUMMARY 10:01 8.8.8.8 (Google) - sent 60, replies 56, lost 4 (6.7%), rtt min/avg/max 10.0/12.0/30.0 ms, jitter 2.0 ms
[2026-12-04 23:59:58 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-04 23:59:59 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-05 00:00:00 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-12-05 00:00:00 +1100] *** DROPOUT DETECTED *** (first missed ping at 23:59:57)
[2026-12-05 00:00:00 +1100] SUMMARY 23:59 8.8.8.8 (Google) - sent 60, replies 57, lost 3 (5.0%), rtt min/avg/max 10.0/12.0/30.0 ms, jitter 2.0 ms
`
