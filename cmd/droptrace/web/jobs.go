// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// The things the desktop app does for its window: Re-measure, the speed test
// and the Welcome Wizard's "shown already" marker. Re-measure runs inside the
// app as the person using it (no admin needed to measure); saving the result
// into the service's files goes through the admin prompt (UAC or pkexec) on
// a system install, or straight to the files in user mode. The speed test is
// run by the service, which the app asks with a request file (#36,
// engine/speedservice.go), or by the app's own monitor in user mode.
//
//	GET  /app/wizard          {show}         POST /app/wizard {done:true}
//	GET  /app/remeasure       job state      POST /app/remeasure  starts one
//	GET  /app/speedtest       test state     POST /app/speedtest {mode, provider} or {stop:true}
//	GET  /app/speedtest/providers   what the card offers (#39)
//	GET  /api/speedtests      saved results, newest last (every edition)

// Exit codes from apply-config and the save commands, which the desktop
// apps turn into messages.
const (
	ApplyOK          = 0
	ApplyInvalid     = 2
	ApplyWriteFailed = 3
	ApplyNoRestart   = 4
)

// ErrCancelled is an admin prompt that was dismissed.
var ErrCancelled = errors.New("cancelled")

// job is one background run with progress the page polls.
type job struct {
	mu     sync.Mutex
	State  string  `json:"state"` // idle, running, done, failed
	Phase  string  `json:"phase,omitempty"`
	Frac   float64 `json:"frac"`
	Mbps   float64 `json:"mbps,omitempty"`
	Note   string  `json:"note,omitempty"`
	Error  string  `json:"error,omitempty"`
	Result any     `json:"result,omitempty"`
	Old    any     `json:"old,omitempty"`
	Start  int64   `json:"start,omitempty"`
	Secs   int64   `json:"secs,omitempty"` // how long it takes in all, when known
	cancel context.CancelFunc
}

func (j *job) snapshot() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	b, _ := json.Marshal(j)
	var m map[string]any
	json.Unmarshal(b, &m)
	if m["state"] == "" || m["state"] == nil {
		m["state"] = "idle"
	}
	return m
}

func (j *job) set(f func(j *job)) {
	j.mu.Lock()
	f(j)
	j.mu.Unlock()
}

// begin starts run in the background unless one is running already.
func (j *job) begin(run func(ctx context.Context, j *job) (result any, err error)) bool {
	j.mu.Lock()
	if j.State == "running" {
		j.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.State, j.Phase, j.Frac, j.Mbps, j.Note, j.Error, j.Result, j.Old, j.Start, j.cancel =
		"running", "", 0, 0, "", "", nil, nil, time.Now().Unix(), cancel
	j.mu.Unlock()
	go func() {
		res, err := run(ctx, j)
		j.set(func(j *job) {
			if err != nil {
				j.State, j.Error = "failed", err.Error()
				if errors.Is(err, context.Canceled) {
					j.State, j.Error = "idle", ""
				}
				return
			}
			j.State, j.Result, j.Frac = "done", res, 1
		})
	}()
	return true
}

func (j *job) stop() {
	j.mu.Lock()
	if j.cancel != nil {
		j.cancel()
	}
	j.mu.Unlock()
}

// MeasureRunner is a stand-in for the preview build, which has no network to
// measure (its speed test is engine.SpeedTestRunner).
var MeasureRunner = engine.MeasureBaseline

// adminAccount is platform.AdminAccount, swapped in tests so they don't
// depend on the account running them.
var adminAccount = platform.AdminAccount

func (a *App) jobRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/app/wizard", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			os.MkdirAll(filepath.Dir(welcomeMarker()), 0o755)
			err := os.WriteFile(welcomeMarker(), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
			WriteJSON(rw, map[string]any{"ok": err == nil})
			return
		}
		// It opens by itself only for an account that can save what it
		// asks: an administrator's, or the person's own install (#88).
		_, err := os.Stat(welcomeMarker())
		show := os.IsNotExist(err) && (platform.UserMode() || PreviewService != "" || adminAccount())
		WriteJSON(rw, map[string]any{"show": show, "user_mode": platform.UserMode(), "preview": PreviewService != ""})
	})
}

