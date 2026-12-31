// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The speed test uses Cloudflare's public speed test endpoints (no account):
// GET /__down?bytes=N sends N bytes, POST /__up takes them. Or a LibreSpeed
// server named in SPEEDTEST_SERVER (#39): GET garbage.php?ckSize=N sends N
// MiB, POST empty.php takes anything, GET empty.php answers at once. It only
// runs when asked (`droptrace speedtest`, or the buttons in the app), or at
// set times while SPEEDTEST_SCHEDULE is on (speedschedule.go).
//
// Both modes are adaptive. Six connections ask for growing amounts of data,
// and the speed is measured in one-second slices. It stops when two slices in
// a row agree within 5%, after 8 seconds, or when the data cap is used up:
// Quick allows 50 MB for the whole run (for 4G/5G and capped plans), Full
// allows 250 MB (enough to measure gigabit). A run that stops before the
// speed settles at its cap keeps what it measured and is flagged capped: the
// real speed may be higher. One the server cut short (403 or 429: it limits
// how much one address can test in a while) isn't saved at all (#75).
//
// Download requests stay at 8 MiB or under: in testing (#10), the public
// endpoint refused some larger requests (16 MiB, 12 MB) with 403 and passed
// every request of 8 MiB or less.

const (
	speedBase        = "https://speed.cloudflare.com"
	speedConns       = 6
	speedSlice       = time.Second
	speedMaxTime     = 8 * time.Second
	speedAgree       = 0.05
	speedFirstReq    = 256 << 10 // bytes in each connection's first request
	speedMaxDownReq  = 8 << 20   // largest single download request (#10)
	speedMaxUpReq    = 8 << 20   // largest single upload request
	SpeedQuickCapMB  = 50
	SpeedFullCapMB   = 250
	speedDownShare   = 0.6 // of the cap, for the download; the upload gets what's left
	speedLatencyEach = 250 * time.Millisecond
)

// SpeedProgress is what a running test reports a few times a second.
type SpeedProgress struct {
	Phase string  `json:"phase"` // latency, download, upload, done
	Mbps  float64 `json:"mbps"`  // the latest one-second slice
	Frac  float64 `json:"frac"`  // 0-1 through this phase (time or cap, whichever is further)
}

// speedAPI is how one provider's server is asked.
type speedAPI struct {
	name     string                      // as the logs name it: one word
	down     func(n int64) string        // a download of at least n bytes
	up       func(n int64) string        // where n bytes are uploaded
	ping     func() string               // an empty answer, for latency
	firstReq int64                       // each connection's first request
	location func(*http.Response) string // where the answer came from, or ""
	server   string                      // the server, when it's fixed
}

// cloudflareAPI is Cloudflare's speed test, at base.
func cloudflareAPI(base string) speedAPI {
	base = strings.TrimRight(base, "/")
	return speedAPI{
		name:     "Cloudflare",
		down:     func(n int64) string { return fmt.Sprintf("%s/__down?bytes=%d", base, n) },
		up:       func(n int64) string { return fmt.Sprintf("%s/__up?bytes=%d", base, n) },
		ping:     func() string { return base + "/__down?bytes=0" },
		firstReq: speedFirstReq,
		// The Cloudflare location, from the CF-Ray header ("…-SYD").
		location: func(resp *http.Response) string {
			ray := resp.Header.Get("Cf-Ray")
			if i := strings.LastIndexByte(ray, '-'); i > 0 && i < len(ray)-1 {
				return ray[i+1:]
			}
			return ""
		},
	}
}

// libreSpeedAPI is a LibreSpeed server: base is the folder holding
// garbage.php and empty.php. Downloads come in whole MiB.
func libreSpeedAPI(base string) (speedAPI, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if base == "" || err != nil || u.Host == "" {
		return speedAPI{}, errors.New("LibreSpeed needs a server: set SPEEDTEST_SERVER to its address (the folder holding garbage.php and empty.php)")
	}
	b := strings.TrimRight(u.String(), "/") + "/"
	// A fresh query each time, so nothing on the way answers from a cache.
	var seq atomic.Int64
	fresh := func() string { return strconv.FormatInt(time.Now().UnixNano()+seq.Add(1), 36) }
	return speedAPI{
		name: "LibreSpeed",
		down: func(n int64) string {
			return b + "garbage.php?ckSize=" + strconv.FormatInt((n+1<<20-1)>>20, 10) + "&r=" + fresh()
		},
		up:       func(int64) string { return b + "empty.php?r=" + fresh() },
		ping:     func() string { return b + "empty.php?r=" + fresh() },
		firstReq: 1 << 20,
		location: func(*http.Response) string { return "" },
		server:   u.Host,
	}, nil
}

