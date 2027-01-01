// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// cmdSetup measures the connection for a few minutes and saves it as the
// baseline (`droptrace setup`, also `calibrate`). It shows the old and new
// numbers first, and asks before saving unless --yes is given. A running
// service picks the new baseline up within a minute.
func cmdSetup(cfgPath string, opts []string) int {
	yes := false
	for _, o := range opts {
		switch o {
		case "--yes", "-y":
			yes = true
		default:
			fmt.Fprintf(os.Stderr, "%s: setup takes --yes (got %q)\n", about.Name, o)
			return 1
		}
	}
	cfg := mustConfig(cfgPath)
	old, _ := analyser.LoadBaseline(cfg.LogDir)
	fmt.Printf("Measuring the connection for %s (pinging every %s)", human.Dur(analyser.BaselineFor(cfg)), human.Secs(cfg.PingEvery))
	var bl *analyser.Baseline
	var err error
	for {
		dots, start := 0, time.Now()
		bl, err = engine.MeasureBaseline(context.Background(), cfg, old, func(frac float64, _ string) {
			if n := int(frac * 12); n > dots {
				fmt.Print(strings.Repeat(".", n-dots))
				dots = n
			}
		})
		fmt.Println()
		// A speed test while it measured would skew the normal (#75).
		if err != nil || !engine.SpeedTestDuring(cfg.LogDir, start, time.Now()) {
			break
		}
		fmt.Print("A speed test ran while it measured, which would skew the connection's normal: measuring again")
	}
	if errors.Is(err, engine.ErrCantPing) {
		fmt.Fprintf(os.Stderr, "%s: can't ping: %v\n(run it as root or an administrator)\n", about.Name, err)
		return 1
	}
	if err != nil {
		fmt.Printf("\nThe connection isn't steady enough to measure right now: %s.\n", strings.TrimPrefix(err.Error(), "connection unstable: "))
		fmt.Println("Nothing was changed. Try again when it's behaving normally.")
		return 1
	}

	if old != nil {
		fmt.Println("\nBefore:")
		fmt.Print(old.Describe())
	}
	fmt.Println("\nNow:")
	fmt.Print(bl.Describe())
	if old != nil {
		fmt.Println("\nIf you save it, it applies from now on. Earlier days keep the baseline they had.")
	}
	if cfg.LatencyHigh > 0 || cfg.LatencySevere > 0 || cfg.JitterHigh > 0 {
		fmt.Println("\nNote: LATENCY_HIGH, LATENCY_SEVERE or JITTER_HIGH is set to a number, which wins over the measured limits.")
	}
	if !yes {
		fmt.Print("\nSave this as the baseline? [y/N] ")
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("Not saved.")
			return 0
		}
	}
	if err := os.MkdirAll(cfg.LogDir, 0o750); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	if err := analyser.SaveBaseline(cfg.LogDir, bl); err != nil {
		fmt.Fprintf(os.Stderr, "%s: couldn't save it: %v\n(run it as root or an administrator)\n", about.Name, err)
		return 1
	}
	fmt.Printf("Saved to %s. A running service uses it within a minute.\n", analyser.BaselinePath(cfg.LogDir))
	return 0
}
