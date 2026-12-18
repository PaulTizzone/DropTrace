// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The CLI's output, as Speedtest CLI 1.2.0 wrote it (anonymised): progress,
// then the result (#54).
func TestReadOoklaSample(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "ookla-1.2.0.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var phases []string
	r, _, err := readOokla(f, func(p SpeedProgress) {
		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(phases, ",") != "latency,download,upload" {
		t.Errorf("progress went %v", phases)
	}
	// bandwidth 100686584 bytes/s is 805.5 Mbps (bytes per second / 125,000)
	if r.DownMbps != 805.5 || r.UpMbps != 61.4 || r.IdleMs != 12 || r.JitterMs != 1.3 || r.DownLoadMs != 13.1 || r.UpLoadMs != 7.8 || r.DownMB != 1075.9 || r.UpMB != 28.6 {
		t.Errorf("result %+v", r)
	}
	if r.LossPct == nil || *r.LossPct != 0 {
		t.Errorf("packet loss %v", r.LossPct)
	}
	if r.Mode != "standard" || r.Provider != "Ookla" || r.Server != "Example Hosting, Sydney (12345)" ||
		r.ResultURL != "https://www.speedtest.net/result/c/00000000-0000-4000-8000-000000000001" || r.DownCapped || r.UpCapped {
		t.Errorf("result %+v", r)
	}
}

// A result without what DropTrace records is refused, not half read; what
// the CLI can't measure is left out; a result page elsewhere isn't kept.
func TestOoklaResultChecks(t *testing.T) {
	const ok = `{"type":"result","ping":{"jitter":2,"latency":20},"download":{"bandwidth":1250000,"bytes":1048576},"upload":{"bandwidth":125000,"bytes":1048576},"server":{"id":7,"name":"S"},"result":{"url":"%s"}}`
	for _, c := range []struct {
		out, url string
		lossNil  bool
		bad      bool
	}{
		{out: strings.Replace(ok, "%s", "https://www.speedtest.net/result/c/abc", 1), url: "https://www.speedtest.net/result/c/abc", lossNil: true},
		{out: strings.Replace(ok, "%s", "https://evil.example.com/x", 1), lossNil: true},
		{out: strings.Replace(ok, "%s", "https://www.speedtest.net/result/c/abc; rm", 1), lossNil: true},
		{out: `{"type":"result","download":{"bandwidth":1},"upload":{"bandwidth":1},"server":{"name":"S"}}`, bad: true},                      // no ping
		{out: `{"type":"result","ping":{"latency":1},"download":{"bandwidth":1},"upload":{"bandwidth":0},"server":{"name":"S"}}`, bad: true}, // no upload
		{out: `{"type":"result","ping":{"latency":1},"download":{"bandwidth":1},"upload":{"bandwidth":1}}`, bad: true},                       // no server
		{out: `{"type":"log","level":"error","message":"Cannot open socket"}`, bad: true},
		{out: "not json at all", bad: true},
	} {
		r, _, err := readOokla(strings.NewReader(c.out), nil2)
		if (err != nil) != c.bad {
			t.Errorf("%s: %v", c.out, err)
			continue
		}
		if c.bad {
			continue
		}
		if r.DownMbps != 10 || r.UpMbps != 1 || r.Server != "S (7)" || r.ResultURL != c.url || (r.LossPct == nil) != c.lossNil {
			t.Errorf("%s: %+v", c.out, r)
		}
	}
}

func nil2(SpeedProgress) {}

// fakeOokla stands in for the CLI: a script at a path FindOokla gives, with
// what it prints and how it ends, and the arguments it got written to a file.
func fakeOokla(t *testing.T, stdout, stderr string, exit int, sleep bool) (args string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in CLI is a shell script")
	}
	dir := t.TempDir()
	out, errf := filepath.Join(dir, "out"), filepath.Join(dir, "err")
	os.WriteFile(out, []byte(stdout), 0o600)
	os.WriteFile(errf, []byte(stderr), 0o600)
	args = filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$@\" > '" + args + "'\ncat '" + out + "'\ncat '" + errf + "' >&2\n"
	if sleep {
		script += "exec sleep 30\n"
	}
	script += "exit " + string(rune('0'+exit)) + "\n"
	p := filepath.Join(dir, "speedtest")
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := FindOokla
	FindOokla = func(context.Context) OoklaInfo { return OoklaInfo{Path: p, Version: "1.2.0.84"} }
	t.Cleanup(func() { FindOokla = old })
	return args
}

func TestRunOokla(t *testing.T) {
	sample, err := os.ReadFile(filepath.Join("testdata", "ookla-1.2.0.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	notAccepted, _ := os.ReadFile(filepath.Join("testdata", "ookla-1.2.0-not-accepted.txt"))

	// Run: the acceptance is passed on only when the person gave it.
	for _, accept := range []bool{false, true} {
		args := fakeOokla(t, string(sample), "", 0, false)
		r, err := RunSpeedTest(context.Background(), SpeedOptions{Provider: "ookla", OoklaAccept: accept, OoklaServer: "12345"}, nil)
		if err != nil || r.DownMbps != 805.5 || r.Mode != "standard" || r.At == 0 {
			t.Fatalf("accept %v: %+v %v", accept, r, err)
		}
		b, _ := os.ReadFile(args)
		got := strings.TrimSpace(string(b))
		want := "--format=jsonl --progress=yes --server-id=12345"
		if accept {
			want = "--format=jsonl --progress=yes --accept-license --accept-gdpr --server-id=12345"
		}
		if got != want {
			t.Errorf("accept %v: ran with %q, want %q", accept, got, want)
		}
	}

	// Not accepted: what to read, and how to accept, not the CLI's text.
	fakeOokla(t, "", string(notAccepted), 1, false)
	_, err = RunSpeedTest(context.Background(), SpeedOptions{Provider: "ookla"}, nil)
	var te *OoklaTermsError
	if !errors.As(err, &te) || te.Passed || !strings.Contains(err.Error(), OoklaEULAURL) || !strings.Contains(err.Error(), "SPEEDTEST_OOKLA_ACCEPT") {
		t.Errorf("not accepted: %v", err)
	}

	// A failure says what the CLI logged.
	fakeOokla(t, `{"type":"log","timestamp":"x","message":"Configuration - Couldn't connect to server (Network is unreachable)","level":"error"}`+"\n", "", 2, false)
	if _, err = RunSpeedTest(context.Background(), SpeedOptions{Provider: "ookla"}, nil); err == nil || !strings.Contains(err.Error(), "Network is unreachable") {
		t.Errorf("failure: %v", err)
	}

	// Stop ends it at once.
	fakeOokla(t, "", "", 0, true)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	if _, err = RunSpeedTest(ctx, SpeedOptions{Provider: "ookla"}, nil); !errors.Is(err, context.Canceled) || time.Since(start) > 10*time.Second {
		t.Errorf("stop: %v after %s", err, time.Since(start))
	}

	// No Quick: it has no data limit.
	if _, err = RunSpeedTest(context.Background(), SpeedOptions{Provider: "ookla", Quick: true}, nil); err == nil || !strings.Contains(err.Error(), "no Quick") {
		t.Errorf("quick: %v", err)
	}
}

// Only Ookla's CLI is run, and only version 1, whose output DropTrace knows.
func TestOoklaVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in CLI is a shell script")
	}
	for out, want := range map[string]string{
		"Speedtest by Ookla 1.2.0.84 (ea6b6773cf) Linux/x86_64-linux-musl 6.1 x86_64\n\nThe official command line client": "1.2.0.84",
		"Speedtest by Ookla 1.0.0.2 (1.0.0.2-1-5e3ef14)":                                                                  "1.0.0.2",
		"speedtest-cli 2.1.3\nPython 3.11.2 (main)":                                                                       "unofficial speedtest-cli",
		"Speedtest by Ookla 2.0.1.5 (abc) Linux":                                                                          "version 1, and this is 2.0",
		"usage: speedtest [-h]":                                                                                           "isn't Ookla's",
		"Unknown option --version\nexit 1":                                                                                "Fedora's speedtest package", // Fedora's own speedtest (#73)
	} {
		out, code := strings.CutSuffix(out, "\nexit 1")
		p := filepath.Join(t.TempDir(), "speedtest")
		exit := ""
		if code {
			exit = "exit 1\n"
		}
		os.WriteFile(p, []byte("#!/bin/sh\nprintf '%s\\n' '"+strings.ReplaceAll(out, "\n", "' '")+"'\n"+exit), 0o700)
		v, err := ooklaVersion(context.Background(), p)
		got := v
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, want) || (err == nil) != (want[0] >= '0' && want[0] <= '9') {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}

// The install guide's address is fixed (#82): Settings, the wizard and check
// link to it, and the Wiki page carries a note not to rename it.
func TestOoklaGuideURLFixed(t *testing.T) {
	if OoklaGuideURL != "https://github.com/PaulTizzone/droptrace/wiki/Installing-Ookla-Speedtest-CLI" {
		t.Errorf("OoklaGuideURL changed to %q: the Wiki page must be renamed to match, and old links break", OoklaGuideURL)
	}
}

// Without the CLI in its fixed places, the message says so and how to install
// it; in Docker, that it can't be there.
func TestFindOoklaNotThere(t *testing.T) {
	for _, p := range OoklaPaths() {
		if _, err := os.Lstat(p); err == nil {
			t.Skip("the CLI is installed here")
		}
	}
	info := FindOokla(context.Background())
	if info.Path != "" || !strings.Contains(info.Problem, "isn't installed") || !strings.Contains(info.Install, OoklaGuideURL) || info.Guide != OoklaGuideURL {
		t.Errorf("%+v", info)
	}
	if _, err := RunSpeedTest(context.Background(), SpeedOptions{Provider: "ookla"}, nil); err == nil || !strings.Contains(err.Error(), "isn't installed") || !strings.Contains(err.Error(), OoklaAppsURL) {
		t.Errorf("run: %v", err)
	}
	old := platform.Packaging
	platform.Packaging = "docker"
	defer func() { platform.Packaging = old }()
	if info := FindOokla(context.Background()); !strings.Contains(info.Problem, "Docker image") {
		t.Errorf("docker: %+v", info)
	}
}

// The fixed places are the only ones: never PATH.
func TestOoklaPaths(t *testing.T) {
	for _, p := range OoklaPaths() {
		if !filepath.IsAbs(p) {
			t.Errorf("%s isn't a fixed place", p)
		}
	}
}
