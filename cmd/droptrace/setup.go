package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// cmdSetup measures the connection for a minute and saves it as the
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
	pinger, err := NewPinger(cfg.Interface, len(cfg.Targets6) > 0 && cfg.IPv6 != "off" && hasGlobalIPv6())
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: can't ping: %v\n(run it as root or an administrator)\n", progName, err)
		return 1
	}
	old, _ := loadBaseline(cfg.LogDir)

	// What to ping: the targets, the router and the first hops, like the monitor.
	var probes []*probe
	for _, t := range cfg.Targets {
		probes = append(probes, &probe{key: "t:" + t.IP.String(), kind: "target", ip: t.IP, label: t.Label})
	}
	if cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && hasGlobalIPv6()) {
		if pinger.Has6() {
			for _, t := range cfg.Targets6 {
				probes = append(probes, &probe{key: "t6:" + t.IP.String(), kind: "target6", ip: t.IP, label: t.Label})
			}
		}
	}
	gw := cfg.Gateway
	var gwIP = parseIPOrNil(gw)
	if gw == "auto" {
		gwIP = defaultGateway(cfg.Interface)
	}
	if gwIP != nil {
		probes = append(probes, &probe{key: "g:" + gwIP.String(), kind: "gateway", ip: gwIP, label: "your router"})
	}
	fmt.Printf("Finding the route to %s...\n", cfg.Targets[0].IP)
	hops := pinger.Traceroute(cfg.Targets[0].IP, cfg.TraceMaxHops)
	var hopList []Hop
	for _, h := range hops {
		if h.TTL > cfg.HopCount || h.Reached {
			break
		}
		if h.IP == "" {
			continue
		}
		hopList = append(hopList, h)
		probes = append(probes, &probe{key: fmt.Sprintf("h%d:%s", h.TTL, h.IP), kind: "hop", ttl: h.TTL, ip: parseIPOrNil(h.IP)})
	}

	fmt.Printf("Measuring the connection for %s (pinging every %s)", fmtDur(baselineFor), fmtSecs(cfg.PingEvery))
	start := time.Now()
	c := newCollector(start)
	var mu sync.Mutex
	go func() { // DNS and TCP times, a few times over the minute
		for i := 0; i < 3; i++ {
			d := runDNSChecks(cfg.DNSServers, cfg.DNSNames)
			t := runTCPChecks(cfg.TCPChecks, cfg.Interface)
			mu.Lock()
			c.checks(d, false)
			c.checks(t, true)
			mu.Unlock()
			time.Sleep(baselineFor / 3)
		}
	}()
	for dots := 0; !c.done(time.Now()); {
		next := time.Now().Truncate(cfg.PingEvery).Add(cfg.PingEvery)
		time.Sleep(time.Until(next))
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
		if n := int(time.Since(start) / (5 * time.Second)); n > dots {
			dots = n
			fmt.Print(".")
		}
	}
	fmt.Println()
	mu.Lock()
	bl, err := c.result(time.Now(), cfg)
	mu.Unlock()
	if err != nil {
		fmt.Printf("\nThe connection isn't steady enough to measure right now: %s.\n", strings.TrimPrefix(err.Error(), "connection unstable: "))
		fmt.Println("Nothing was changed. Try again when it's behaving normally.")
		return 1
	}
	bl.fromHops(hopList, func(h Hop) string { return fmt.Sprintf("h%d:%s", h.TTL, h.IP) })
	for _, h := range hopList {
		if bl.CGNAT == "" && isCGNAT(h.IP) {
			bl.CGNAT = fmt.Sprintf("hop %d (%s)", h.TTL, h.IP)
		}
	}
	bl.Connection = connectionKind(cfg.Interface, WifiLive{})

	if old != nil {
		fmt.Println("\nBefore:")
		fmt.Print(old.describe())
	}
	fmt.Println("\nNow:")
	fmt.Print(bl.describe())
	if cfg.LatencyHigh > 0 || cfg.LatencySevere > 0 {
		fmt.Println("\nNote: LATENCY_HIGH or LATENCY_SEVERE is set to a number, which wins over the measured limits.")
	}
	if !yes {
		fmt.Print("\nSave this as the baseline? [y/N] ")
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("Not saved.")
			return 0
		}
	}
	if err := os.MkdirAll(cfg.LogDir, 0o755); err != nil {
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