// measureRoutes are Re-measure and the speed test: the desktop app's, and
// the web page's when it may save (#80). Both run in the monitor.
func (a *App) measureRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/app/remeasure", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if r.URL.Query().Get("stop") != "" {
				a.measureJob.stop()
			} else {
				a.measureJob.begin(a.runMeasure)
			}
		}
		WriteJSON(rw, a.measureJob.snapshot())
	})
	mux.HandleFunc("/app/speedtest", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			var in struct {
				Mode     string `json:"mode"`
				Stop     bool   `json:"stop"`
				Provider string `json:"provider"`
			}
			json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
			test := "full"
			switch {
			case in.Stop:
				test = "stop"
			case in.Mode == "quick":
				test = "quick"
			}
			if err := a.askSpeedTest(test, strings.ToLower(in.Provider)); err != nil {
				http.Error(rw, err.Error(), http.StatusConflict)
				return
			}
		}
		WriteJSON(rw, a.speedTestStatus())
	})
	mux.HandleFunc("/app/speedtest/providers", func(rw http.ResponseWriter, r *http.Request) {
		WriteJSON(rw, a.speedProviders())
	})
}

// speedChoice is what the speed test card offers (#39).
type speedChoice struct {
	Providers []speedProvider `json:"providers"` // Cloudflare, and LibreSpeed and Ookla while they're on (#60)
	Default   string          `json:"provider"`  // SPEEDTEST_PROVIDER
}

type speedProvider struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Server string            `json:"server,omitempty"` // LibreSpeed's host, or the Ookla server ID chosen
	Ookla  *engine.OoklaInfo `json:"ookla,omitempty"`  // the CLI found, or why it can't be used
	Accept bool              `json:"accept,omitempty"` // SPEEDTEST_OOKLA_ACCEPT
}

// speedProviders are the providers this profile's settings turn on (#60):
// Cloudflare always, LibreSpeed and Ookla while they're on. Ookla's comes
// with whether its CLI was found, so the card can say why it can't run.
func (a *App) speedProviders() speedChoice {
	out := speedChoice{Providers: []speedProvider{{ID: "cloudflare", Name: "Cloudflare"}}, Default: "cloudflare"}
	cfg, _ := a.Config()
	if cfg == nil {
		return out
	}
	if u, err := url.Parse(cfg.SpeedServer); err == nil && cfg.SpeedLibre && cfg.SpeedServer != "" {
		out.Providers = append(out.Providers, speedProvider{ID: "librespeed", Name: "LibreSpeed", Server: u.Host})
	}
	if cfg.SpeedOokla {
		o := ooklaInfo()
		out.Providers = append(out.Providers, speedProvider{ID: "ookla", Name: "Ookla", Server: cfg.OoklaServer, Ookla: &o, Accept: cfg.OoklaAccept})
	}
	for _, p := range out.Providers {
		if p.ID == cfg.SpeedProvider {
			out.Default = p.ID
		}
	}
	return out
}

// ooklaInfo is engine.FindOokla, kept for a minute: it runs the CLI to ask
// its version, and the card asks each time it's drawn.
var ooklaCache struct {
	sync.Mutex
	at   time.Time
	info engine.OoklaInfo
}

func ooklaInfo() engine.OoklaInfo {
	ooklaCache.Lock()
	defer ooklaCache.Unlock()
	if time.Since(ooklaCache.at) > time.Minute {
		ooklaCache.info, ooklaCache.at = engine.FindOokla(context.Background()), time.Now()
	}
	return ooklaCache.info
}

