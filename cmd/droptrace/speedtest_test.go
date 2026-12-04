package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeSpeedServer answers like speed.cloudflare.com, sending and taking data
// at about rate bytes per second per connection.
func fakeSpeedServer(rate int) *httptest.Server {
	chunk := rate / 50
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	}))
}

func TestSpeedTestSettles(t *testing.T) {
	if testing.Short() {
		t.Skip("takes a few seconds")
	}
	srv := fakeSpeedServer(1 << 20) // ~1 MB/s per connection, ~50 Mbps for six
	defer srv.Close()
	var phases []string
	st := newSpeedTester(srv.URL, 250, func(p SpeedProgress) {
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
	st := newSpeedTester(srv.URL, 2, nil) // 2 MB: used up within the first second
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
	r := &SpeedResult{At: time.Now().Unix(), Mode: "quick", DownMbps: 95.2, UpMbps: 38.4, IdleMs: 9, DownLoadMs: 40, UpLoadMs: 60, Server: "SYD"}
	if err := saveSpeedTest(dir, r); err != nil {
		t.Fatal(err)
	}
	day := time.Now().Format(dayFormat)
	ev, _ := os.ReadFile(filepath.Join(dir, filePrefix+day+".events.log"))
	if !strings.Contains(string(ev), "EVENT info Speed test: 95.2 Mbps down, 38.4 Mbps up (quick test, Cloudflare SYD)") {
		t.Errorf("events log: %s", ev)
	}
	cfg, _ := buildConfig(map[string]string{"LOG_DIR": dir}, true)
	rep := buildReport(cfg, &Store{dir: dir}, startOfDay(time.Now()), time.Now().Add(time.Minute), nil)
	if len(rep.SpeedTests) != 1 || rep.SpeedTests[0].DownMbps != 95.2 {
		t.Errorf("report speed tests: %+v", rep.SpeedTests)
	}
}
