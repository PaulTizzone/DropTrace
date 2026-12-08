package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// DNS lookups, TCP connections and the public IP check. Each runs on its own
// schedule and hands its results to the monitor.

type CheckResult struct {
	Label  string  `json:"label"`
	Server string  `json:"server,omitempty"`
	OK     bool    `json:"ok"`
	Ms     float64 `json:"ms,omitempty"`
	Err    string  `json:"err,omitempty"`
}

func ShortErr(err error) string {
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

// ResolverFor asks one DNS server directly ("system": this machine's own
// servers, still asked directly so a cache can't hide an outage), through
// INTERFACE when it's set.
func ResolverFor(server, iface string) *net.Resolver {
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
		return netprobe.IfaceDialer(iface, net6, 0).DialContext(ctx, network, to)
	}}
}

func hostOf(hostport string) string {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return hostport
	}
	return h
}

// checksLine is the raw log's DNS or TCP line for a set of checks.
func checksLine(kind string, res []CheckResult) string {
	cs := make([]logstore.Check, len(res))
	for i, r := range res {
		cs[i] = logstore.Check{Label: r.Label, OK: r.OK, Ms: r.Ms, Err: r.Err}
	}
	return logstore.ChecksLine(kind, cs)
}

func runDNSChecks(servers, names []string, iface string) []CheckResult {
	var out []CheckResult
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
				_, err := ResolverFor(srv, iface).LookupIP(ctx, "ip4", name)
				r := CheckResult{Label: name + " via " + srv, Server: srv, OK: err == nil}
				if err == nil {
					r.Ms = human.Round1(float64(time.Since(start).Microseconds()) / 1000)
				} else {
					r.Err = ShortErr(err)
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

func sortChecks(c []CheckResult) {
	for i := 1; i < len(c); i++ {
		for j := i; j > 0 && c[j].Label < c[j-1].Label; j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

func (m *Monitor) dnsLoop(ctx context.Context) {
	every(ctx, 5*time.Second, m.Cfg.DNSEvery, func() {
		t0 := time.Now()
		res := runDNSChecks(m.Cfg.DNSServers, m.Cfg.DNSNames, m.Cfg.Interface)
		if len(res) > 0 {
			m.Store.Raw(t0, checksLine("DNS", res))
		}
		m.Mu.Lock()
		m.processDNS(time.Now(), res)
		m.Mu.Unlock()
	})
}

func (m *Monitor) processDNS(t time.Time, res []CheckResult) {
	m.LastDNS = res
	if m.Coll != nil {
		m.Coll.checks(res, false)
	}
	allFail, sysAll, otherOK, hasSys := true, true, false, false
	for _, r := range res {
		m.DNSAcc.N++
		if r.OK {
			m.DNSAcc.OK++
			m.DNSMsSum += r.Ms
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
	inetUp := !m.Inet.Down() && m.Inet.Missed() == 0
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
	m.Eng.Signal(t, config.WatchDNS, config.CondFails, len(failed) > 0, false, anyText)
	m.Eng.Signal(t, config.WatchDNS, config.CondAnyFails, len(failed) > 0, false, anyText)
	m.trackOutage(t, &m.dnsOut, allFail, inetUp, "dns", "DNS OUTAGE", "DNS outage",
		"every DNS lookup failed on every server",
		"Pings kept working, but every DNS lookup failed on every DNS server asked.")
	m.trackOutage(t, &m.dnsSysOut, hasSys && sysAll && otherOK, inetUp, "dns_system", "SYSTEM DNS FAILING", "Your usual DNS server failing",
		"lookups through this machine's normal DNS server failed, but public DNS servers answered",
		"This machine's own DNS server stopped answering lookups, while the public DNS servers asked at the same time answered.")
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
		m.eventf(t, "*** %s *** %s%s", logName, startDetail, suffix)
		if w, c := outageRule(typ); w != "" {
			m.Eng.Signal(t, w, c, true, false, startDetail+suffix)
		}
		m.event(t, logstore.Rec{Type: typ + "_start", ID: o.id, Start: t.Unix(), Title: title, Detail: startDetail, Reason: reason})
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
			v = "This happened during an internet dropout (most pings to the targets failed at the same time), so it isn't counted as a separate outage."
			reason = "during-dropout"
		} else {
			layer = typ
		}
		m.eventf(t, "%s ENDED (lasted %s)", logName, human.Dur(d))
		if w, c := outageRule(typ); w != "" {
			m.Eng.Signal(t, w, c, false, false, strings.ToLower(title)+" ended")
		}
		m.event(t, logstore.Rec{Type: typ, ID: o.id, Start: o.start.Unix(), End: t.Unix(), Dur: human.Round1(d.Seconds()), Title: title, Detail: startDetail, Verdict: v, Layer: layer, Reason: reason})
	}
}

// outageRule is the watch and condition an outage's rules use.
func outageRule(typ string) (string, string) {
	switch typ {
	case "dns":
		return config.WatchDNS, config.CondAllLookups
	case "dns_system":
		return config.WatchDNS, config.CondSystemFails
	case "tcp":
		return config.WatchTCP, config.CondFails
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
		for _, p := range m.Probes {
			if p.Kind != "target" {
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

func RunTCPChecks(checks []string, iface string) []CheckResult {
	out := make([]CheckResult, len(checks))
	var wg sync.WaitGroup
	for i, hp := range checks {
		wg.Add(1)
		go func(i int, hp string) {
			defer wg.Done()
			network := "tcp"
			if ip := net.ParseIP(strings.Trim(hostOf(hp), "[]")); ip != nil && ip.To4() == nil {
				network = "tcp6"
			}
			d := netprobe.IfaceDialer(iface, network, 5*time.Second)
			start := time.Now()
			c, err := d.Dial("tcp", hp)
			r := CheckResult{Label: hp, OK: err == nil}
			if err == nil {
				r.Ms = human.Round1(float64(time.Since(start).Microseconds()) / 1000)
				c.Close()
			} else {
				r.Err = ShortErr(err)
			}
			out[i] = r
		}(i, hp)
	}
	wg.Wait()
	return out
}

func (m *Monitor) tcpLoop(ctx context.Context) {
	every(ctx, 7*time.Second, m.Cfg.TCPEvery, func() {
		t0 := time.Now()
		res := RunTCPChecks(m.Cfg.TCPChecks, m.Cfg.Interface)
		if len(res) > 0 {
			m.Store.Raw(t0, checksLine("TCP", res))
		}
		m.Mu.Lock()
		m.processTCP(time.Now(), res)
		m.Mu.Unlock()
	})
}

func (m *Monitor) processTCP(t time.Time, res []CheckResult) {
	m.LastTCP = res
	if m.Coll != nil {
		m.Coll.checks(res, true)
	}
	allFail := true
	for _, r := range res {
		m.TCPAcc.N++
		if r.OK {
			m.TCPAcc.OK++
			m.TCPMsSum += r.Ms
			allFail = false
		}
	}
	m.tcpHist = append(m.tcpHist, tcpSample{t: t.Unix(), ok: !allFail})
	inetUp := !m.Inet.Down() && m.Inet.Missed() == 0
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
	m.Eng.Signal(t, config.WatchTCP, config.CondAnyFails, len(failed) > 0, false, anyText)
	m.trackOutage(t, &m.tcpOut, allFail, inetUp, "tcp", "TCP FAILING", "TCP connections failing",
		"every TCP connection check failed",
		"Pings kept working, but every TCP connection check failed to open a connection.")
}

// ---- public IP ----

func FetchPublicIP(urls []string, iface string) (string, error) {
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:             nil,  // talk to the service directly: a proxy would report its own IP
			DisableKeepAlives: true, // a new client each check: don't leave its connection open
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				// IPv4 address, not IPv6, through INTERFACE when it's set
				return netprobe.IfaceDialer(iface, "tcp4", 0).DialContext(ctx, "tcp4", addr)
			},
		},
	}
	client.CheckRedirect = netprobe.NoDowngrade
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
		req.Header.Set("User-Agent", about.Name+"/"+about.Version)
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
	every(ctx, 10*time.Second, m.Cfg.PublicIPEvery, func() {
		t0 := time.Now()
		ip, err := FetchPublicIP(m.Cfg.PublicIPURLs, m.Cfg.Interface)
		why := ""
		if err != nil {
			why = ShortErr(err)
		}
		m.Store.Raw(t0, logstore.PublicIPLine(ip, why))
		m.Mu.Lock()
		m.processPublicIP(time.Now(), ip, err)
		m.Mu.Unlock()
		if err == nil {
			m.checkCGNAT(ip)
		}
	})
}

func (m *Monitor) processPublicIP(t time.Time, ip string, err error) {
	m.Eng.Signal(t, config.WatchPublicIP, config.CondFails, err != nil && !m.Inet.Down(), false, publicIPText(err))
	if err != nil {
		return
	}
	if m.PublicIP != "" && ip != m.PublicIP {
		d := fmt.Sprintf("from %s to %s", m.PublicIP, ip)
		m.eventf(t, "PUBLIC IP CHANGED %s", d)
		m.Eng.Signal(t, config.WatchPublicIP, config.CondChanges, false, true, d)
		m.event(t, logstore.Rec{Type: "public_ip", Title: "Public IP changed", Detail: d,
			Verdict: "The public IP your connection uses changed. A public IP changes when the connection to the ISP is set up again."})
	}
	m.PublicIP, m.publicAt = ip, t
	m.saveState()
}

func publicIPText(err error) string {
	if err == nil {
		return "the public IP check works again"
	}
	return "the public IP check failed (" + ShortErr(err) + ")"
}
