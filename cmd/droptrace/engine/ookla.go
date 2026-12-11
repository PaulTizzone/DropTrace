package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Ookla's Speedtest CLI as a provider (#54). DropTrace never includes,
// downloads or installs it: its licence doesn't allow passing it on, and is
// for personal, non-commercial use. The person installs Ookla's official CLI
// and accepts Ookla's terms themselves, and DropTrace runs it when asked.
//
// It runs as whoever runs DropTrace (the service's account, root or an
// administrator), so only from fixed places only administrators can change
// (OoklaPaths, platform.CheckAdminOnly), never from PATH. DropTrace never
// accepts Ookla's terms by itself: it passes --accept-license and
// --accept-gdpr only when the person has turned SPEEDTEST_OOKLA_ACCEPT on,
// saying they've read and accept them. Without it, a test runs only where the
// CLI already holds that account's acceptance (someone who ran speedtest once
// and answered its question).
//
// Its test is its own: no Quick or Full, and no data limit (on a fast line it
// uses a gigabyte or more). It reports each result to Ookla, which gives it a
// result page; the record keeps that page's address.

const (
	ooklaTimeout    = 3 * time.Minute // a test takes about 30 seconds
	ooklaMaxOutput  = 4 << 20         // what's read of its output, at most
	OoklaAppsURL    = "https://www.speedtest.net/apps/cli"
	OoklaEULAURL    = "https://www.speedtest.net/about/eula"
	OoklaTermsURL   = "https://www.speedtest.net/about/terms"
	OoklaPrivacyURL = "https://www.speedtest.net/about/privacy"
	OoklaMode       = "standard" // the record's mode: Ookla's own test
)

// OoklaPaths are the only places DropTrace runs the CLI from: where Ookla's
// packages put it, and on Windows the folder the docs name and winget's
// machine-wide links.
func OoklaPaths() []string {
	if runtime.GOOS == "windows" {
		pf := os.Getenv("ProgramFiles")
		if pf == "" {
			pf = `C:\Program Files`
		}
		return []string{filepath.Join(pf, "Ookla", "Speedtest CLI", "speedtest.exe"), filepath.Join(pf, "WinGet", "Links", "speedtest.exe")}
	}
	return []string{"/usr/bin/speedtest", "/usr/local/bin/speedtest"}
}

// OoklaInfo is whether the CLI can be run, for the card, Settings and check.
type OoklaInfo struct {
	Path    string `json:"path,omitempty"`    // the CLI as run (links followed), or one refused
	Version string `json:"version,omitempty"` // e.g. 1.2.0.84
	Problem string `json:"problem,omitempty"` // why it can't be used
	Install string `json:"install,omitempty"` // how to install it here, when it isn't
}

// FindOokla looks for the CLI in OoklaPaths, checks only administrators can
// change it, and asks its version. A Problem says why it can't be used.
var FindOokla = findOokla

func findOokla(ctx context.Context) OoklaInfo {
	switch {
	case platform.Docker():
		return OoklaInfo{Problem: "Ookla's Speedtest CLI can't be in the Docker image: its licence doesn't allow passing it on. Use Cloudflare or LibreSpeed here"}
	case platform.Flatpak():
		return OoklaInfo{Problem: "Ookla's Speedtest CLI can't be in the Flatpak: its licence doesn't allow passing it on. Use Cloudflare or LibreSpeed here"}
	}
	var refused error
	refusedPath := ""
	for _, p := range OoklaPaths() {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		real, err := platform.CheckAdminOnly(p)
		if err != nil {
			if refused == nil {
				refused, refusedPath = err, p
			}
			continue
		}
		info := OoklaInfo{Path: real}
		info.Version, err = ooklaVersion(ctx, real)
		if err != nil {
			info.Problem = err.Error()
		}
		return info
	}
	if refused != nil {
		return OoklaInfo{Path: refusedPath, Problem: "Ookla's Speedtest CLI can't be used: " + refused.Error() + ". Only an administrator should be able to change it"}
	}
	return OoklaInfo{Problem: "Ookla's Speedtest CLI isn't installed", Install: OoklaInstallSteps()}
}

var ooklaVersionRe = regexp.MustCompile(`^Speedtest by Ookla (\d+)\.(\d+)\.(\d+)(?:\.\d+)?\b`)

