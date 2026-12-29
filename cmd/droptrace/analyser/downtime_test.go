// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"math/rand"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// minuteTotals adds up what the charts are drawn from: the minutes' time
// down and pings lost.
func minuteTotals(mins []logstore.Rec) (down, lost int) {
	for _, m := range mins {
		down += m.Down
		if m.I != nil {
			lost += m.I.Sent - m.I.Recv
		}
	}
	return down, lost
}

func dropoutSecs(events []logstore.Rec) (n int, secs float64) {
	for _, e := range pick(events, "dropout") {
		n, secs = n+1, secs+e.Dur
	}
	return n, secs
}

// Only a logged dropout is time down: fewer rounds than that are packet loss,
// in the minute each was in, wherever the streak falls (#127).
func TestShortMissesAreLoss(t *testing.T) {
	const targets = 3
	for _, c := range []struct {
		missed int
		drop   bool
	}{{1, false}, {2, false}, {3, true}, {61, true}, {200, true}} {
		for _, into := range []int{20, 58, 59, 60} { // up rounds in the hour's last minute first
			t.Run(fmt.Sprintf("%d missed after %d", c.missed, into), func(t *testing.T) {
				lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
				lg.start()
				lg.rounds(60+into-1, true)
				from := lg.now.Add(time.Second)
				lg.rounds(c.missed, false)
				lg.rounds(300, true)
				mins, events := readWhole(lg.cfg, []string{"2026-12-04"})
				down, lost := minuteTotals(mins)
				n, secs := dropoutSecs(events)
				if !c.drop {
					if n != 0 || down != 0 || lost != c.missed*targets {
						t.Errorf("%d dropouts, %ds down, %d pings lost", n, down, lost)
					}
					for _, m := range mins {
						want := 0
						for i := range c.missed {
							if from.Add(time.Duration(i)*time.Second).Unix()/60*60 == m.U {
								want += targets
							}
						}
						if got := m.I.Sent - m.I.Recv; got != want {
							t.Errorf("minute %s lost %d, not %d", time.Unix(m.U, 0).Format("15:04"), got, want)
						}
					}
					return
				}
				if n != 1 || int(secs) != c.missed || down != c.missed || lost != 0 {
					t.Errorf("%d dropouts of %vs in all, %ds down, %d pings lost", n, secs, down, lost)
				}
			})
		}
	}
}

// Misses still undecided when the monitor stops, is killed or pauses are
// packet loss: no dropout was logged for them (#127).
func TestShortMissesAtTheEnd(t *testing.T) {
	for _, end := range []string{"stop", "killed", "sleep", "gap"} {
		t.Run(end, func(t *testing.T) {
			lg := newLiveLog(t, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
			lg.start()
			lg.rounds(119, true)
			lg.rounds(2, false) // the second is in the next minute
			switch end {
			case "stop":
				lg.store.Raw(lg.now, logstore.StopLine(2*time.Minute))
			case "killed":
				lg.now = lg.now.Add(5 * time.Second)
				lg.start()
			case "sleep":
				lg.store.Raw(lg.now, logstore.SleepLine())
				lg.now = lg.now.Add(time.Hour)
				lg.store.Raw(lg.now, logstore.ResumeLine(time.Hour))
			case "gap":
				lg.now = lg.now.Add(time.Hour)
			}
			if end != "stop" {
				lg.rounds(200, true)
			}
			mins, events := readWhole(lg.cfg, []string{"2026-12-04"})
			down, lost := minuteTotals(mins)
			if n, _ := dropoutSecs(events); n != 0 || down != 0 || lost != 6 {
				t.Errorf("%d dropouts, %ds down, %d pings lost", n, down, lost)
			}
		})
	}
}

// Over a long, patchy log the minutes add up to the dropouts exactly, for
// IPv4 and IPv6, and each minute is given out once, in order.
func TestMinutesAddUpToDropouts(t *testing.T) {
	lg := newLiveLog(t, time.Date(2026, 12, 4, 1, 0, 0, 0, time.Local))
	lg.cfg.Targets6 = []config.Target{{IP: net.ParseIP("2001:4860:4860::8888"), Label: "Google"}}
	lg.start()
	rnd := rand.New(rand.NewSource(127)) // #nosec G404 -- a test's made-up rounds, the same each run
	wrote := 0
	for wrote < 20000 {
		n, ok4, ok6 := 1+rnd.Intn(90), rnd.Intn(2) == 0, rnd.Intn(2) == 0
		if rnd.Intn(2) == 0 {
			n = 1 + rnd.Intn(4)
		}
		for range n {
			lg.now = lg.now.Add(time.Second)
			var rs []logstore.Reply
			for _, tg := range append(append([]config.Target(nil), lg.cfg.Targets...), lg.cfg.Targets6...) {
				r := logstore.Reply{IP: tg.IP.String(), RTT: 12}
				if ok := ok4; tg.IP.To4() == nil && !ok6 || tg.IP.To4() != nil && !ok {
					r = logstore.Reply{IP: tg.IP.String(), Fail: logstore.NoReply}
				}
				rs = append(rs, r)
			}
			lg.store.Raw(lg.now, logstore.PingLine(rs))
			wrote++
		}
	}
	lg.now = lg.now.Add(time.Second)
	lg.store.Raw(lg.now, logstore.StopLine(time.Hour))
	mins, events := readWhole(lg.cfg, []string{"2026-12-04"})
	down, _ := minuteTotals(mins)
	n, secs := dropoutSecs(events)
	if n < 20 || float64(down) != secs {
		t.Errorf("%d dropouts lasted %vs, and the minutes have %ds down", n, secs, down)
	}
	down6, secs6 := 0, 0.0
	for _, m := range mins {
		down6 += m.Down6
	}
	for _, e := range pick(events, "ipv6") {
		secs6 += e.Dur
	}
	if secs6 == 0 || float64(down6) != secs6 {
		t.Errorf("IPv6 dropouts lasted %vs, and the minutes have %ds down", secs6, down6)
	}
	for i := 1; i < len(mins); i++ {
		if mins[i].U != mins[i-1].U+60 {
			t.Fatalf("minute %d follows %d", mins[i].U, mins[i-1].U)
		}
	}
}

// The loss rules count short misses too, once an answer settles them, and
// still leave dropouts out (#127).
func TestLossRulesCountShortMisses(t *testing.T) {
	rule := map[string]string{"EVENT_HEAVY_PACKET_LOSS": "high | internet | loss over 10% for 1m"}
	te := newTestEngine(t, rule)
	for i := 0; i < 40; i++ {
		if i%4 == 0 {
			te.round(-1, -1)
		} else {
			te.round(20, 20)
		}
	}
	if te.count("EVENT high Heavy packet loss: internet, loss 2") != 1 {
		t.Errorf("one round in four lost is 25%% loss:\n%s", strings.Join(te.lines, "\n"))
	}
	te = newTestEngine(t, rule)
	for i := 0; i < 40; i++ {
		te.round(20, 20)
	}
	te.round(-1, -1)
	te.round(-1, -1)
	te.down = true
	for i := 0; i < 20; i++ {
		te.round(-1, -1)
	}
	te.down = false
	for i := 0; i < 40; i++ {
		te.round(20, 20)
	}
	if te.count("EVENT high Heavy packet loss") != 0 {
		t.Error("a dropout counted as packet loss")
	}
}
