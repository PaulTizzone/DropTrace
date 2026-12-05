package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DNS lookups, TCP connections and the public IP check. Each runs on its own
// schedule and hands its results to the monitor.

type checkResult struct {
	Label  string  `json:"label"`
	Server string  `json:"server,omitempty"`
	OK     bool    `json:"ok"`
	Ms     float64 `json:"ms,omitempty"`
	Err    string  `json:"err,omitempty"`
}

func shortErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "i/o timeout"), strings.Contains(s, "deadline exceeded"):
		return "timed out"
	case strings.Contains(s, "no such host"):
		return "no such host"
	case strings.Contains(s, "connection refused"):
		return "connection refused"
	case strings.Contains(s, "network is unreachable"):
		return "network unreachable"
	case strings.Contains(s, "server misbehaving"):
		return "server error"
	}
	if i := strings.LastIndex(s, ": "); i >= 0 {
		return s[i+2:]
	}
	return s
}

func every(ctx context.Context, first, interval time.Duration, fn func()) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(first):
	}
	fn()
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			fn()
		}
	}
}

// ---- DNS ----

// resolverFor asks one DNS server directly ("system": this machine's own
// servers, still asked directly so a cache can't hide an outage), through
// INTERFACE when it's set.
func resolverFor(server, iface string) *net.Resolver {
	addr := server
	if server != "system" {
		if _, _, err := net.SplitHostPort(server); err != nil {
			addr = net.JoinHostPort(strings.Trim(server, "[]"), "53")
		}
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, sysAddr string) (net.Conn, error) {
		to := addr
		if server == "system" {
			to = sysAddr
		}
		net6 := network
		if ip := net.ParseIP(strings.Trim(hostOf(to), "[]")); ip != nil && ip.To4() == nil {
			net6 += "6"
		}
		return ifaceDialer(iface, net6, 0).DialContext(ctx, network, to)
	}}
}

func hostOf(hostport string) string {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return hostport
	}
	return h
}

func runDNSChecks(servers, names []string, iface string) []checkResult {
	var out []checkResult
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, srv := range servers {
		for _, name := range names {
			wg.Add(1)
			go func(srv, name string) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				start := time.Now()
				_, err := resolverFor(srv, iface).LookupIP(ctx, "ip4", name)
				r := checkResult{Label: name + " via " + srv, Server: srv, OK: err == nil}
				if err == nil {
					r.Ms = round1(float64(time.Since(start).Microseconds()) / 1000)
				} else {
					r.Err = shortErr(err)
				}
				mu.Lock()
				out = append(out, r)
				mu.Unlock()
			}(srv, name)
		}
	}
	wg.Wait()
	sortChecks(out)
	return out
}

