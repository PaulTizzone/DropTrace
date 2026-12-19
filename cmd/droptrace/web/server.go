// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// The web page: the same dashboard as the desktop apps, served over HTTP by
// the service, with live data straight from the running monitor. Read-only,
// unless WEB_SETTINGS lets it save settings and profiles through the root
// helper (websave.go, #80). It needs a login
// (WEB_USER and WEB_PASSWORD_HASH) unless WEB_NO_LOGIN is yes; without one it
// leaves the service details out of its reports. HTTPS unless WEB_TLS is off;
// for a trusted network only either way.
// Every build has it; it's off until WEB_PORT is set (the server's install
// sets it with --server).

// StartWebServer serves the page while the monitor runs. It returns a func
// that shuts it down, or nil when WEB_PORT is 0.
func StartWebServer(cfg *config.Config, mon *engine.Monitor) (func(), error) {
	if cfg.WebPort == 0 {
		return nil, nil
	}
	if WebNeedsLogin(cfg) {
		return nil, errors.New(webNeedsLoginText)
	}
	a := NewApp("")
	a.mon, a.ReadOnly = mon, true
	a.hideService = !cfg.WebHasLogin()
	a.webLogin = cfg.WebHasLogin()
	a.diagWhy = diagWebOff(cfg)
	lock := newLockout(cfg, func(ip string, n int) {
		if m := mon; m != nil {
			m.WebLockedOut(time.Now(), ip, n, cfg.LoginLockout)
		}
	})
	lock.log = &signInLog{
		ok: func(ip, user, how string) {
			if m := mon; m != nil {
				m.WebSignIn(time.Now(), ip, user, how)
			}
		},
		bad: func(ip, why string) {
			if m := mon; m != nil {
				m.WebSignInFailed(time.Now(), ip, why)
			}
		},
	}
	if a.webSave = webSaveState(cfg); a.webSave.On {
		// Its settings and profiles: the ones this service monitors. Saving
		// one that changes it restarts the service, and this page with it.
		a.cfgPath = cfg.Path
		a.Native = &webSaver{a: a, user: cfg.WebUser, lock: lock}
	}
	creds, sess := NewWebCredentials(cfg.WebUser, cfg.WebPassHash, cfg.WebPassPlain), newSessions(cfg)
	if cfg.WebHasLogin() {
		a.mfa = newMFA(cfg, config.LogRoot())
	}
	if ws, ok := a.Native.(*webSaver); ok {
		ws.creds, ws.sess, ws.mfa, ws.cfg = creds, sess, a.mfa, cfg
	}
	page := http.NewServeMux()
	page.Handle("/", a.Routes())
	if cfg.Metrics {
		page.HandleFunc("/metrics", func(rw http.ResponseWriter, _ *http.Request) { writeMetrics(rw, mon) })
	}
	mux := http.NewServeMux()
	mux.Handle("/", withLogin(loginUser(cfg), creds, lock, sess, a.mfa, limitExports(page)))
	mux.HandleFunc("/healthz", func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte("ok\n")) }) // no login: for health checks
	srv := &http.Server{Addr: net.JoinHostPort(cfg.WebBind, strconv.Itoa(cfg.WebPort)), Handler: webGuard(mux, a.webSave.On, append(a.diagPosts(), "/logout")...),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 10 * time.Minute,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	var note string
	if cfg.WebTLS {
		tc, n, err := system.WebTLSConfig(cfg)
		if err != nil {
			return nil, err
		}
		srv.TLSConfig, note = tc, n
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		if errors.Is(err, syscall.EACCES) && cfg.WebPort < 1024 {
			return nil, fmt.Errorf("can't start the web page on %s: %v (ports below 1024 need root or the NET_BIND_SERVICE capability: set WEB_PORT to 8443, and WEB_REDIRECT_PORT to 8080)", srv.Addr, err)
		}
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
			to := "another port"
			if errors.Is(err, syscall.EACCES) && cfg.WebRedirect < 1024 {
				to = "8080 (ports below 1024 need root or the NET_BIND_SERVICE capability)"
			}
			note = strings.TrimPrefix(note+"; ", "; ") + fmt.Sprintf("the plain HTTP redirect on port %d couldn't start (%v): set WEB_REDIRECT_PORT to %s, or 0", cfg.WebRedirect, err, to)
			redirect = nil
		} else {
			go redirect.Serve(rl)
		}
	}
	if note != "" && mon != nil {
		mon.Mu.Lock()
		mon.Systemf(time.Now(), "WARNING web page: %s", note)
		mon.Mu.Unlock()
	}
	fmt.Printf("%s %s: report page on %s\n", about.Name, about.Version, WebPageURL(cfg))
	stopChecks := make(chan struct{})
	if cfg.UpdateCheck {
		go webUpdateChecks(mon, stopChecks)
	}
	var once sync.Once
	return func() {
		once.Do(func() { close(stopChecks) })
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

// WebPageURL is the page's address as a person would type it.
func WebPageURL(cfg *config.Config) string {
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
func writeMetrics(rw http.ResponseWriter, m *engine.Monitor) {
	an := m.Analysed(time.Now()) // what the analyser concluded from the raw log
	m.Mu.RLock()
	defer m.Mu.RUnlock()
	var b strings.Builder
	help := func(name, typ, text string) { fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, text, name, typ) }
	lbl := func(p analyser.ProbeLive) string {
		name := p.Label
		if p.Kind == "hop" {
			name = fmt.Sprintf("hop %d", p.TTL)
		}
		if p.Kind == "lan" && name == "" {
			name = "LAN address"
		}
		return fmt.Sprintf(`probe="%s",kind="%s",ip="%s"`, labelEscaper.Replace(name), p.Kind, p.IP)
	}
	b01 := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	help("droptrace_up", "gauge", "1 if the internet is up (at least one target answering), 0 during a dropout.")
	fmt.Fprintf(&b, "droptrace_up %d\n", b01(!an.Internet.Down))
	if m.IPv6 {
		help("droptrace_ipv6_up", "gauge", "1 if IPv6 is up.")
		fmt.Fprintf(&b, "droptrace_ipv6_up %d\n", b01(!an.IPv6.Down))
	}
	help("droptrace_probe_up", "gauge", "1 if the probe answered its last ping.")
	for _, p := range an.Probes {
		if p.IP != "" {
			fmt.Fprintf(&b, "droptrace_probe_up{%s} %d\n", lbl(p), b01(p.OK))
		}
	}
	help("droptrace_probe_rtt_ms", "gauge", "Last round-trip time in milliseconds.")
	for _, p := range an.Probes {
		if p.IP != "" && p.OK {
			fmt.Fprintf(&b, "droptrace_probe_rtt_ms{%s} %g\n", lbl(p), p.RTT)
		}
	}
	help("droptrace_probe_pings_total", "counter", "Pings sent since the monitor started.")
	for _, p := range an.Probes {
		if p.IP != "" {
			fmt.Fprintf(&b, "droptrace_probe_pings_total{%s} %d\n", lbl(p), p.Sent)
		}
	}
	help("droptrace_probe_lost_total", "counter", "Pings lost since the monitor started.")
	for _, p := range an.Probes {
		if p.IP != "" {
			fmt.Fprintf(&b, "droptrace_probe_lost_total{%s} %d\n", lbl(p), p.Lost)
		}
	}
	help("droptrace_dropouts_total", "counter", "Internet dropouts since the monitor started.")
	fmt.Fprintf(&b, "droptrace_dropouts_total %d\n", an.Dropouts)
	help("droptrace_dropout_seconds_total", "counter", "Seconds of internet dropout since the monitor started (finished dropouts).")
	fmt.Fprintf(&b, "droptrace_dropout_seconds_total %g\n", an.DropoutSecs)
	help("droptrace_degraded", "gauge", "1 while the connection counts as degraded.")
	fmt.Fprintf(&b, "droptrace_degraded %d\n", b01(an.Degraded))
	if len(an.DNS) > 0 {
		help("droptrace_dns_up", "gauge", "1 if the DNS lookup worked at the last check.")
		for _, c := range an.DNS {
			fmt.Fprintf(&b, "droptrace_dns_up{check=\"%s\"} %d\n", labelEscaper.Replace(c.Label), b01(c.OK))
		}
		help("droptrace_dns_lookup_ms", "gauge", "DNS lookup time at the last check.")
		for _, c := range an.DNS {
			if c.OK {
				fmt.Fprintf(&b, "droptrace_dns_lookup_ms{check=\"%s\"} %g\n", labelEscaper.Replace(c.Label), c.Ms)
			}
		}
	}
	if len(an.TCP) > 0 {
		help("droptrace_tcp_up", "gauge", "1 if the TCP connection worked at the last check.")
		for _, c := range an.TCP {
			fmt.Fprintf(&b, "droptrace_tcp_up{check=\"%s\"} %d\n", labelEscaper.Replace(c.Label), b01(c.OK))
		}
		help("droptrace_tcp_connect_ms", "gauge", "TCP connect time at the last check.")
		for _, c := range an.TCP {
			if c.OK {
				fmt.Fprintf(&b, "droptrace_tcp_connect_ms{check=\"%s\"} %g\n", labelEscaper.Replace(c.Label), c.Ms)
			}
		}
	}
	help("droptrace_clock_synced", "gauge", "1 if the system clock is synchronised, 0 if not, -1 if unknown.")
	fmt.Fprintf(&b, "droptrace_clock_synced %d\n", an.Clock)
	help("droptrace_log_bytes", "gauge", "Space used by the logs.")
	fmt.Fprintf(&b, "droptrace_log_bytes %d\n", m.Cleanup.LogBytes)
	help("droptrace_disk_free_bytes", "gauge", "Free space on the log disk.")
	fmt.Fprintf(&b, "droptrace_disk_free_bytes %d\n", m.Cleanup.Free)
	help("droptrace_info", "gauge", "Version and public IP.")
	fmt.Fprintf(&b, "droptrace_info{version=\"%s\",public_ip=\"%s\"} 1\n", about.Version, an.PublicIP)
	rw.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	rw.Write([]byte(b.String()))
}

// WebNeedsLogin says the page is on but has no login and WEB_NO_LOGIN isn't
// yes: it then doesn't start (the monitor still records), so the public IP,
// router and route are never shown to the whole network by accident.
func WebNeedsLogin(cfg *config.Config) bool {
	return cfg.WebPort != 0 && !cfg.WebHasLogin() && !cfg.WebNoLogin
}

// loginUser is the user name withLogin asks for: empty (no login) unless the
// password is set too.
func loginUser(cfg *config.Config) string {
	if !cfg.WebHasLogin() {
		return ""
	}
	return cfg.WebUser
}

const webNeedsLoginText = "the web page needs a login: set it with `droptrace web-password --user NAME` (or WEB_NO_LOGIN=yes to serve it to anyone on the network)"

// WebLoginNotice is what `set` adds after saving when the page is on but
// stays off for want of a login, or "".
func WebLoginNotice(cfg *config.Config) string {
	if !WebNeedsLogin(cfg) {
		return ""
	}
	if cfg.WebUser != "" {
		return "! The web page stays off until it has a password: run `" + about.Name + " web-password`."
	}
	return "! The web page stays off until it has a login: run `" + about.Name + " web-password --user NAME`, or set WEB_NO_LOGIN=yes."
}

// WebPageLine is what `install` prints about the page.
func WebPageLine(cfg *config.Config) string {
	if cfg.WebPort == 0 {
		return ""
	}
	if WebNeedsLogin(cfg) {
		return "Report page: off until it has a login. Set it with\n  `" + about.Name + " web-password --user NAME`, or WEB_NO_LOGIN=yes to serve it without one."
	}
	line := "Report page: " + WebPageURL(cfg)
	if cfg.WebTLS && cfg.WebCert == "" {
		line += " (a self-signed certificate: your browser warns about it once)"
	}
	return line
}

// webGuard makes the page answer GET and HEAD only (it's read-only; the
// desktop apps' POST routes don't exist here), and POST to the sign-in
// page, and adds the usual browser
// security headers to every response.
//
// posts are more paths that take a POST whatever saves says (the
// Diagnostics entries, #100), with the same checks.
func webGuard(next http.Handler, saves bool, posts ...string) http.Handler {
	extra := map[string]bool{}
	for _, p := range posts {
		extra[p] = true
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		switch {
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
		case r.Method == http.MethodPost && (r.URL.Path == "/login" || r.URL.Path == "/login/code"):
			// The sign-in form (#111): it checks where it came from itself.
		case r.Method == http.MethodPost && (saves && webPostAllowed(r.URL.Path) || extra[r.URL.Path]):
			// Saving from the page (#80): only from the page itself, and
			// never much.
			if !sameSite(r) {
				http.Error(rw, "Refused: this request didn't come from DropTrace's own page.", http.StatusForbidden)
				return
			}
			limit := int64(webSaveMaxBody)
			if r.URL.Path == "/app/diagnostics" {
				limit = diagMaxBody // a photo (#106)
			}
			r.Body = http.MaxBytesReader(rw, r.Body, limit)
		default:
			h.Set("Allow", "GET, HEAD")
			http.Error(rw, "This page is read-only.", http.StatusMethodNotAllowed)
			return
		}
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
	ok   func(ip, user, how string) // how: "" or which second step (#109)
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
		s.ok(ip, user, "")
	}
}

// signedIn logs a sign-in on the sign-in page: every one, since each is
// someone typing the login. how says which second step it took, if any.
func (s *signInLog) signedIn(ip, user, how string) {
	if s == nil || s.ok == nil {
		return
	}
	s.mu.Lock()
	if s.seen != nil {
		delete(s.seen, ip)
	}
	s.mu.Unlock()
	s.ok(ip, user, how)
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

func newLockout(cfg *config.Config, onLock func(ip string, n int)) *lockout {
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

// webUpdateChecks is the service's update check for the web page's banner
// (#81), with UPDATE_CHECK on: as the desktop app does it, 20 seconds after
// the page starts, then every six hours, until stop closes. It only asks
// GitHub for the latest release's version; it downloads and installs nothing.
func webUpdateChecks(mon *engine.Monitor, stop <-chan struct{}) {
	if about.Version == "dev" || about.Version == "" {
		return
	}
	wait := time.NewTimer(webUpdateFirst)
	defer wait.Stop()
	for {
		select {
		case <-stop:
			return
		case <-wait.C:
		}
		info, err := update.Check(false)
		if mon != nil {
			u := engine.UpdateCheck{Result: "current", From: engine.UpdateFromService}
			switch {
			case err != nil:
				u.Result = "failed"
			case update.NewerVersion(info.Version, about.Version):
				u.Result, u.Latest = "available", info.Version
			default:
				u.Latest = info.Version
			}
			mon.UpdateChecked(time.Now(), u)
		}
		wait.Reset(webUpdateEvery)
	}
}

var webUpdateFirst, webUpdateEvery = 20 * time.Second, 6 * time.Hour