// SpeedProviderName is the provider a request or setting names, as the logs
// name it ("Cloudflare"), or "" for one there isn't.
func SpeedProviderName(id string) string { return SpeedProviders[strings.ToLower(id)] }

type speedTester struct {
	api      speedAPI
	capBytes int64
	client   *http.Client // the transfers: plain HTTP/1.1, one TCP connection per request stream
	pinger   *http.Client // latency probes, on a connection of their own
	progress func(SpeedProgress)
	server   string
	at       SpeedProgress // the phase and how far through, for a failure's message
	mu       sync.Mutex
}

// speedStatusError is a transfer the server answered with something other
// than 200.
type speedStatusError struct {
	code   int
	status string
}

func (e *speedStatusError) Error() string { return "the server answered " + e.status }

// refusedError is a test the server cut short: what was measured is its
// limit, not the line's speed, so it isn't saved.
type refusedError struct {
	name string
	mb   float64
	err  error // the server's answer
}

func (e *refusedError) Error() string {
	return fmt.Sprintf("%s refused to send or take more data after %.1f MB (%v: it limits how much one address can test in a while). That isn't a measure of your line's speed, so it wasn't saved: try again later, or with another provider", e.name, e.mb, e.err)
}

func (e *refusedError) Unwrap() error { return e.err }

// reachError is a server that never answered. It's errSpeedReach.
type reachError struct {
	where string
	err   error
}

var errSpeedReach = errors.New("the speed test server couldn't be reached")

func (e *reachError) Error() string        { return fmt.Sprintf("couldn't reach %s: %v", e.where, e.err) }
func (e *reachError) Unwrap() error        { return e.err }
func (e *reachError) Is(target error) bool { return target == errSpeedReach }

// refused is a 403 or 429: the server won't send or take more just now.
func refused(err error) bool {
	var se *speedStatusError
	return errors.As(err, &se) && (se.code == http.StatusForbidden || se.code == http.StatusTooManyRequests)
}

func (t *speedTester) note(p SpeedProgress) {
	t.mu.Lock()
	t.at = p
	t.mu.Unlock()
	t.progress(p)
}

func newSpeedTester(api speedAPI, capMB int, progress func(SpeedProgress)) *speedTester {
	tr := func(n int) *http.Transport {
		return &http.Transport{
			Proxy:               nil, // a proxy would measure itself
			DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConnsPerHost: n,
			MaxConnsPerHost:     n,
			// HTTP/2 would put every stream on one connection; six separate
			// connections are what fills a fast line.
			TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
		}
	}
	if progress == nil {
		progress = func(SpeedProgress) {}
	}
	return &speedTester{
		api:      api,
		server:   api.server,
		capBytes: int64(capMB) << 20,
		client:   &http.Client{Transport: tr(speedConns)},
		pinger:   &http.Client{Transport: tr(1), Timeout: 5 * time.Second},
		progress: progress,
	}
}

// SpeedOptions say which test to run, and with whom.
type SpeedOptions struct {
	Quick    bool   // 50 MB, not 250 MB
	Iface    string // INTERFACE, to say whether the test was wired or Wi-Fi
	Provider string // cloudflare (or empty), librespeed or ookla
	Server   string // the LibreSpeed server (SPEEDTEST_SERVER)

	OoklaAccept bool   // pass on the person's acceptance of Ookla's terms (SPEEDTEST_OOKLA_ACCEPT)
	OoklaServer string // an Ookla server's ID, or "" for the nearest
}