func sortChecks(c []checkResult) {
	for i := 1; i < len(c); i++ {
		for j := i; j > 0 && c[j].Label < c[j-1].Label; j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

func (m *Monitor) dnsLoop(ctx context.Context) {
	every(ctx, 5*time.Second, m.cfg.DNSEvery, func() {
		res := runDNSChecks(m.cfg.DNSServers, m.cfg.DNSNames, m.cfg.Interface)
		m.mu.Lock()
		m.processDNS(time.Now(), res)
		m.mu.Unlock()
	})
}

func (m *Monitor) processDNS(t time.Time, res []checkResult) {
	m.lastDNS = res
	if m.coll != nil {
		m.coll.checks(res, false)
	}
	allFail, sysAll, otherOK, hasSys := true, true, false, false
	for _, r := range res {
		m.dnsAcc.N++
		if r.OK {
			m.dnsAcc.OK++
			m.dnsMsSum += r.Ms
			allFail = false
		}
		if r.Server == "system" {
			hasSys = true
			if r.OK {
				sysAll = false
			}
		} else if r.OK {
			otherOK = true
		}
	}
	inetUp := !m.inet.down && m.inet.consec == 0
	if inetUp && !allFail { // when everything fails, the outage line says it once
		for _, r := range res {
			if !r.OK {
				m.logf(t, "DNS FAIL %s (%s)", r.Label, r.Err)
			}
		}
	}
	var failed []string
	for _, r := range res {
		if !r.OK {
			failed = append(failed, r.Label+" ("+r.Err+")")
		}
	}
	anyText := "DNS lookups working again"
	if len(failed) > 0 {
		anyText = fmt.Sprintf("%d of %d lookups failed: %s", len(failed), len(res), strings.Join(failed, ", "))
	}
	m.eng.signal(t, watchDNS, condFails, len(failed) > 0, false, anyText)
	m.eng.signal(t, watchDNS, condAnyFails, len(failed) > 0, false, anyText)
	m.trackOutage(t, &m.dnsOut, allFail, inetUp, "dns", "DNS OUTAGE", "DNS outage",
		"every DNS lookup failed on every server",
		"Pings kept working, but every DNS lookup failed. Websites and apps would have looked down even though the connection was up.")
	m.trackOutage(t, &m.dnsSysOut, hasSys && sysAll && otherOK, inetUp, "dns_system", "SYSTEM DNS FAILING", "Your usual DNS server failing",
		"lookups through this machine's normal DNS server failed, but public DNS servers answered",
		"This machine's normal DNS server (usually your router or the ISP's DNS) stopped answering, while public DNS servers kept working. Switching DNS servers would have avoided it.")
}

// trackOutage turns a condition that's on or off at each check into start and
// end events, noting when it happened during an internet dropout.
func (m *Monitor) trackOutage(t time.Time, o *outage, failing, inetUp bool, typ, logName, title, startDetail, verdictText string) {
	if failing && !o.down {
		o.down, o.start = true, t
		o.id = m.newID(typ, t)
		reason := ""
		if !inetUp {
			reason = "during-dropout"
		}
		suffix := ""
		if reason != "" {
			suffix = " (during an internet dropout)"
		}
		m.logf(t, "*** %s *** %s%s", logName, startDetail, suffix)
		if w, c := outageRule(typ); w != "" {
			m.eng.signal(t, w, c, true, false, startDetail+suffix)
		}
		m.event(t, Rec{Type: typ + "_start", ID: o.id, Start: t.Unix(), Title: title, Detail: startDetail, Reason: reason})
		return
	}
	if !failing && o.down {
		o.down = false
		d := t.Sub(o.start)
		v := verdictText
		layer := ""
		r, _ := m.targetRate(o.start.Unix(), t.Unix())
		reason := ""
		if r < 0.5 {
			v = "This happened during an internet dropout, so it's a side effect of the dropout rather than a separate fault."
			reason = "during-dropout"
		} else {
			layer = typ
		}
		m.logf(t, "%s ENDED (lasted %s)", logName, fmtDur(d))
		if w, c := outageRule(typ); w != "" {
			m.eng.signal(t, w, c, false, false, strings.ToLower(title)+" ended")
		}
		m.event(t, Rec{Type: typ, ID: o.id, Start: o.start.Unix(), End: t.Unix(), Dur: round1(d.Seconds()), Title: title, Detail: startDetail, Verdict: v, Layer: layer, Reason: reason})
	}
}

// outageRule is the watch and condition an outage's rules use.
func outageRule(typ string) (string, string) {
	switch typ {
	case "dns":
		return watchDNS, condAllLookups
	case "dns_system":
		return watchDNS, condSystemFails
	case "tcp":
		return watchTCP, condFails
	}
	return "", ""
}

// targetRate is the share of seconds in [from, to) when at least one internet target answered.
func (m *Monitor) targetRate(from, to int64) (float64, int) {
	if to <= from {
		to = from + 1
	}
	n, up := 0, 0
	for t := from; t < to && t-from < histLen; t++ {
		seen, ok := false, false
		for _, p := range m.probes {
			if p.kind != "target" {
				continue
			}
			i := t % histLen
			if p.histT[i] == t {
				seen = true
				if p.hist[i] == 1 {
					ok = true
				}
			}
		}
		if seen {
			n++
			if ok {
				up++
			}
		}
	}
	if n == 0 {
		return 1, 0
	}
	return float64(up) / float64(n), n
}

// ---- TCP ----

func runTCPChecks(checks []string, iface string) []checkResult {
	out := make([]checkResult, len(checks))
	var wg sync.WaitGroup
	for i, hp := range checks {
		wg.Add(1)
		go func(i int, hp string) {
			defer wg.Done()
			network := "tcp"
			if ip := net.ParseIP(strings.Trim(hostOf(hp), "[]")); ip != nil && ip.To4() == nil {
				network = "tcp6"
			}
			d := ifaceDialer(iface, network, 5*time.Second)
			start := time.Now()
			c, err := d.Dial("tcp", hp)
			r := checkResult{Label: hp, OK: err == nil}
			if err == nil {
				r.Ms = round1(float64(time.Since(start).Microseconds()) / 1000)
				c.Close()
			} else {
				r.Err = shortErr(err)
			}
			out[i] = r
		}(i, hp)
	}
	wg.Wait()
	return out
}

func (m *Monitor) tcpLoop(ctx context.Context) {
	every(ctx, 7*time.Second, m.cfg.TCPEvery, func() {
		res := runTCPChecks(m.cfg.TCPChecks, m.cfg.Interface)
		m.mu.Lock()
		m.processTCP(time.Now(), res)
		m.mu.Unlock()
	})
}

func (m *Monitor) processTCP(t time.Time, res []checkResult) {
	m.lastTCP = res
	if m.coll != nil {
		m.coll.checks(res, true)
	}
	allFail := true
	for _, r := range res {
		m.tcpAcc.N++
		if r.OK {
			m.tcpAcc.OK++
			m.tcpMsSum += r.Ms
			allFail = false
		}
	}
	m.tcpHist = append(m.tcpHist, tcpSample{t: t.Unix(), ok: !allFail})
	inetUp := !m.inet.down && m.inet.consec == 0
	if inetUp && !allFail {
		for _, r := range res {
			if !r.OK {
				m.logf(t, "TCP FAIL %s (%s)", r.Label, r.Err)
			}
		}
	}
	var failed []string
	for _, r := range res {
		if !r.OK {
			failed = append(failed, r.Label+" ("+r.Err+")")
		}
	}
	anyText := "TCP connections working again"
	if len(failed) > 0 {
		anyText = fmt.Sprintf("%d of %d connections failed: %s", len(failed), len(res), strings.Join(failed, ", "))
	}
	m.eng.signal(t, watchTCP, condAnyFails, len(failed) > 0, false, anyText)
	m.trackOutage(t, &m.tcpOut, allFail, inetUp, "tcp", "TCP FAILING", "TCP connections failing",
		"every TCP connection check failed",
		"Pings kept working, but no TCP connection could be opened. Real traffic (web, apps) was broken even though the connection looked up: something was blocking or breaking it, such as a firewall, the ISP, or a half-working connection.")
}

// ---- public IP ----

func fetchPublicIP(urls []string, iface string) (string, error) {
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:             nil,  // talk to the service directly: a proxy would report its own IP
			DisableKeepAlives: true, // a new client each check: don't leave its connection open
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				// IPv4 address, not IPv6, through INTERFACE when it's set
				return ifaceDialer(iface, "tcp4", 0).DialContext(ctx, "tcp4", addr)
			},
		},
	}
	client.CheckRedirect = noDowngrade
	var lastErr error
	for _, u := range urls {
		if !strings.HasPrefix(u, "https://") { // as PUBLIC_IP_URLS is checked; the Settings page's Test too
			lastErr = fmt.Errorf("%s: only https:// addresses are used", u)
			continue
		}
		req, err := http.NewRequest("GET", u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", progName+"/"+version)
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		resp.Body.Close()
		ip := net.ParseIP(strings.TrimSpace(string(b)))
		if resp.StatusCode != 200 || ip == nil {
			lastErr = fmt.Errorf("%s gave an unexpected answer", u)
			continue
		}
		return ip.String(), nil
	}
	return "", lastErr
}