// ooklaVersion asks the CLI its version, and refuses a program that isn't
// Ookla's (the unofficial Python speedtest-cli installs a speedtest too) or
// a version whose output DropTrace doesn't know.
func ooklaVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version") // #nosec G204 -- a fixed, administrator-only path (FindOokla)
	cmd.Env = ooklaEnv()
	platform.HideWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &limitWriter{w: &out, n: 4096}, &limitWriter{w: &out, n: 4096}
	err := cmd.Run()
	first, _, _ := strings.Cut(strings.TrimSpace(out.String()), "\n")
	first = strings.TrimSpace(first)
	m := ooklaVersionRe.FindStringSubmatch(first)
	switch {
	case m != nil && m[1] == "1":
		return strings.Fields(first)[3], nil
	case m != nil:
		return "", fmt.Errorf("DropTrace reads Ookla's Speedtest CLI version 1, and this is %s.%s: look for a DropTrace update, or install version 1 from %s", m[1], m[2], OoklaAppsURL)
	case strings.HasPrefix(first, "speedtest-cli") || strings.Contains(out.String(), "Python"):
		return "", fmt.Errorf("%s is the unofficial speedtest-cli (Python), not Ookla's Speedtest CLI: remove it and install Ookla's from %s", path, OoklaAppsURL)
	case err != nil:
		return "", fmt.Errorf("%s didn't run: %v", path, err)
	}
	return "", fmt.Errorf("%s isn't Ookla's Speedtest CLI (it says %q)", path, human.Truncate(first, 80))
}

// OoklaInstallSteps says how to install the CLI on this system, briefly.
func OoklaInstallSteps() string {
	accept := " Then run speedtest once in a terminal, read Ookla's terms and accept them."
	switch runtime.GOOS {
	case "windows":
		return "Install it yourself: download it from " + OoklaAppsURL + " and, as an administrator, put speedtest.exe in C:\\Program Files\\Ookla\\Speedtest CLI\\ (DropTrace runs it only from there or from winget's machine-wide links); or in an administrator's terminal: winget install --id Ookla.Speedtest.CLI --scope machine." + accept
	case "linux":
		where := " DropTrace runs it only from /usr/bin/speedtest or /usr/local/bin/speedtest."
		switch linuxFamily() {
		case "debian":
			return "Install it yourself: add Ookla's apt repository as " + OoklaAppsURL + " shows, then: sudo apt install speedtest." + where + accept
		case "fedora":
			return "Install it yourself: add Ookla's rpm repository as " + OoklaAppsURL + " shows, then: sudo dnf install speedtest." + where + accept
		case "arch":
			return "Install it yourself: the AUR package ookla-speedtest-bin, or Ookla's Linux download from " + OoklaAppsURL + " put in place with: sudo install -m 755 speedtest /usr/local/bin/." + where + accept
		}
		return "Install it yourself: download Ookla's Linux build from " + OoklaAppsURL + ", then: sudo install -m 755 speedtest /usr/local/bin/." + where + accept
	}
	return "Install it yourself from " + OoklaAppsURL + ", owned by root in /usr/local/bin." + accept
}

// linuxFamily is debian, fedora (Fedora, RHEL and their kin), arch or "",
// from /etc/os-release.
func linuxFamily() string {
	b, _ := os.ReadFile("/etc/os-release")
	ids := ""
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && (k == "ID" || k == "ID_LIKE") {
			ids += " " + strings.ToLower(strings.Trim(v, `"' `))
		}
	}
	for _, f := range strings.Fields(ids) {
		switch f {
		case "debian", "ubuntu":
			return "debian"
		case "fedora", "rhel", "centos":
			return "fedora"
		case "arch":
			return "arch"
		}
	}
	return ""
}

// OoklaTermsError is the CLI refusing to run until Ookla's terms are
// accepted for this account.
type OoklaTermsError struct{ Passed bool } // whether DropTrace passed on the person's acceptance

