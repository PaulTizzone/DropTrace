// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// fakeSpeedServer answers like speed.cloudflare.com, sending and taking data
// at about rate bytes per second per connection.
func fakeSpeedServer(rate int) *httptest.Server {
	return httptest.NewServer(fakeSpeedHandler(rate))
}

func fakeSpeedHandler(rate int) http.HandlerFunc {
	chunk := rate / 50
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cf-Ray", "8a1b2c3d4e5f6a7b-SYD")
		switch r.URL.Path {
		case "/__down":
			n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
			buf := make([]byte, chunk)
			for n > 0 {
				k := min(n, chunk)
				if _, err := w.Write(buf[:k]); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				n -= k
				time.Sleep(20 * time.Millisecond)
			}
		case "/__up":
			buf := make([]byte, chunk)
			for {
				_, err := io.ReadFull(r.Body, buf)
				if err != nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		default:
			http.NotFound(w, r)
		}
	}
}

// refusingSpeedServer is fakeSpeedServer, but answers code to every download
// request asked for once after has passed since the first (#10).
func refusingSpeedServer(rate, code int, after time.Duration) *httptest.Server {
	h := fakeSpeedHandler(rate)
	var mu sync.Mutex
	var first time.Time
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__down" && r.URL.Query().Get("bytes") != "0" {
			mu.Lock()
			if first.IsZero() {
				first = time.Now()
			}
			late := time.Since(first) >= after
			mu.Unlock()
			if late {
				http.Error(w, "refused", code)
				return
			}
		}
		h(w, r)
	}))
}

// A 403 or 429 partway measured the server's limit, not the line: the test
// fails, saying so, and nothing is saved (#75).
func TestSpeedTestRefusedPartway(t *testing.T) {
	if testing.Short() {
		t.Skip("takes a few seconds")
	}
	srv := refusingSpeedServer(1<<20, http.StatusTooManyRequests, 1500*time.Millisecond)
	defer srv.Close()
	r, err := newSpeedTester(cloudflareAPI(srv.URL), 250, nil).run(context.Background())
	if err == nil {
		t.Fatalf("a test the server cut short was kept: %+v", r)
	}
	for _, want := range []string{"Cloudflare refused", "429", "isn't a measure of your line's speed", "wasn't saved"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q doesn't say %q", err, want)
		}
	}
	for code, want := range map[int]bool{403: true, 429: true, 404: false, 500: false} {
		if refused(&speedStatusError{code, strconv.Itoa(code)}) != want {
			t.Errorf("refused(%d) isn't %v", code, want)
		}
	}
}

// Refused straight away: the run fails, saying which test and how far.
func TestSpeedTestRefusedAtOnce(t *testing.T) {
	srv := refusingSpeedServer(1<<20, http.StatusForbidden, 0)
	defer srv.Close()
	t.Setenv("DT_SPEEDTEST_URL", srv.URL)
	_, err := RunSpeedTest(context.Background(), SpeedOptions{Quick: true}, nil)
	if err == nil {
		t.Fatal("a refused download was accepted")
	}
	for _, want := range []string{"the quick test (up to 50 MB)", "through the download", "403 Forbidden"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q doesn't say %q", err, want)
		}
	}
}

func TestSpeedTestSettles(t *testing.T) {
	if testing.Short() {
		t.Skip("takes a few seconds")
	}
	srv := fakeSpeedServer(1 << 20) // ~1 MB/s per connection, ~50 Mbps for six
	defer srv.Close()
	var phases []string
	st := newSpeedTester(cloudflareAPI(srv.URL), 250, func(p SpeedProgress) {
		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
		}
	})
	r, err := st.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.DownMbps < 30 || r.DownMbps > 70 || r.UpMbps < 30 || r.UpMbps > 70 {
		t.Errorf("speeds %v down / %v up, want about 50", r.DownMbps, r.UpMbps)
	}
	if r.DownCapped || r.UpCapped {
		t.Errorf("flagged capped with plenty of budget: %+v", r)
	}
	if r.Server != "SYD" {
		t.Errorf("server %q, want SYD", r.Server)
	}
	if strings.Join(phases, ",") != "latency,download,upload,done" {
		t.Errorf("phases %v", phases)
	}
}

