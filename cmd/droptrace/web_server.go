package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The web page: the same dashboard as the desktop apps, served over HTTP by
// the service, read-only (no Settings tab, nothing can be changed from the
// page), with live data straight from the running monitor. It needs a login
// (WEB_USER and WEB_PASSWORD_HASH) unless WEB_NO_LOGIN is yes; without one it
// leaves the service details out of its reports. HTTPS unless WEB_TLS is off;
// for a trusted network only either way.
// Every build has it; it's off until WEB_PORT is set ("server" is just an
// install option that sets it).

// startWebServer serves the page while the monitor runs. It returns a func
// that shuts it down, or nil when WEB_PORT is 0.
func startWebServer(cfg *Config, r *runner) (func(), error) {
	if cfg.WebPort == 0 {
		return nil, nil
	}
	if webNeedsLogin(cfg) {
		return nil, errors.New(webNeedsLoginText)
	}
	a := newApp("")
	a.mon, a.readOnly = r.mon, true
	a.hideService = !cfg.webHasLogin()
	a.webLogin = cfg.webHasLogin()
	page := http.NewServeMux()
	page.Handle("/", a.routes())
	if cfg.Metrics {
		page.HandleFunc("/metrics", func(rw http.ResponseWriter, _ *http.Request) { writeMetrics(rw, r.mon) })
	}
	lock := newLockout(cfg, func(ip string, n int) {
		if m := r.mon; m != nil {
			m.webLockedOut(time.Now(), ip, n, cfg.LoginLockout)
		}
	})
	lock.log = &signInLog{
		ok: func(ip, user string) {
			if m := r.mon; m != nil {
				m.webSignIn(time.Now(), ip, user)
			}
		},
		bad: func(ip, why string) {
			if m := r.mon; m != nil {
				m.webSignInFailed(time.Now(), ip, why)
			}
		},
	}
	mux := http.NewServeMux()
	mux.Handle("/", withLogin(loginUser(cfg), newWebCredentials(cfg.WebUser, cfg.WebPassHash, cfg.WebPassPlain), lock, limitExports(page)))
	mux.HandleFunc("/healthz", func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("ok\n")) }) // no login: for health checks
	srv := &http.Server{Addr: net.JoinHostPort(cfg.WebBind, strconv.Itoa(cfg.WebPort)), Handler: webGuard(mux),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 10 * time.Minute,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	var note string
	if cfg.WebTLS {
		tc, n, err := webTLSConfig(cfg)
		if err != nil {
			return nil, err
		}
		srv.TLSConfig, note = tc, n
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return nil, fmt.Errorf("can't start the web page on %s: %v (is something else using port %d? set WEB_PORT)", srv.Addr, err, cfg.WebPort)
	}
	if srv.TLSConfig != nil {
		go srv.ServeTLS(ln, "", "")
	} else {
		go srv.Serve(ln)
	}
	var redirect *http.Server
	if cfg.WebTLS && cfg.WebRedirect != 0 {
		redirect = &http.Server{Addr: net.JoinHostPort(cfg.WebBind, strconv.Itoa(cfg.WebRedirect)), Handler: toHTTPS(cfg.WebPort),
			ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
		if rl, err := net.Listen("tcp", redirect.Addr); err != nil {
			note = strings.TrimPrefix(note+"; ", "; ") + fmt.Sprintf("the plain HTTP redirect on port %d couldn't start (%v): set WEB_REDIRECT_PORT to another port, or 0", cfg.WebRedirect, err)
			redirect = nil
		} else {
			go redirect.Serve(rl)
		}
	}
	if note != "" && r.mon != nil {
		r.mon.mu.Lock()
		r.mon.logf(time.Now(), "WARNING web page: %s", note)
		r.mon.mu.Unlock()
	}
	fmt.Printf("%s %s: report page on %s\n", progName, version, webPageURL(cfg))
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		srv.Shutdown(ctx)
		if redirect != nil {
			redirect.Shutdown(ctx)
		}
		cancel()
	}, nil
}

// toHTTPS sends every plain HTTP request on to the same path on the HTTPS
// page. Nothing else is served there.
func toHTTPS(port int) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host == "" || strings.ContainsAny(host, "/\\@") {
			http.Error(rw, "Use https://", http.StatusBadRequest)
			return
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if port != 443 {
			host += ":" + strconv.Itoa(port)
		}
		path := r.URL.EscapedPath()
		if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
			path = "/"
		}
		if r.URL.RawQuery != "" {
			path += "?" + r.URL.RawQuery
		}
		http.Redirect(rw, r, "https://"+host+path, http.StatusTemporaryRedirect) // #nosec G710 -- same host and path, only the scheme changes; "//" paths are made "/". 307, not 308: browsers would remember a permanent redirect for whatever host name was used
	})
}