// ooklaRecheck looks for the CLI again, for Settings' Check again (#78):
// someone who's just installed it needn't wait for the minute to pass.
func (a *App) ooklaRecheck(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(rw, "POST only", http.StatusMethodNotAllowed)
		return
	}
	ooklaCache.Lock()
	ooklaCache.at = time.Time{}
	ooklaCache.Unlock()
	WriteJSON(rw, ooklaInfo())
}

// speedAskWait is how long the service has to take up a request.
var speedAskWait = 15 * time.Second

// askSpeedTest starts or stops a speed test: in this app's own monitor (user
// mode), or by asking the service (engine/speedservice.go).
func (a *App) askSpeedTest(test, provider string) error {
	if provider != "" && engine.SpeedProviderName(provider) == "" {
		return fmt.Errorf("there's no speed test provider called %q", provider)
	}
	if test != "stop" {
		// The service refuses it too; this says so straight away.
		if cfg, _ := a.Config(); cfg != nil {
			if _, err := engine.SpeedOptionsFor(cfg, test == "quick", provider); err != nil {
				return err
			}
		}
	}
	if provider == "ookla" && test == "quick" {
		return errors.New("there's no Quick test with Ookla: it uses as much data as it needs")
	}
	if mon := a.monitor(); mon != nil {
		if test == "stop" {
			mon.Speed.Stop()
		} else {
			mon.Speed.Start(strconv.FormatInt(time.Now().UnixNano(), 16), test, provider)
		}
		return nil
	}
	if a.RequestsDir == "" {
		return errors.New("speed tests run in the monitor, which this app can't ask from here. In a terminal: droptrace speedtest")
	}
	cfg, _ := a.Config()
	if cfg == nil {
		return errors.New("the settings can't be read")
	}
	if test != "stop" {
		if !a.Fixed && !config.IsActiveConfig(a.Path()) {
			return fmt.Errorf("speed tests are recorded in the profile being monitored, %s: show that profile to run one", config.ActiveProfile())
		}
		if _, fresh := engine.ReadStatus(cfg.LogDir); !fresh {
			return errors.New("the monitor isn't running, so it can't run a speed test: start it first")
		}
	}
	id, err := engine.RequestSpeedTest(a.RequestsDir, test, provider)
	switch {
	case errors.Is(err, fs.ErrPermission):
		who := "every user"
		if runtime.GOOS == "linux" {
			who = "the " + platform.LogGroupName + " group (log out and back in after being added to it)"
		}
		return fmt.Errorf("you can't ask the monitor for a speed test: only people who may read the logs can (%s), and nobody but administrators when LOGS_READABLE_BY is admins", who)
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("the requests folder %s is missing: install DropTrace again to make it", a.RequestsDir)
	case err != nil:
		return fmt.Errorf("couldn't ask the monitor for a speed test: %v", err)
	}
	if test != "stop" {
		a.Mu.Lock()
		a.speedFollow, a.speedAsked = id, time.Now()
		a.Mu.Unlock()
	}
	return nil
}

// speedTestStatus is the test this window asked for, or one running now.
func (a *App) speedTestStatus() engine.SpeedStatus {
	if mon := a.monitor(); mon != nil {
		return mon.Speed.Status()
	}
	st := engine.SpeedStatus{State: "idle"}
	if cfg, _ := a.Config(); cfg != nil {
		if s, err := engine.ReadSpeedStatus(cfg.LogDir); err == nil {
			st = *s
		}
	}
	a.Mu.Lock()
	defer a.Mu.Unlock()
	switch {
	case st.State == "running": // this window's, or someone else's (a request while it runs is ignored)
		a.speedFollow, a.speedAsked = st.ID, time.Time{}
		return st
	case a.speedFollow != "" && st.ID == a.speedFollow: // it ended: shown once
		a.speedFollow = ""
		return st
	case a.speedFollow != "" && !a.speedAsked.IsZero():
		if time.Since(a.speedAsked) < speedAskWait {
			return engine.SpeedStatus{State: "running", ID: a.speedFollow} // waiting for the service
		}
		a.speedFollow = ""
		return engine.SpeedStatus{State: "failed", Error: "the monitor didn't take up the request. Is the service running?"}
	}
	a.speedFollow = ""
	return engine.SpeedStatus{State: "idle"}
}