func TestSpeedTestCapped(t *testing.T) {
	srv := fakeSpeedServer(4 << 20)
	defer srv.Close()
	st := newSpeedTester(cloudflareAPI(srv.URL), 2, nil) // 2 MB: used up within the first second
	r, err := st.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !r.DownCapped || !r.UpCapped {
		t.Errorf("a 2 MB cap should stop both directions early: %+v", r)
	}
	if r.DownMB+r.UpMB > 2.1 {
		t.Errorf("used %.1f MB, more than the 2 MB cap", r.DownMB+r.UpMB)
	}
	if !strings.Contains(r.Summary(), "capped") {
		t.Errorf("summary doesn't say capped: %s", r.Summary())
	}
}

func TestSaveSpeedTest(t *testing.T) {
	dir := t.TempDir()
	r := &logstore.SpeedResult{At: time.Now().Unix(), Mode: "quick", DownMbps: 95.2, UpMbps: 38.4, IdleMs: 9, DownLoadMs: 40, UpLoadMs: 60, Provider: "Cloudflare", Server: "SYD"}
	if err := SaveSpeedTest(dir, r); err != nil {
		t.Fatal(err)
	}
	day := time.Now().Format(human.DayFormat)
	ev, _ := os.ReadFile(filepath.Join(dir, logstore.FilePrefix+day+".events.log"))
	if !strings.Contains(string(ev), "EVENT info Speed test: 95.2 Mbps down, 38.4 Mbps up (quick test, Cloudflare SYD)") {
		t.Errorf("events log: %s", ev)
	}
	cfg, _ := config.BuildConfig(map[string]string{"LOG_DIR": dir}, true)
	rep := analyser.BuildReport(cfg, &logstore.Store{Dir: dir}, human.StartOfDay(time.Now()), time.Now().Add(time.Minute), nil)
	if len(rep.SpeedTests) != 1 || rep.SpeedTests[0].DownMbps != 95.2 {
		t.Errorf("report speed tests: %+v", rep.SpeedTests)
	}
}

// A speed test saved by an administrator (`sudo droptrace speedtest`) never
// writes through a link the service's user planted in its logs folder (#30).
func TestSaveSpeedTestRefusesLinks(t *testing.T) {
	dir := t.TempDir()
	victim := dir + "/victim"
	os.WriteFile(victim, []byte("keep"), 0o600)
	logs := dir + "/logs"
	os.Mkdir(logs, 0o750)
	r := &logstore.SpeedResult{At: time.Now().Unix(), Mode: "quick", DownMbps: 50, UpMbps: 20}
	day := time.Now().Format(human.DayFormat)
	if err := os.Symlink(victim, logs+"/"+logstore.FilePrefix+day+logstore.RawExt); err != nil {
		t.Skip("no symlinks here")
	}
	os.Symlink(victim, logs+"/"+config.SpeedFile+".tmp")
	if err := SaveSpeedTest(logs, r); err == nil {
		t.Error("saved through a linked day file")
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("a link was followed: %q", b)
	}

	// The folder itself swapped for a link (not root's).
	real := dir + "/real"
	os.Mkdir(real, 0o750)
	os.Symlink(real, dir+"/linked")
	err := SaveSpeedTest(dir+"/linked", r)
	if os.Geteuid() != 0 && err == nil {
		t.Error("saved into a linked logs folder")
	}

	// A plain folder works, with a leftover link at the temporary file.
	plain := dir + "/plain"
	os.Mkdir(plain, 0o750)
	os.Symlink(victim, plain+"/"+config.SpeedFile+".tmp")
	if err := SaveSpeedTest(plain, r); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("a link was followed: %q", b)
	}
	if len(analyser.LoadSpeedTests(plain)) != 1 {
		t.Fatal("speedtests.json not written")
	}
}

