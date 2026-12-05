package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The things the desktop app runs itself, for its window: Re-measure, the
// speed test and the Welcome Wizard's "shown already" marker. They run inside
// the app as the person using it (no admin needed to measure); saving the
// result into the service's files goes through the admin prompt (UAC or
// pkexec) on a system install, or straight to the files in user mode.
//
//	GET  /app/wizard          {show}         POST /app/wizard {done:true}
//	GET  /app/remeasure       job state      POST /app/remeasure  starts one
//	GET  /app/speedtest       job state      POST /app/speedtest {mode}
//	GET  /api/speedtests      saved results, newest last (every edition)

// Exit codes from apply-config and the save commands, which the desktop
// apps turn into messages.
const (
	applyOK          = 0
	applyInvalid     = 2
	applyWriteFailed = 3
	applyNoRestart   = 4
)

// errCancelled is an admin prompt that was dismissed.
var errCancelled = errors.New("cancelled")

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

// Stand-ins for the preview build, which has no network to measure.
var (
	measureRunner = measureBaseline
	speedRunner   = runSpeedTest
)

func (a *app) jobRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/app/wizard", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			os.MkdirAll(filepath.Dir(welcomeMarker()), 0o755)
			err := os.WriteFile(welcomeMarker(), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
			writeJSON(rw, map[string]any{"ok": err == nil})
			return
		}
		_, err := os.Stat(welcomeMarker())
		writeJSON(rw, map[string]any{"show": os.IsNotExist(err), "user_mode": userMode(), "preview": previewService != ""})
	})
	mux.HandleFunc("/app/remeasure", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if r.URL.Query().Get("stop") != "" {
				a.measureJob.stop()
			} else {
				a.measureJob.begin(a.runMeasure)
			}
		}
		writeJSON(rw, a.measureJob.snapshot())
	})
	mux.HandleFunc("/app/speedtest", func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			var in struct {
				Mode string `json:"mode"`
				Stop bool   `json:"stop"`
			}
			json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
			if in.Stop {
				a.speedJob.stop()
			} else {
				quick := in.Mode == "quick"
				a.speedJob.begin(func(ctx context.Context, j *job) (any, error) {
					cfg, _ := a.config()
					return speedRunner(ctx, quick, cfg.Interface, func(p SpeedProgress) {
						j.set(func(j *job) { j.Phase, j.Mbps, j.Frac = p.Phase, p.Mbps, p.Frac })
					})
				})
			}
		}
		writeJSON(rw, a.speedJob.snapshot())
	})
}

func (a *app) runMeasure(ctx context.Context, j *job) (any, error) {
	cfg, _ := a.config()
	old, _ := loadBaseline(cfg.LogDir)
	j.set(func(j *job) { j.Old, j.Secs = old, int64(baselineFor(cfg).Seconds()) })
	bl, err := measureRunner(ctx, cfg, old, func(frac float64, note string) {
		j.set(func(j *job) { j.Frac, j.Note = frac, note })
	})
	if errors.Is(err, errCantPing) {
		return nil, errors.New("this computer doesn't let a normal user ping, so the app can't measure. Run in a terminal: sudo droptrace setup")
	}
	return bl, err
}

// welcomeMarker is the file that says this person has seen the Welcome Wizard.
func welcomeMarker() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	name := "droptrace"
	if runtime.GOOS == "windows" {
		name = "DropTrace"
	}
	return filepath.Join(dir, name, ".welcomed")
}

// ---- saved speed tests ----

const speedFile = "speedtests.json"

// speedFileData is speedtests.json. ALPHA-v0.1.0 wrote the list on its own
// (format 0); it's read either way.
type speedFileData struct {
	Format int            `json:"format"`
	Tests  []*SpeedResult `json:"tests"`
}

// loadSpeedTests reads the saved results (the latest 200), oldest first.
func loadSpeedTests(logDir string) []*SpeedResult {
	b, err := os.ReadFile(filepath.Join(logDir, speedFile))
	if err != nil {
		return nil
	}
	if t := bytes.TrimSpace(b); len(t) > 0 && t[0] == '[' {
		var out []*SpeedResult
		json.Unmarshal(b, &out)
		return out
	}
	var d speedFileData
	json.Unmarshal(b, &d)
	return d.Tests
}