func (e *OoklaTermsError) Error() string {
	if e.Passed {
		return "Ookla's Speedtest CLI still asked for its terms to be accepted, though SPEEDTEST_OOKLA_ACCEPT passed your acceptance on: run speedtest once in a terminal to see what it asks"
	}
	return "Ookla's terms haven't been accepted for this account. Read Ookla's EULA (" + OoklaEULAURL + "), Terms of Use (" + OoklaTermsURL + ") and Privacy Policy (" + OoklaPrivacyURL +
		"). To accept them for tests you run yourself, run speedtest once in a terminal and answer its question. The desktop app's tests run as the service, which nobody can answer for: turn on \"I've read and accept Ookla's terms\" in Settings, Speed test (SPEEDTEST_OOKLA_ACCEPT=on)"
}

// ooklaEnv is the CLI's environment: DropTrace's own, with a home folder if
// there's none (without one it stops; /nonexistent keeps nothing).
func ooklaEnv() []string {
	env := os.Environ()
	if runtime.GOOS != "windows" && os.Getenv("HOME") == "" {
		env = append(env, "HOME=/nonexistent")
	}
	return env
}

// RunOokla runs a test with Ookla's CLI: o's OoklaAccept and OoklaServer
// are passed on; Quick isn't offered.
func runOokla(parent context.Context, o SpeedOptions, progress func(SpeedProgress)) (*logstore.SpeedResult, error) {
	if o.Quick {
		return nil, errors.New("there's no Quick test with Ookla: it uses as much data as it needs (a gigabyte or more on a fast line). Run a full test, or use Cloudflare or LibreSpeed for a test with a data limit")
	}
	if progress == nil {
		progress = func(SpeedProgress) {}
	}
	info := FindOokla(parent)
	if info.Problem != "" {
		if info.Install != "" {
			return nil, errors.New(info.Problem + ". " + info.Install)
		}
		return nil, errors.New(info.Problem)
	}
	args := []string{"--format=jsonl", "--progress=yes"}
	if o.OoklaAccept {
		args = append(args, "--accept-license", "--accept-gdpr")
	}
	if o.OoklaServer != "" {
		args = append(args, "--server-id="+o.OoklaServer)
	}
	ctx, cancel := context.WithTimeout(parent, ooklaTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, info.Path, args...) // #nosec G204 -- a fixed, administrator-only path (FindOokla) and fixed arguments
	cmd.Env = ooklaEnv()
	cmd.WaitDelay = 5 * time.Second
	platform.HideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &limitWriter{w: &stderr, n: 16 << 10}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	at := time.Now()
	progress(SpeedProgress{Phase: "latency"})
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the Ookla test didn't start: %w", err)
	}
	res, logged, readErr := readOokla(io.LimitReader(out, ooklaMaxOutput), progress)
	io.Copy(io.Discard, out) // past the limit: let it finish
	waitErr := cmd.Wait()
	switch {
	case parent.Err() != nil:
		return nil, parent.Err() // stopped
	case ctx.Err() != nil:
		return nil, fmt.Errorf("the Ookla test didn't finish within %s, so it was stopped", human.Dur(ooklaTimeout))
	case waitErr != nil:
		if s := stderr.String(); strings.Contains(s, "--accept-license") || strings.Contains(s, "--accept-gdpr") {
			return nil, &OoklaTermsError{Passed: o.OoklaAccept}
		}
		why := logged
		if why == "" {
			why = lastLine(stderr.String())
		}
		if why == "" {
			why = waitErr.Error()
		}
		return nil, fmt.Errorf("the Ookla test stopped: %s", human.Truncate(why, 300))
	case readErr != nil:
		return nil, fmt.Errorf("%w (Ookla's Speedtest CLI %s)", readErr, info.Version)
	}
	res.At = at.Unix()
	res.Connection = connectionKind(o.Iface, WifiLive{})
	progress(SpeedProgress{Phase: "done", Frac: 1})
	return res, nil
}

// ooklaLine is one line of the CLI's --format=jsonl output: progress
// (ping, download, upload), the result, or a log message.
type ooklaLine struct {
	Type string `json:"type"`
	Ping *struct {
		Jitter   float64 `json:"jitter"`
		Latency  float64 `json:"latency"`
		Progress float64 `json:"progress"`
	} `json:"ping"`
	Download   *ooklaTransfer `json:"download"`
	Upload     *ooklaTransfer `json:"upload"`
	PacketLoss *float64       `json:"packetLoss"` // missing when it can't be measured
	Server     *struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Location string `json:"location"`
	} `json:"server"`
	Result *struct {
		URL string `json:"url"`
	} `json:"result"`
	Level   string `json:"level"`   // a log line's
	Message string `json:"message"` // a log line's
}