func (a *App) runMeasure(ctx context.Context, j *job) (any, error) {
	cfg, _ := a.Config()
	old, _ := analyser.LoadBaseline(cfg.LogDir)
	j.set(func(j *job) { j.Old, j.Secs = old.Alone(), int64(analyser.BaselineFor(cfg).Seconds()) })
	// A speed test while it measures would skew the connection's normal, so
	// it measures again, as the monitor's own baseline does (#75).
	again := ""
	for {
		start := time.Now()
		bl, err := MeasureRunner(ctx, cfg, old, func(frac float64, note string) {
			j.set(func(j *job) { j.Frac, j.Note = frac, again+note })
		})
		if errors.Is(err, engine.ErrCantPing) {
			return nil, errors.New("this computer doesn't let a normal user ping, so the app can't measure. Run in a terminal: sudo droptrace setup")
		}
		if err != nil || !engine.SpeedTestDuring(cfg.LogDir, start, time.Now()) {
			return bl, err
		}
		again = "measuring again (a speed test ran while it measured): "
		j.set(func(j *job) { j.Start, j.Frac, j.Note = time.Now().Unix(), 0, again })
	}
}

// WelcomeMarkerName is the file, in the person's own config folder
// (WelcomeDirName inside os.UserConfigDir), that says they've seen the
// Welcome Wizard. A purge deletes the one of the person who runs it.
const WelcomeMarkerName = ".welcomed"

// WelcomeDirName is DropTrace's folder in the person's config folder.
func WelcomeDirName() string {
	if runtime.GOOS == "windows" {
		return "DropTrace"
	}
	return "droptrace"
}

// welcomeMarker is the file that says this person has seen the Welcome Wizard.
func welcomeMarker() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, WelcomeDirName(), WelcomeMarkerName)
}

// RemoveOwnWelcome deletes this account's own Welcome Wizard marker (and its
// folder, if that's then empty), so the wizard shows again after a purge.
func RemoveOwnWelcome() {
	dir, err := os.UserConfigDir()
	if err == nil {
		RemoveWelcomeIn(dir)
	}
}

// RemoveWelcomeIn deletes the marker in configDir, a config folder of the
// account running this (never someone else's).
func RemoveWelcomeIn(configDir string) {
	dir := filepath.Join(configDir, WelcomeDirName())
	os.Remove(filepath.Join(dir, WelcomeMarkerName))
	os.Remove(dir) // only if it's now empty
}

// ---- saving into the service's files ----

// PayloadArg reads the JSON that the desktop app hands its admin commands,
// never as plain text on a command line (other users and EDR can read those).
// "-" reads base64 from standard input (the Linux app). "@<name>" reads a
// file in the admin-only pending folder (the Windows app; system/payload_windows.go).
// Anything else is base64 on the command line, which the apps use only for
// payloads without secrets (and `set` uses in-process).
func PayloadArg(arg string) ([]byte, error) {
	if strings.HasPrefix(arg, "@") {
		return system.ReadPending(arg[1:])
	}
	if arg == "-" {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 16<<20))
		if err != nil {
			return nil, err
		}
		arg = strings.TrimSpace(string(b))
	}
	return base64.RawURLEncoding.DecodeString(arg)
}