// webPageURL is the page's address as a person would type it.
func webPageURL(cfg *Config) string {
	scheme, std := "http", 80
	if cfg.WebTLS {
		scheme, std = "https", 443
	}
	host := cfg.WebBind
	if host == "0.0.0.0" || host == "::" {
		host = primaryIP()
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if cfg.WebPort != std {
		host += ":" + strconv.Itoa(cfg.WebPort)
	}
	return scheme + "://" + host + "/"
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

// webNeedsLogin says the page is on but has no login and WEB_NO_LOGIN isn't
// yes: it then doesn't start (the monitor still records), so the public IP,
// router and route are never shown to the whole network by accident.
func webNeedsLogin(cfg *Config) bool {
	return cfg.WebPort != 0 && !cfg.webHasLogin() && !cfg.WebNoLogin
}

// loginUser is the user name withLogin asks for: empty (no login) unless the
// password is set too.
func loginUser(cfg *Config) string {
	if !cfg.webHasLogin() {
		return ""
	}
	return cfg.WebUser
}

const webNeedsLoginText = "the web page needs a login: set it with `droptrace web-password --user NAME` (or WEB_NO_LOGIN=yes to serve it to anyone on the network)"

// webLoginNotice is what `set` adds after saving when the page is on but
// stays off for want of a login, or "".
func webLoginNotice(cfg *Config) string {
	if !webNeedsLogin(cfg) {
		return ""
	}
	if cfg.WebUser != "" {
		return "! The web page stays off until it has a password: run `" + progName + " web-password`."
	}
	return "! The web page stays off until it has a login: run `" + progName + " web-password --user NAME`, or set WEB_NO_LOGIN=yes."
}

// webPageLine is what `install` prints about the page.
func webPageLine(cfg *Config) string {
	if cfg.WebPort == 0 {
		return ""
	}
	if webNeedsLogin(cfg) {
		return "Report page: off until it has a login. Set it with\n  `" + progName + " web-password --user NAME`, or WEB_NO_LOGIN=yes to serve it without one."
	}
	line := "Report page: " + webPageURL(cfg)
	if cfg.WebTLS && cfg.WebCert == "" {
		line += " (a self-signed certificate: your browser warns about it once)"
	}
	return line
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

// withLogin asks for WEB_USER and the password (HTTP basic auth) before
// anything else, when they're set. An address that gets them wrong
// WEB_LOGIN_ATTEMPTS times is locked out for WEB_LOGIN_LOCKOUT.
func withLogin(user string, creds *webCredentials, lock *lockout, next http.Handler) http.Handler {
	if user == "" {
		return next
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		ip := lock.client(r)
		if left := lock.locked(ip, time.Now()); left > 0 {
			rw.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
			http.Error(rw, "Too many wrong logins from this address. Try again in "+fmtDur(left.Truncate(time.Second)+time.Second)+".", http.StatusTooManyRequests)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok || !creds.check(u, p) {
			if ok { // a browser's first request carries no login: only a wrong one counts
				why := "wrong password"
				if u != user {
					why = "wrong user name"
				}
				lock.signIns().wrong(ip, why)
				lock.failed(ip, time.Now())
			}
			rw.Header().Set("WWW-Authenticate", `Basic realm="DropTrace", charset="UTF-8"`)
			http.Error(rw, "Log in to see this page.", http.StatusUnauthorized)
			return
		}
		lock.succeeded(ip)
		lock.signIns().good(ip, u, time.Now())
		next.ServeHTTP(rw, r)
	})
}

// lockout counts wrong logins per client address.
type lockout struct {
	max     int
	window  time.Duration
	proxies []*net.IPNet
	onLock  func(ip string, n int)
	log     *signInLog
	mu      sync.Mutex
	clients map[string]*loginTries
}

// signInLog records sign-ins to the web page, for audit: every wrong login,
// and a right one once per address per signInQuiet. The browser sends the
// login with every request, so logging each one would flood the logs; an
// address that's been quiet that long, or got the login wrong since, is
// logged again.
type signInLog struct {
	ok   func(ip, user string)
	bad  func(ip, why string)
	mu   sync.Mutex
	seen map[string]time.Time
}

const signInQuiet = time.Hour

// signIns is the lockout's sign-in log; nil (which logs nothing) without one.
func (l *lockout) signIns() *signInLog {
	if l == nil {
		return nil
	}
	return l.log
}

func (s *signInLog) good(ip, user string, now time.Time) {
	if s == nil || s.ok == nil {
		return
	}
	s.mu.Lock()
	last, had := s.seen[ip]
	if !had && len(s.seen) >= lockoutCap {
		var oldest string
		for k, v := range s.seen {
			if oldest == "" || v.Before(s.seen[oldest]) {
				oldest = k
			}
		}
		delete(s.seen, oldest)
	}
	if s.seen == nil {
		s.seen = map[string]time.Time{}
	}
	s.seen[ip] = now
	s.mu.Unlock()
	if !had || now.Sub(last) >= signInQuiet {
		s.ok(ip, user)
	}
}

func (s *signInLog) wrong(ip, why string) {
	if s == nil || s.bad == nil {
		return
	}
	s.mu.Lock()
	delete(s.seen, ip)
	s.mu.Unlock()
	s.bad(ip, why)
}

type loginTries struct {
	n     int
	first time.Time
	until time.Time
}

// lockoutCap is the most addresses remembered at once, so a flood of
// addresses can't fill memory; the oldest are forgotten first.
const lockoutCap = 10000

func newLockout(cfg *Config, onLock func(ip string, n int)) *lockout {
	return &lockout{max: cfg.LoginAttempts, window: cfg.LoginLockout, proxies: cfg.TrustedProxy, onLock: onLock, clients: map[string]*loginTries{}}
}

func (l *lockout) on() bool { return l != nil && l.max > 0 && l.window > 0 }

// client is the visitor's address: the connection's, or from a trusted
// proxy, the last address in X-Forwarded-For that isn't one of the proxies.
func (l *lockout) client(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if l == nil || !inNets(net.ParseIP(host), l.proxies) {
		return host
	}
	var hops []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		for _, p := range strings.Split(h, ",") {
			if p = strings.TrimSpace(p); p != "" {
				hops = append(hops, p)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(hops[i])
		if ip == nil {
			break
		}
		if !inNets(ip, l.proxies) {
			return ip.String()
		}
	}
	return host
}

func inNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if ip != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// locked is how much longer ip is locked out (0 if it isn't).
func (l *lockout) locked(ip string, now time.Time) time.Duration {
	if !l.on() {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if c := l.clients[ip]; c != nil && now.Before(c.until) {
		return c.until.Sub(now)
	}
	return 0
}

// failed counts a wrong login; the one that reaches the limit locks the
// address out. Wrong logins older than the window are forgotten.
func (l *lockout) failed(ip string, now time.Time) {
	if !l.on() {
		return
	}
	l.mu.Lock()
	c := l.clients[ip]
	if c == nil || now.Sub(c.first) > l.window {
		if c == nil && len(l.clients) >= lockoutCap {
			l.forgetOldest()
		}
		c = &loginTries{first: now}
		l.clients[ip] = c
	}
	c.n++
	lockNow := c.n >= l.max && !now.Before(c.until)
	n := c.n
	if lockNow {
		c.until = now.Add(l.window)
		c.n, c.first = 0, now
	}
	l.mu.Unlock()
	if lockNow && l.onLock != nil {
		l.onLock(ip, n)
	}
}

func (l *lockout) succeeded(ip string) {
	if !l.on() {
		return
	}
	l.mu.Lock()
	delete(l.clients, ip)
	l.mu.Unlock()
}

func (l *lockout) forgetOldest() {
	// An address no longer locked out goes first, so a flood of new
	// addresses can't push out one that's locked out right now.
	now := time.Now()
	var oldest string
	var at time.Time
	freed := false
	for ip, c := range l.clients {
		unlocked := c.until.IsZero() || !now.Before(c.until)
		switch {
		case unlocked && !freed, (unlocked == freed) && (oldest == "" || c.first.Before(at)):
			oldest, at, freed = ip, c.first, unlocked
		}
	}
	delete(l.clients, oldest)
}

// limitExports lets the page make at most two downloads (PDF, ZIP, CSV,
// text) at once; more get "busy, try again" rather than piling up work.
func limitExports(next http.Handler) http.Handler {
	slots := make(chan struct{}, 2)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/export/") {
			next.ServeHTTP(rw, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			next.ServeHTTP(rw, r)
		default:
			rw.Header().Set("Retry-After", "10")
			http.Error(rw, "Busy making other downloads. Try again in a moment.", http.StatusServiceUnavailable)
		}
	})
}

// webLockedOut logs a web page lockout and raises EVENT_WEB_LOCKOUT.
func (m *Monitor) webLockedOut(t time.Time, ip string, n int, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	detail := fmt.Sprintf("%s got the web page's login wrong %d times, locked out for %s", ip, n, fmtDur(d))
	m.logf(t, "WEB LOGIN LOCKED OUT %s", detail)
	logSignIn(signInLocked, "Web page: "+detail+".")
	m.eng.signal(t, watchSystem, condWebLockout, false, true, detail)
}

// webSignIn logs a right login to the web page (once per address an hour:
// see signInLog), in the details log and the system's log.
func (m *Monitor) webSignIn(t time.Time, ip, user string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logf(t, "WEB LOGIN %s signed in as %q", ip, user)
	logSignIn(signInOK, fmt.Sprintf("Web page: %s signed in as %q.", ip, user))
}

// webSignInFailed logs a wrong login to the web page. The password is never
// logged, nor a wrong user name (people type passwords into it by mistake).
func (m *Monitor) webSignInFailed(t time.Time, ip, why string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logf(t, "WEB LOGIN FAILED %s: %s", ip, why)
	logSignIn(signInFailed, fmt.Sprintf("Web page: a login from %s failed (%s).", ip, why))
}