// SpeedOptionsFor are the options cfg gives, with provider in place of its
// SPEEDTEST_PROVIDER unless empty. A provider cfg doesn't turn on is refused,
// naming the setting that does (#60): what Settings hides can't be run.
func SpeedOptionsFor(cfg *config.Config, quick bool, provider string) (SpeedOptions, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		provider = cfg.SpeedProvider
	}
	o := SpeedOptions{Quick: quick, Iface: cfg.Interface, Provider: provider, Server: cfg.SpeedServer, OoklaAccept: cfg.OoklaAccept, OoklaServer: cfg.OoklaServer}
	switch {
	case SpeedProviderName(provider) == "":
		return o, fmt.Errorf("there's no speed test provider called %q (cloudflare, librespeed or ookla)", provider)
	case provider == "librespeed" && !cfg.SpeedLibre:
		return o, errors.New("the LibreSpeed test is turned off: turn it on, with its server, in Settings, Speed test (SPEEDTEST_LIBRESPEED)")
	case provider == "ookla" && !cfg.SpeedOokla:
		return o, errors.New("the Ookla test is turned off: turn it on in Settings, Speed test (SPEEDTEST_OOKLA)")
	}
	return o, nil
}

// RunSpeedTest runs a whole test: latency, download, then upload.
func RunSpeedTest(ctx context.Context, o SpeedOptions, progress func(SpeedProgress)) (*logstore.SpeedResult, error) {
	capMB, mode := SpeedFullCapMB, "full"
	if o.Quick {
		capMB, mode = SpeedQuickCapMB, "quick"
	}
	var api speedAPI
	switch strings.ToLower(o.Provider) {
	case "", "cloudflare":
		base := speedBase
		if b := os.Getenv("DT_SPEEDTEST_URL"); b != "" { // tests and mirrors
			base = b
		}
		api = cloudflareAPI(base)
	case "librespeed":
		var err error
		if api, err = libreSpeedAPI(o.Server); err != nil {
			return nil, err
		}
	case "ookla":
		start := time.Now()
		r, err := runOokla(ctx, o, progress)
		if r != nil {
			r.Secs = int(time.Since(start).Round(time.Second).Seconds())
		}
		return r, err
	default:
		return nil, fmt.Errorf("there's no speed test provider called %q (cloudflare, librespeed or ookla)", o.Provider)
	}
	t := newSpeedTester(api, capMB, progress)
	// The desktop app keeps running afterwards: don't leave seven connections open.
	defer t.client.CloseIdleConnections()
	defer t.pinger.CloseIdleConnections()
	res, err := t.run(ctx)
	if err != nil {
		return nil, fmt.Errorf("the %s test (up to %d MB) %w", mode, capMB, err)
	}
	res.Mode, res.Provider = mode, api.name
	res.Connection = connectionKind(o.Iface, WifiLive{})
	return res, nil
}

func (t *speedTester) run(ctx context.Context) (*logstore.SpeedResult, error) {
	began := time.Now()
	res := &logstore.SpeedResult{At: began.Unix()}
	t.progress(SpeedProgress{Phase: "latency"})
	t.latency(ctx) // the first one opens the connection; it doesn't count
	var idle []float64
	for i := 0; i < 5; i++ {
		if ms, err := t.latency(ctx); err == nil {
			idle = append(idle, ms)
		} else if i == 0 {
			where := "the speed test server"
			if t.api.server != "" {
				where = t.api.name + " server " + t.api.server
			}
			return nil, &reachError{where, err}
		}
	}
	res.IdleMs = human.Median(idle)

	downBudget := int64(float64(t.capBytes) * speedDownShare)
	d, err := t.measure(ctx, "download", downBudget)
	if err != nil {
		return nil, t.stopped(err)
	}
	res.DownMbps, res.DownCapped, res.DownLoadMs = d.mbps, d.capped, d.loadedMs
	res.DownMB = human.Round1(float64(d.bytes) / (1 << 20))

	u, err := t.measure(ctx, "upload", t.capBytes-d.bytes)
	if err != nil {
		return nil, t.stopped(err)
	}
	res.UpMbps, res.UpCapped, res.UpLoadMs = u.mbps, u.capped, u.loadedMs
	res.UpMB = human.Round1(float64(u.bytes) / (1 << 20))
	res.Server = t.server
	res.Secs = int(time.Since(began).Round(time.Second).Seconds())
	t.progress(SpeedProgress{Phase: "done", Frac: 1})
	return res, nil
}