// CmdSaveRecord is `save-baseline B64` or `keep-baseline B64` (an
// analyser.Keep, #152), which the desktop app runs through
// the admin prompt. The JSON comes as payloadArg
// reads it. Exit codes as apply-config.
func CmdSaveRecord(cfgPath, what string, opts []string) int {
	if len(opts) != 1 {
		return ApplyInvalid
	}
	b, err := PayloadArg(opts[0])
	if err != nil {
		return ApplyInvalid
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if cfg == nil {
		fmt.Fprintln(os.Stderr, about.Name+":", err)
		return ApplyInvalid
	}
	switch what {
	case "save-baseline":
		var bl analyser.Baseline
		if json.Unmarshal(b, &bl) != nil || len(bl.Probes) == 0 {
			return ApplyInvalid
		}
		os.MkdirAll(cfg.LogDir, 0o750)
		if err := analyser.SaveBaseline(cfg.LogDir, &bl); err != nil {
			fmt.Fprintln(os.Stderr, about.Name+":", err)
			return ApplyWriteFailed
		}
	case "keep-baseline":
		var k analyser.Keep
		if json.Unmarshal(b, &k) != nil {
			return ApplyInvalid
		}
		if err := analyser.KeepBaseline(cfg.LogDir, k); err != nil {
			fmt.Fprintln(os.Stderr, about.Name+":", err)
			if errors.Is(err, analyser.ErrBadKeep) {
				return ApplyInvalid
			}
			return ApplyWriteFailed
		}
	default:
		return ApplyInvalid
	}
	return ApplyOK
}

// SaveRecordNative answers the page's native "save-baseline" and "keep-baseline": directly in
// user mode, otherwise through asAdmin (one
// prompt). viewer is true when the app is only showing a system service.
func SaveRecordNative(what string, in map[string]any, cfgPath string, direct, viewer bool, asAdmin func(args ...string) (int, error)) map[string]any {
	out := map[string]any{}
	raw, _ := json.Marshal(in["data"])
	if string(raw) == "null" {
		out["error"] = "nothing to save"
		return out
	}
	if direct && !viewer {
		if code := CmdSaveRecord(cfgPath, what, []string{base64.RawURLEncoding.EncodeToString(raw)}); code != ApplyOK {
			out["error"] = fmt.Sprintf("Saving failed (code %d).", code)
		} else {
			out["ok"] = true
		}
		return out
	}
	code, err := asAdmin(what, base64.RawURLEncoding.EncodeToString(raw))
	switch {
	case errors.Is(err, ErrCancelled):
		out["cancelled"] = true
	case err != nil:
		out["error"] = err.Error()
	case code == ApplyOK:
		out["ok"] = true
	default:
		out["error"] = fmt.Sprintf("Saving failed (code %d).", code)
	}
	return out
}

// NoteUpdateCheck is update.Reporter in the desktop app: an update check's
// result goes to the system log (#48), through this app's own monitor in user
// mode, or else asking the service. It's best-effort: a check that can't be
// logged still answers.
//
// The service alerts for a security update itself, from its own check; the
// app only does when it runs the monitor.
func (a *App) NoteUpdateCheck(asked bool, info *update.ReleaseInfo, err error) {
	u := engine.UpdateCheckResult(asked, "", info, err)
	if mon := a.monitor(); mon != nil {
		mon.UpdateChecked(time.Now(), u)
		if err == nil {
			mon.SecurityUpdate(time.Now(), info)
		}
		return
	}
	if a.RequestsDir != "" {
		engine.ReportUpdateCheck(a.RequestsDir, u)
	}
}

// NoteUpdateStep is update.StepReporter in the desktop app: a step of its
// Install update goes to the system log, like NoteUpdateCheck. It's
// best-effort: an update that can't be logged still runs.
func (a *App) NoteUpdateStep(step, to, reason string) {
	u := engine.UpdateStep{Step: step, From: engine.UpdateFromApp, To: to, Reason: reason}
	if mon := a.monitor(); mon != nil {
		mon.UpdateStepped(time.Now(), u)
		return
	}
	if a.RequestsDir != "" {
		engine.ReportUpdateStep(a.RequestsDir, u)
	}
}
