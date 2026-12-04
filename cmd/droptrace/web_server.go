package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The web page: the same dashboard as the desktop apps, served over HTTP by
// the service, read-only (no Settings tab, nothing can be changed from the
// page), with live data straight from the running monitor. WEB_USER and
// WEB_PASSWORD add a login; without one the page leaves the service details
// out of its reports. Either way it's plain HTTP, for a trusted network only.
// Every build has it; it's off until WEB_PORT is set ("server" is just an
// install option that sets it).

// startWebServer serves the page while the monitor runs. It returns a func
// that shuts it down, or nil when WEB_PORT is 0.
func startWebServer(cfg *Config, r *runner) (func(), error) {
	if cfg.WebPort == 0 {
		return nil, nil
	}
	a := newApp("")
	a.mon, a.readOnly = r.mon, true
	a.hideService = cfg.WebUser == ""
	a.webLogin = cfg.WebUser != ""
	page := http.NewServeMux()
	page.Handle("/", a.routes())
	if cfg.Metrics {
		page.HandleFunc("/metrics", func(rw http.ResponseWriter, _ *http.Request) { writeMetrics(rw, r.mon) })
	}
	mux := http.NewServeMux()
	mux.Handle("/", withLogin(cfg.WebUser, cfg.WebPassword, page))
	mux.HandleFunc("/healthz", func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("ok\n")) }) // no login: for health checks
	srv := &http.Server{Addr: net.JoinHostPort(cfg.WebBind, strconv.Itoa(cfg.WebPort)), Handler: webGuard(mux), ReadHeaderTimeout: 10 * time.Second}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return nil, fmt.Errorf("can't start the web page on %s: %v (is something else using port %d? set WEB_PORT)", srv.Addr, err, cfg.WebPort)
	}
	go srv.Serve(ln)
	fmt.Printf("%s %s: report page on http://%s/\n", progName, version, displayAddr(cfg))
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		srv.Shutdown(ctx)
		cancel()
	}, nil
}