// fakeLibreSpeed answers like a LibreSpeed server's backend folder:
// garbage.php sends ckSize MiB, empty.php takes anything (#39).
func fakeLibreSpeed(t *testing.T, gotSizes *[]string) *httptest.Server {
	const rate = 4 << 20 // bytes a second per connection
	chunk := rate / 50
	var mu sync.Mutex
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("r") == "" {
			t.Errorf("%s has no cache-busting r=", r.URL)
		}
		switch r.URL.Path {
		case "/backend/garbage.php":
			ck := r.URL.Query().Get("ckSize")
			mu.Lock()
			*gotSizes = append(*gotSizes, ck)
			mu.Unlock()
			mib, _ := strconv.Atoi(ck)
			n := mib << 20
			buf := make([]byte, chunk)
			for n > 0 {
				k := min(n, chunk)
				if _, err := w.Write(buf[:k]); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				n -= k
				time.Sleep(20 * time.Millisecond)
			}
		case "/backend/empty.php":
			io.Copy(io.Discard, r.Body)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestLibreSpeed(t *testing.T) {
	if testing.Short() {
		t.Skip("takes a few seconds")
	}
	var sizes []string
	srv := fakeLibreSpeed(t, &sizes)
	defer srv.Close()
	r, err := RunSpeedTest(context.Background(), SpeedOptions{Quick: true, Provider: "librespeed", Server: srv.URL + "/backend"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(srv.URL, "http://")
	if r.Provider != "LibreSpeed" || r.Server != host || r.DownMbps <= 0 || r.UpMbps <= 0 {
		t.Errorf("result: %+v", r)
	}
	if r.DownMB+r.UpMB > SpeedQuickCapMB {
		t.Errorf("used %.1f MB down and %.1f MB up, over the quick test's %d MB", r.DownMB, r.UpMB, SpeedQuickCapMB)
	}
	for _, s := range sizes {
		if n, err := strconv.Atoi(s); err != nil || n < 1 || n > 8 {
			t.Errorf("asked for ckSize=%s: whole MiB, 1 to 8", s)
		}
	}
	// The SPEEDTEST line names it, and reads back the same.
	line := logstore.SpeedTestLine(r)
	if !strings.HasSuffix(line, "; server LibreSpeed "+host) {
		t.Errorf("line: %s", line)
	}
}

func TestLibreSpeedNeedsAServer(t *testing.T) {
	_, err := RunSpeedTest(context.Background(), SpeedOptions{Provider: "librespeed"}, nil)
	if err == nil || !strings.Contains(err.Error(), "SPEEDTEST_SERVER") {
		t.Errorf("no server: %v", err)
	}
	if _, err := RunSpeedTest(context.Background(), SpeedOptions{Provider: "ookla"}, nil); err == nil {
		t.Error("an unknown provider ran")
	}
	// Nothing answers: the message names the server.
	_, err = RunSpeedTest(context.Background(), SpeedOptions{Provider: "librespeed", Server: "http://127.0.0.1:1/backend/"}, nil)
	if err == nil || !strings.Contains(err.Error(), "LibreSpeed server 127.0.0.1:1") {
		t.Errorf("unreachable: %v", err)
	}
	api, _ := libreSpeedAPI("https://speed.example.com/backend")
	for n, want := range map[int64]string{1: "ckSize=1&", 1 << 20: "ckSize=1&", 1<<20 + 1: "ckSize=2&", 8 << 20: "ckSize=8&"} {
		if u := api.down(n); !strings.HasPrefix(u, "https://speed.example.com/backend/garbage.php?"+want) {
			t.Errorf("down(%d) = %s", n, u)
		}
	}
}
