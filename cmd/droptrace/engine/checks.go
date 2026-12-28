// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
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
	if w := winsockErr(err); w != "" {
		return w
	}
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
// INTERFACE when it's set and the server isn't on this computer.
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
		net6, via := network, iface
		if ip := net.ParseIP(strings.Trim(hostOf(to), "[]")); ip != nil {
			if ip.To4() == nil {
				net6 += "6"
			}
			if ip.IsLoopback() {
				via = "" // on this computer (systemd-resolved's 127.0.0.53): no adapter leads to it (#124)
			}
		}
		return netprobe.IfaceDialer(via, net6, 0).DialContext(ctx, network, to)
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
	every(ctx, 5*time.Second, m.Cfg.DNSEvery, m.checkDNS)
}

// checkDNS runs one set of DNS lookups: every DNS_EVERY, and once when a
// dropout ends.
func (m *Monitor) checkDNS() {
	t0 := time.Now()
	res := runDNSChecks(m.Cfg.DNSServers, m.Cfg.DNSNames, m.Cfg.Interface)
	if len(res) > 0 {
		m.Store.Raw(t0, checksLine("DNS", res))
	}
	m.Mu.Lock()
	m.processDNS(res)
	m.Mu.Unlock()
}

func (m *Monitor) processDNS(res []CheckResult) {
	if m.Coll != nil {
		m.Coll.checks(res, false)
	}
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
		m.processTCP(res)
		m.Mu.Unlock()
	})
}

func (m *Monitor) processTCP(res []CheckResult) {
	if m.Coll != nil {
		m.Coll.checks(res, true)
	}
}

// ---- TLS ----

// RunTLSChecks opens a connection to each host:port and makes a TLS
// handshake on it, checking the certificate as a browser does (#105): how
// long the connection took to open, then how long the handshake took or why
// it failed. A connection that opens but whose handshake stalls is what a
// packet size problem on the path, or something in the way that interferes
// with the traffic, looks like.
func RunTLSChecks(checks []string, iface string) []logstore.TLSCheck {
	out := make([]logstore.TLSCheck, len(checks))
	var wg sync.WaitGroup
	for i, hp := range checks {
		wg.Add(1)
		go func(i int, hp string) {
			defer wg.Done()
			out[i] = tlsCheck(hp, iface)
		}(i, hp)
	}
	wg.Wait()
	return out
}

// tlsTimeout is how long a handshake may take once the connection is open.
var tlsTimeout = 5 * time.Second

func tlsCheck(hp, iface string) logstore.TLSCheck {
	r := logstore.TLSCheck{Label: hp}
	host := strings.Trim(hostOf(hp), "[]")
	network := "tcp"
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		network = "tcp6"
	}
	d := netprobe.IfaceDialer(iface, network, 5*time.Second)
	start := time.Now()
	c, err := d.Dial("tcp", hp)
	if err != nil {
		r.Err = ShortErr(err)
		return r
	}
	defer c.Close()
	r.Connected, r.ConnectMs = true, msSince(start)
	// ServerName is the name or the address the certificate must be for
	// (Go sends it as SNI only when it's a name).
	tc := tls.Client(c, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	ctx, cancel := context.WithTimeout(context.Background(), tlsTimeout)
	defer cancel()
	hs := time.Now()
	if err := tc.HandshakeContext(ctx); err != nil {
		r.Err = tlsErr(err)
		return r
	}
	r.OK, r.Ms = true, msSince(hs)
	return r
}

func msSince(t time.Time) float64 {
	return human.Round1(float64(time.Since(t).Microseconds()) / 1000)
}

// tlsErr says why a handshake failed, in a few words.
func tlsErr(err error) string {
	var cv *tls.CertificateVerificationError
	if errors.As(err, &cv) {
		var ua x509.UnknownAuthorityError
		var he x509.HostnameError
		var ci x509.CertificateInvalidError
		switch {
		case errors.As(cv.Err, &ua):
			return "certificate not trusted"
		case errors.As(cv.Err, &he):
			return "certificate for another name"
		case errors.As(cv.Err, &ci) && ci.Reason == x509.Expired:
			return "certificate expired or not yet valid"
		}
		return "certificate not valid"
	}
	s := err.Error()
	switch {
	case errors.Is(err, io.EOF), strings.Contains(s, "unexpected EOF"):
		return "connection closed"
	case strings.Contains(s, "connection reset"):
		return "connection reset"
	case winsockErr(err) != "":
		return winsockErr(err)
	case strings.Contains(s, "first record does not look like a TLS handshake"):
		return "not TLS"
	}
	var ae tls.AlertError
	if errors.As(err, &ae) {
		return "refused by the server (" + strings.TrimPrefix(ae.Error(), "tls: ") + ")"
	}
	return ShortErr(err)
}

// TestTLS is the Settings page's Test for one TLS check: the handshake's
// time, or why it failed.
func TestTLS(hp string) (ms float64, why string) {
	r := tlsCheck(hp, "")
	switch {
	case r.OK:
		return r.Ms, ""
	case r.Connected:
		return 0, "handshake: " + r.Err
	}
	return 0, "no connection: " + r.Err
}

func (m *Monitor) tlsLoop(ctx context.Context) {
	every(ctx, 9*time.Second, m.Cfg.TLSEvery, func() {
		t0 := time.Now()
		res := RunTLSChecks(m.Cfg.TLSChecks, m.Cfg.Interface)
		if len(res) > 0 {
			m.Store.Raw(t0, logstore.TLSLine(res))
		}
	})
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

// publicIPLoop checks the public IP every PUBLIC_IP_EVERY, and straight away
// when the connection comes back after a dropout (#92); the regular checks
// then count from that one.
func (m *Monitor) publicIPLoop(ctx context.Context) {
	check := func() {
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
	}
	first := time.NewTimer(10 * time.Second)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	case <-m.publicIPNow:
	}
	check()
	tk := time.NewTicker(m.Cfg.PublicIPEvery)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		case <-m.publicIPNow:
			tk.Reset(m.Cfg.PublicIPEvery)
		}
		check()
	}
}

func (m *Monitor) processPublicIP(t time.Time, ip string, err error) {
	if err == nil {
		m.PublicIP = ip
	}
}