type ooklaTransfer struct {
	Bandwidth float64 `json:"bandwidth"` // bytes a second
	Bytes     int64   `json:"bytes"`
	Progress  float64 `json:"progress"`
	Latency   *struct {
		IQM float64 `json:"iqm"`
	} `json:"latency"`
}

func (t *ooklaTransfer) mbps() float64 { return human.Round1(t.Bandwidth * 8 / 1e6) }

// readOokla reads the CLI's output: progress as it comes, then the result.
// logged is the last error it logged, for a failure's message.
func readOokla(r io.Reader, progress func(SpeedProgress)) (res *logstore.SpeedResult, logged string, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 256<<10)
	var last *ooklaLine
	for sc.Scan() {
		var l ooklaLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue // not JSON: nothing DropTrace uses
		}
		switch {
		case l.Type == "ping" && l.Ping != nil:
			progress(SpeedProgress{Phase: "latency", Frac: l.Ping.Progress})
		case l.Type == "download" && l.Download != nil:
			progress(SpeedProgress{Phase: "download", Mbps: l.Download.mbps(), Frac: l.Download.Progress})
		case l.Type == "upload" && l.Upload != nil:
			progress(SpeedProgress{Phase: "upload", Mbps: l.Upload.mbps(), Frac: l.Upload.Progress})
		case l.Type == "log" && (l.Level == "error" || l.Level == "fatal"):
			logged = l.Message
		case l.Type == "result":
			last = &l
		}
	}
	if last == nil {
		return nil, logged, errors.New("the Ookla test gave no result")
	}
	res, err = ooklaResult(last)
	return res, logged, err
}

var ooklaResultURL = regexp.MustCompile(`^https://www\.speedtest\.net/result/[A-Za-z0-9/._-]{1,100}$`)

// ooklaResult is the record of a result line, or an error if it lacks what
// DropTrace records (output from a version it doesn't know).
func ooklaResult(l *ooklaLine) (*logstore.SpeedResult, error) {
	if l.Ping == nil || l.Download == nil || l.Upload == nil || l.Server == nil || l.Server.Name == "" || l.Download.Bandwidth <= 0 || l.Upload.Bandwidth <= 0 {
		return nil, errors.New("the Ookla test gave a result DropTrace can't read: look for a DropTrace update")
	}
	r := &logstore.SpeedResult{Mode: OoklaMode, Provider: "Ookla",
		DownMbps: l.Download.mbps(), UpMbps: l.Upload.mbps(),
		DownMB: human.Round1(float64(l.Download.Bytes) / (1 << 20)), UpMB: human.Round1(float64(l.Upload.Bytes) / (1 << 20)),
		IdleMs: human.Round1(l.Ping.Latency), JitterMs: human.Round1(l.Ping.Jitter)}
	if l.Download.Latency != nil {
		r.DownLoadMs = human.Round1(l.Download.Latency.IQM)
	}
	if l.Upload.Latency != nil {
		r.UpLoadMs = human.Round1(l.Upload.Latency.IQM)
	}
	if l.PacketLoss != nil && *l.PacketLoss >= 0 && *l.PacketLoss <= 100 {
		loss := human.Round1(*l.PacketLoss)
		r.LossPct = &loss
	}
	r.Server = strings.TrimSpace(l.Server.Name)
	if loc := strings.TrimSpace(l.Server.Location); loc != "" {
		r.Server += ", " + loc
	}
	if l.Server.ID > 0 {
		r.Server += fmt.Sprintf(" (%d)", l.Server.ID)
	}
	r.Server = human.Truncate(r.Server, 120)
	if l.Result != nil && ooklaResultURL.MatchString(l.Result.URL) {
		r.ResultURL = l.Result.URL
	}
	return r, nil
}

// limitWriter keeps the first n bytes written and drops the rest.
type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(b []byte) (int, error) {
	if k := min(len(b), l.n); k > 0 {
		l.w.Write(b[:k])
		l.n -= k
	}
	return len(b), nil
}

// lastLine is the last line of text with something on it.
func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(ls[len(ls)-1])
}