// stopped says how far a failed phase got.
func (t *speedTester) stopped(err error) error {
	t.mu.Lock()
	at := t.at
	t.mu.Unlock()
	return fmt.Errorf("stopped %.0f%% through the %s: %w", at.Frac*100, at.Phase, err)
}

// latency times an empty download: one round trip on a warm connection.
func (t *speedTester) latency(ctx context.Context) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", t.api.ping(), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", about.Name+"/"+about.Version)
	start := time.Now()
	resp, err := t.pinger.Do(req)
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	ms := float64(time.Since(start).Microseconds()) / 1000
	t.noteServer(resp)
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("the server answered %s", resp.Status)
	}
	return ms, nil
}

// noteServer keeps where an answer came from (Cloudflare's location).
func (t *speedTester) noteServer(resp *http.Response) {
	if s := t.api.location(resp); s != "" {
		t.mu.Lock()
		t.server = s
		t.mu.Unlock()
	}
}

type speedPhase struct {
	mbps     float64
	bytes    int64
	capped   bool
	loadedMs float64
}

// measure runs one direction until the speed settles, time runs out or the
// budget is spent.
func (t *speedTester) measure(parent context.Context, phase string, budget int64) (speedPhase, error) {
	var out speedPhase
	t.mu.Lock()
	t.at = SpeedProgress{Phase: phase}
	t.mu.Unlock()
	if budget <= 0 {
		out.capped = true
		return out, nil
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var moved, reserved atomic.Int64 // bytes transferred; bytes asked for
	var firstErr atomic.Value
	var wg sync.WaitGroup
	up := phase == "upload"
	maxReq := int64(speedMaxDownReq)
	if up {
		maxReq = speedMaxUpReq
	}
	for w := 0; w < speedConns; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			size := t.api.firstReq
			for ctx.Err() == nil {
				before := reserved.Add(size) - size
				if before >= budget { // the budget is spent
					return
				}
				n := min(size, budget-before)
				start := time.Now()
				var err error
				if up {
					err = t.upload(ctx, n, &moved)
				} else {
					err = t.download(ctx, n, &moved)
				}
				if err != nil {
					if ctx.Err() == nil {
						firstErr.CompareAndSwap(nil, err)
						cancel()
					}
					return
				}
				// Quick requests waste time on round trips: ask for more next time.
				if time.Since(start) < speedSlice && size < maxReq {
					size = min(size*2, maxReq)
				}
			}
		}()
	}
	allDone := make(chan struct{})
	go func() { wg.Wait(); close(allDone) }()

	// Latency under load, on its own connection.
	var loaded []float64
	var lmu sync.Mutex
	latDone := make(chan struct{})
	go func() {
		defer close(latDone)
		tk := time.NewTicker(speedLatencyEach)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				if ms, err := t.latency(ctx); err == nil {
					lmu.Lock()
					loaded = append(loaded, ms)
					lmu.Unlock()
				}
			}
		}
	}()

	start := time.Now()
	tk := time.NewTicker(speedSlice)
	defer tk.Stop()
	var slices []float64
	last := int64(0)
	settled := false
