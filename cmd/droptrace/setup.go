package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"time"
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
			fmt.Fprintf(os.Stderr, "%s: setup takes --yes (got %q)\n", progName, o)
			return 1
		}
	}
	cfg := mustConfig(cfgPath)
	old, _ := loadBaseline(cfg.LogDir)
	fmt.Printf("Measuring the connection for %s (pinging every %s)", fmtDur(baselineFor(cfg)), fmtSecs(cfg.PingEvery))
	dots := 0
	bl, err := measureBaseline(context.Background(), cfg, old, func(frac float64, _ string) {
		if n := int(frac * 12); n > dots {
			fmt.Print(strings.Repeat(".", n-dots))
			dots = n
		}
	})
	fmt.Println()
	if errors.Is(err, errCantPing) {
		fmt.Fprintf(os.Stderr, "%s: can't ping: %v\n(run it as root or an administrator)\n", progName, err)
		return 1
	}
	if err != nil {
		fmt.Printf("\nThe connection isn't steady enough to measure right now: %s.\n", strings.TrimPrefix(err.Error(), "connection unstable: "))
		fmt.Println("Nothing was changed. Try again when it's behaving normally.")
		return 1
	}

	if old != nil {
		fmt.Println("\nBefore:")
		fmt.Print(old.describe())
	}
	fmt.Println("\nNow:")
	fmt.Print(bl.describe())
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
		fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
		return 1
	}
	if err := saveBaseline(cfg.LogDir, bl); err != nil {
		fmt.Fprintf(os.Stderr, "%s: couldn't save it: %v\n(run it as root or an administrator)\n", progName, err)
		return 1
	}
	fmt.Printf("Saved to %s. A running service uses it within a minute.\n", baselinePath(cfg.LogDir))
	return 0
}

var errCantPing = errors.New("this computer won't allow pings from a normal user")

// measureBaseline pings the targets, the router and the first hops for a
// minute, like the monitor's own first minute, and works out a baseline. It's
// what `setup` and Re-measure in the app run. progress gets 0-1 and a note.
// Without a traceroute (ping sockets can't see the hops), the hop numbers
// are kept from old, so a re-measure from the app doesn't lose them.
func measureBaseline(ctx context.Context, cfg *Config, old *Baseline, progress func(frac float64, note string)) (*Baseline, error) {
	want6 := len(cfg.Targets6) > 0 && (cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && hasGlobalIPv6()))
	pinger, err := NewPinger(cfg.Interface, want6)
	if err != nil {
		if isNoRawSocket(err) {
			return nil, errCantPing
		}
		return nil, err
	}
	defer pinger.Close()

	var probes []*probe
	for _, t := range cfg.Targets {
		probes = append(probes, &probe{key: "t:" + t.IP.String(), kind: "target", ip: t.IP, label: t.Label})
	}
	if want6 && pinger.Has6() {
		for _, t := range cfg.Targets6 {
			probes = append(probes, &probe{key: "t6:" + t.IP.String(), kind: "target6", ip: t.IP, label: t.Label})
		}
	}
	gwIP := parseIPOrNil(cfg.Gateway)
	if cfg.Gateway == "auto" {
		gwIP = defaultGateway(cfg.Interface)
	}
	if gwIP != nil {
		probes = append(probes, &probe{key: "g:" + gwIP.String(), kind: "gateway", ip: gwIP, label: "your router"})
	}
	progress(0, "finding the route")
	var hopList []Hop
	if cfg.HopCount > 0 {
		trace := pinger.Traceroute(cfg.Targets[0].IP, cfg.TraceMaxHops)
		limit := hopLimit(cfg, gwIP, trace)
		for _, h := range trace {
			if h.TTL > limit || h.Reached {
				break
			}
			if h.IP == "" {
				continue
			}
			hopList = append(hopList, h)
			probes = append(probes, &probe{key: fmt.Sprintf("h%d:%s", h.TTL, h.IP), kind: "hop", ttl: h.TTL, ip: parseIPOrNil(h.IP)})
		}
	}
	note := fmt.Sprintf("pinging %d targets", len(cfg.Targets))
	if gwIP != nil {
		note += ", your router"
	}
	if len(hopList) > 0 {
		note += fmt.Sprintf(" and %d hops", len(hopList))
	}

	start := time.Now()
	c := newCollector(start, baselineFor(cfg))
	var mu sync.Mutex
	go func() { // DNS and TCP times, a few times while measuring
		for i := 0; i < 3 && ctx.Err() == nil; i++ {
			d := runDNSChecks(cfg.DNSServers, cfg.DNSNames, cfg.Interface)
			t := runTCPChecks(cfg.TCPChecks, cfg.Interface)
			mu.Lock()
			c.checks(d, false)
			c.checks(t, true)
			mu.Unlock()
			time.Sleep(c.dur / 3)
		}
	}()
	for !c.done(time.Now()) {
		next := time.Now().Truncate(cfg.PingEvery).Add(cfg.PingEvery)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Until(next)):
		}
		res := make([]pingResult, len(probes))
		var wg sync.WaitGroup
		for i, p := range probes {
			wg.Add(1)
			go func(i int, p *probe) {
				defer wg.Done()
				r, ok, _ := pinger.Probe(p.ip, 0, cfg.PingTimeout)
				res[i] = pingResult{p: p, ok: ok && r.Kind == kindEcho, rtt: float64(r.RTT.Microseconds()) / 1000}
			}(i, p)
		}
		wg.Wait()
		mu.Lock()
		c.round(res)
		mu.Unlock()
		progress(math.Min(time.Since(start).Seconds()/c.dur.Seconds(), 1), note)
	}
	mu.Lock()
	bl, err := c.result(time.Now(), cfg)
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	if len(hopList) > 0 {
		bl.fromHops(hopList, func(h Hop) string { return fmt.Sprintf("h%d:%s", h.TTL, h.IP) })
	} else if old != nil { // no traceroute here: keep what the last one knew
		for k, p := range old.Probes {
			if p.Kind == "hop" {
				bl.Probes[k] = p
			}
		}
		bl.ISPHop, bl.CGNAT = old.ISPHop, old.CGNAT
	}
	for _, h := range hopList {
		if bl.CGNAT == "" && isCGNAT(h.IP) {
			bl.CGNAT = fmt.Sprintf("hop %d (%s)", h.TTL, h.IP)
		}
	}
	bl.Connection = connectionKind(cfg.Interface, WifiLive{})
	return bl, nil
}