// displayAddr is an address a person can type into a browser.
func displayAddr(cfg *Config) string {
	host := cfg.WebBind
	if host == "0.0.0.0" || host == "::" {
		host = primaryIP()
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if cfg.WebPort != 80 {
		host += ":" + strconv.Itoa(cfg.WebPort)
	}
	return host
}

// primaryIP is the address this machine uses to reach the internet.
func primaryIP() string {
	c, err := net.Dial("udp4", "192.0.2.1:9") // no packets are sent
	if err == nil {
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).IP.String()
	}
	return "<this machine's IP>"
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// writeMetrics is the Prometheus page (METRICS="on").
func writeMetrics(rw http.ResponseWriter, m *Monitor) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var b strings.Builder
	help := func(name, typ, text string) { fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, text, name, typ) }
	lbl := func(p *probe) string {
		ip := ""
		if p.ip != nil {
			ip = p.ip.String()
		}
		name := p.label
		if p.kind == "hop" {
			name = fmt.Sprintf("hop %d", p.ttl)
		}
		return fmt.Sprintf(`probe="%s",kind="%s",ip="%s"`, labelEscaper.Replace(name), p.kind, ip)
	}
	b01 := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	help("droptrace_up", "gauge", "1 if the internet is up (at least one target answering), 0 during a dropout.")
	fmt.Fprintf(&b, "droptrace_up %d\n", b01(!m.inet.down))
	if m.ipv6 {
		help("droptrace_ipv6_up", "gauge", "1 if IPv6 is up.")
		fmt.Fprintf(&b, "droptrace_ipv6_up %d\n", b01(!m.inet6.down))
	}
	help("droptrace_probe_up", "gauge", "1 if the probe answered its last ping.")
	for _, p := range m.probes {
		if p.ip != nil {
			fmt.Fprintf(&b, "droptrace_probe_up{%s} %d\n", lbl(p), b01(p.lastOK))
		}
	}
	help("droptrace_probe_rtt_ms", "gauge", "Last round-trip time in milliseconds.")
	for _, p := range m.probes {
		if p.ip != nil && p.lastOK {
			fmt.Fprintf(&b, "droptrace_probe_rtt_ms{%s} %g\n", lbl(p), p.lastRTT)
		}
	}
	help("droptrace_probe_pings_total", "counter", "Pings sent since the monitor started.")
	for _, p := range m.probes {
		if p.ip != nil {
			fmt.Fprintf(&b, "droptrace_probe_pings_total{%s} %d\n", lbl(p), p.sentTotal)
		}
	}
	help("droptrace_probe_lost_total", "counter", "Pings lost since the monitor started.")
	for _, p := range m.probes {
		if p.ip != nil {
			fmt.Fprintf(&b, "droptrace_probe_lost_total{%s} %d\n", lbl(p), p.lostTotal)
		}
	}
	help("droptrace_dropouts_total", "counter", "Internet dropouts since the monitor started.")
	fmt.Fprintf(&b, "droptrace_dropouts_total %d\n", m.dropoutsTotal)
	help("droptrace_dropout_seconds_total", "counter", "Seconds of internet dropout since the monitor started (finished dropouts).")
	fmt.Fprintf(&b, "droptrace_dropout_seconds_total %g\n", m.dropoutSecsTotal)
	help("droptrace_degraded", "gauge", "1 while the connection counts as degraded.")
	fmt.Fprintf(&b, "droptrace_degraded %d\n", b01(m.degraded))
	if len(m.lastDNS) > 0 {
		help("droptrace_dns_up", "gauge", "1 if the DNS lookup worked at the last check.")
		for _, c := range m.lastDNS {
			fmt.Fprintf(&b, "droptrace_dns_up{check=\"%s\"} %d\n", labelEscaper.Replace(c.Label), b01(c.OK))
		}
		help("droptrace_dns_lookup_ms", "gauge", "DNS lookup time at the last check.")
		for _, c := range m.lastDNS {
			if c.OK {
				fmt.Fprintf(&b, "droptrace_dns_lookup_ms{check=\"%s\"} %g\n", labelEscaper.Replace(c.Label), c.Ms)
			}
		}
	}
	if len(m.lastTCP) > 0 {
		help("droptrace_tcp_up", "gauge", "1 if the TCP connection worked at the last check.")
		for _, c := range m.lastTCP {
			fmt.Fprintf(&b, "droptrace_tcp_up{check=\"%s\"} %d\n", labelEscaper.Replace(c.Label), b01(c.OK))
		}
		help("droptrace_tcp_connect_ms", "gauge", "TCP connect time at the last check.")
		for _, c := range m.lastTCP {
			if c.OK {
				fmt.Fprintf(&b, "droptrace_tcp_connect_ms{check=\"%s\"} %g\n", labelEscaper.Replace(c.Label), c.Ms)
			}
		}
	}
	help("droptrace_clock_synced", "gauge", "1 if the system clock is synchronised, 0 if not, -1 if unknown.")
	fmt.Fprintf(&b, "droptrace_clock_synced %d\n", m.clockOK)
	help("droptrace_log_bytes", "gauge", "Space used by the logs.")
	fmt.Fprintf(&b, "droptrace_log_bytes %d\n", m.cleanup.LogBytes)
	help("droptrace_disk_free_bytes", "gauge", "Free space on the log disk.")
	fmt.Fprintf(&b, "droptrace_disk_free_bytes %d\n", m.cleanup.Free)
	help("droptrace_info", "gauge", "Version and public IP.")
	fmt.Fprintf(&b, "droptrace_info{version=\"%s\",public_ip=\"%s\"} 1\n", version, m.publicIP)
	rw.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	rw.Write([]byte(b.String()))
}

// webPageLine is what `install` prints about the page.
func webPageLine(cfg *Config) string {
	if cfg.WebPort == 0 {
		return ""
	}
	return "Report page: http://" + displayAddr(cfg) + "/"
}

// webGuard makes the page answer GET and HEAD only (it's read-only; the
// desktop apps' POST routes don't exist here) and adds the usual browser
// security headers to every response.
func webGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(rw, "This page is read-only.", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// withLogin asks for WEB_USER and WEB_PASSWORD (HTTP basic auth) before
// anything else, when they're set.
func withLogin(user, pass string, next http.Handler) http.Handler {
	if user == "" {
		return next
	}
	wantU, wantP := sha256.Sum256([]byte(user)), sha256.Sum256([]byte(pass))
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		gotU, gotP := sha256.Sum256([]byte(u)), sha256.Sum256([]byte(p))
		uOK := subtle.ConstantTimeCompare(gotU[:], wantU[:]) == 1
		pOK := subtle.ConstantTimeCompare(gotP[:], wantP[:]) == 1
		if !ok || !uOK || !pOK {
			rw.Header().Set("WWW-Authenticate", `Basic realm="DropTrace", charset="UTF-8"`)
			http.Error(rw, "Log in to see this page.", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(rw, r)
	})
}