func (m *Monitor) publicIPLoop(ctx context.Context) {
	every(ctx, 10*time.Second, m.cfg.PublicIPEvery, func() {
		ip, err := fetchPublicIP(m.cfg.PublicIPURLs, m.cfg.Interface)
		m.mu.Lock()
		m.processPublicIP(time.Now(), ip, err)
		m.mu.Unlock()
	})
}

func (m *Monitor) processPublicIP(t time.Time, ip string, err error) {
	m.eng.signal(t, watchPublicIP, condFails, err != nil && !m.inet.down, false, publicIPText(err))
	if err != nil {
		if !m.inet.down && t.Sub(m.pipFailAt) > time.Hour {
			m.pipFailAt = t
			m.logf(t, "PUBLIC IP CHECK FAILED (%s)", shortErr(err))
		}
		return
	}
	if m.publicIP != "" && ip != m.publicIP {
		d := fmt.Sprintf("from %s to %s", m.publicIP, ip)
		m.logf(t, "PUBLIC IP CHANGED %s (the connection probably re-authenticated: a line drop or ISP reset)", d)
		m.eng.signal(t, watchPublicIP, condChanges, false, true, d)
		m.event(t, Rec{Type: "public_ip", Title: "Public IP changed", Detail: d,
			Verdict: "A new public IP usually means your connection to the ISP was re-established: the line dropped, the modem or router reconnected, or the ISP reset the session."})
	} else if m.publicIP == "" {
		m.logf(t, "PUBLIC IP %s", ip)
	}
	m.publicIP, m.publicAt = ip, t
	m.saveState()
}

func publicIPText(err error) string {
	if err == nil {
		return "the public IP check works again"
	}
	return "the public IP check failed (" + shortErr(err) + ")"
}