func appendSpeedTest(logDir string, r *SpeedResult) error {
	p := filepath.Join(logDir, speedFile)
	if b, err := os.ReadFile(p); err == nil {
		var d speedFileData
		if json.Unmarshal(b, &d) == nil {
			if err := stateTooNew(p, d.Format); err != nil {
				return err
			}
		}
	}
	list := append(loadSpeedTests(logDir), r)
	if len(list) > 200 {
		list = list[len(list)-200:]
	}
	b, _ := json.MarshalIndent(speedFileData{Format: stateFormat, Tests: list}, "", " ")
	if err := os.WriteFile(p+".new", b, 0o640); err != nil {
		return err
	}
	return replaceFile(p+".new", p)
}

// ---- saving into the service's files ----

// payloadArg reads the JSON that the desktop app hands its admin commands,
// never as plain text on a command line (other users and EDR can read those).
// "-" reads base64 from standard input (the Linux app). "@<name>" reads a
// file in the admin-only pending folder (the Windows app; payload_windows.go).
// Anything else is base64 on the command line, which the apps use only for
// payloads without secrets (and `set` uses in-process).
func payloadArg(arg string) ([]byte, error) {
	if strings.HasPrefix(arg, "@") {
		return readPending(arg[1:])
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

// cmdSaveRecord is `save-baseline B64` and `save-speedtest B64`, which the
// desktop app runs through the admin prompt. The JSON comes as payloadArg
// reads it. Exit codes as apply-config.
func cmdSaveRecord(cfgPath, what string, opts []string) int {
	if len(opts) != 1 {
		return applyInvalid
	}
	b, err := payloadArg(opts[0])
	if err != nil {
		return applyInvalid
	}
	cfg, _, err := LoadConfig(cfgPath)
	if cfg == nil {
		fmt.Fprintln(os.Stderr, progName+":", err)
		return applyInvalid
	}
	switch what {
	case "save-baseline":
		var bl Baseline
		if json.Unmarshal(b, &bl) != nil || len(bl.Probes) == 0 {
			return applyInvalid
		}
		os.MkdirAll(cfg.LogDir, 0o750)
		if err := saveBaseline(cfg.LogDir, &bl); err != nil {
			fmt.Fprintln(os.Stderr, progName+":", err)
			return applyWriteFailed
		}
	case "save-speedtest":
		var r SpeedResult
		if json.Unmarshal(b, &r) != nil || r.At == 0 {
			return applyInvalid
		}
		if err := saveSpeedTest(cfg.LogDir, &r); err != nil {
			fmt.Fprintln(os.Stderr, progName+":", err)
			return applyWriteFailed
		}
	default:
		return applyInvalid
	}
	return applyOK
}

// saveRecordNative answers the page's native "save-baseline" and
// "save-speedtest": directly in user mode, otherwise through asAdmin (one
// prompt). viewer is true when the app is only showing a system service.
func saveRecordNative(what string, in map[string]any, cfgPath string, direct, viewer bool, asAdmin func(args ...string) (int, error)) map[string]any {
	out := map[string]any{}
	raw, _ := json.Marshal(in["data"])
	if string(raw) == "null" {
		out["error"] = "nothing to save"
		return out
	}
	if direct && !viewer {
		if code := cmdSaveRecord(cfgPath, what, []string{base64.RawURLEncoding.EncodeToString(raw)}); code != applyOK {
			out["error"] = fmt.Sprintf("Saving failed (code %d).", code)
		} else {
			out["ok"] = true
		}
		return out
	}
	code, err := asAdmin(what, base64.RawURLEncoding.EncodeToString(raw))
	switch {
	case errors.Is(err, errCancelled):
		out["cancelled"] = true
	case err != nil:
		out["error"] = err.Error()
	case code == applyOK:
		out["ok"] = true
	default:
		out["error"] = fmt.Sprintf("Saving failed (code %d).", code)
	}
	return out
}