loop:
	for {
		select {
		case <-parent.Done():
			cancel()
			<-allDone
			<-latDone
			return out, parent.Err()
		case <-allDone:
			break loop // the budget is spent (or a request failed)
		case <-tk.C:
			now := moved.Load()
			mbps := float64(now-last) * 8 / 1e6 / speedSlice.Seconds()
			last = now
			slices = append(slices, mbps)
			frac := math.Max(time.Since(start).Seconds()/speedMaxTime.Seconds(), float64(now)/float64(budget))
			t.note(SpeedProgress{Phase: phase, Mbps: human.Round1(mbps), Frac: math.Min(frac, 1)})
			// The first slice includes connections starting up; it never counts.
			if n := len(slices); n >= 3 && agree(slices[n-1], slices[n-2]) {
				settled = true
				break loop
			}
			if time.Since(start) >= speedMaxTime {
				break loop
			}
		}
	}
	elapsed := time.Since(start)
	cancel()
	<-allDone
	<-latDone
	// A failed request stops the phase. With two seconds measured, what was
	// measured is kept, flagged. A server that refused more (403 or 429,
	// after several tests from one address) measured its own limit, not the
	// line: that isn't kept at all (#75).
	failed, _ := firstErr.Load().(error)
	if failed != nil && !settled && refused(failed) {
		return out, &refusedError{name: t.api.name, mb: float64(moved.Load()) / (1 << 20), err: failed}
	}
	if failed != nil && !settled && len(slices) < 2 {
		return out, failed
	}
	out.bytes = moved.Load()
	switch n := len(slices); {
	case settled:
		out.mbps = (slices[n-1] + slices[n-2]) / 2
	case n >= 2:
		// Everything after the first second, including the last part slice.
		after := out.bytes - int64(slices[0]*1e6/8*speedSlice.Seconds())
		out.mbps = float64(after) * 8 / 1e6 / (elapsed - speedSlice).Seconds()
	default:
		out.mbps = float64(out.bytes) * 8 / 1e6 / math.Max(elapsed.Seconds(), 0.001)
	}
	out.mbps = human.Round1(out.mbps)
	out.capped = !settled && (reserved.Load() >= budget || failed != nil)
	lmu.Lock()
	out.loadedMs = human.Round1(human.Median(loaded))
	lmu.Unlock()
	return out, nil
}

func agree(a, b float64) bool {
	hi := math.Max(a, b)
	return hi > 0 && math.Abs(a-b)/hi <= speedAgree
}

func (t *speedTester) download(ctx context.Context, n int64, moved *atomic.Int64) error {
	req, err := http.NewRequestWithContext(ctx, "GET", t.api.down(n), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", about.Name+"/"+about.Version)
	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return &speedStatusError{resp.StatusCode, resp.Status}
	}
	t.noteServer(resp)
	// No more than asked for: LibreSpeed sends whole MiB.
	body := io.LimitReader(resp.Body, n)
	buf := make([]byte, 64<<10)
	for {
		k, err := body.Read(buf)
		moved.Add(int64(k))
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// speedPayload is the data uploaded: random-looking, so nothing on the way can
// compress it.
var speedPayload = func() []byte {
	b := make([]byte, 64<<10)
	x := uint32(2463534242)
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x)
	}
	return b
}()

type payloadReader struct {
	left  int64
	moved *atomic.Int64
	off   int
}

func (p *payloadReader) Read(b []byte) (int, error) {
	if p.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(b)) > p.left {
		b = b[:p.left]
	}
	n := copy(b, speedPayload[p.off:])
	p.off = (p.off + n) % len(speedPayload)
	p.left -= int64(n)
	p.moved.Add(int64(n))
	return n, nil
}

func (t *speedTester) upload(ctx context.Context, n int64, moved *atomic.Int64) error {
	body := &payloadReader{left: n, moved: moved}
	req, err := http.NewRequestWithContext(ctx, "POST", t.api.up(n), body)
	if err != nil {
		return err
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("User-Agent", about.Name+"/"+about.Version)
	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return &speedStatusError{resp.StatusCode, resp.Status}
	}
	return nil
}

// SaveSpeedTest records a result in the logs: a SPEEDTEST line in the raw log
// (the analyser makes the report's record from it), and an info line in the
// events log.
func SaveSpeedTest(logDir string, r *logstore.SpeedResult) error {
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		return err
	}
	// This can run as root or an administrator, in a folder the service's
	// user can change: no write follows a link (platform/nofollow.go, #30).
	if err := platform.CheckLogFolder(logDir); err != nil {
		return err
	}
	// Check it can be written before writing anything: the Store doesn't say.
	test := logDir + string(os.PathSeparator) + ".droptrace-write-test"
	os.Remove(test)
	f, err := os.OpenFile(test, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	os.Remove(test)
	st, err := logstore.NewStore(logDir)
	if err != nil {
		return err
	}
	defer st.Close()
	t := time.Unix(r.At, 0)
	st.Raw(t, logstore.SpeedTestLine(r))
	st.Events(t, "EVENT info Speed test: "+r.Summary())
	if n, err := st.TakeWriteErr(); n > 0 {
		return err // the raw log is the record: without it, nothing is saved
	}
	return analyser.AppendSpeedTest(logDir, r)
}
