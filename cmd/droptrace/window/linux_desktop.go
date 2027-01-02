// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package window

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/backend"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The Linux desktop app's logic, kept apart from the GTK code in gui_linux.go
// so it builds and is tested without GTK. It answers the dashboard page in
// the same way the Windows app does (bridge.js speaks to both), and does what
// needs an administrator through pkexec: the desktop's own password prompt,
// governed by the polkit policy cmd/droptrace/desktop/io.github.paultizzone.droptrace.policy.
//
// Like the Windows app it never runs the monitor itself: the droptrace service
// does that, and the app reads the log folder and the service's status file.

// desktopUI is what the GTK side provides. Each call blocks until the person
// has answered, and is safe to make from any goroutine.
type desktopUI interface {
	PickFolder(title string) (string, bool)
	SaveFile(suggested string) (string, bool)
}

type linuxDesktop struct {
	cfgPath string
	app     *web.App
	ui      desktopUI
	watch   trayWatch
	update  atomic.Pointer[update.ReleaseInfo] // set by the update check's goroutine, read by the GTK thread

	// User mode (see platform/usermode.go): the app runs the monitor itself, or
	// only shows a system service it can see (viewer).
	inAppMu sync.Mutex
	inApp   *backend.Runner
	viewer  bool
}

// ---- user mode: the monitor inside the app ----

// startInApp starts the monitor in this process, writing the default config
// files first if there are none.
func (d *linuxDesktop) startInApp() error {
	d.inAppMu.Lock()
	defer d.inAppMu.Unlock()
	if d.inApp != nil {
		return nil
	}
	path := d.monitorPath()
	if err := config.SaveConfigSet(path, nil, true); err != nil {
		return err
	}
	cfg, _, err := config.LoadConfig(path)
	if err != nil {
		return err
	}
	config.ApplyTimezone(cfg)
	r, err := backend.StartMonitor(cfg)
	if err != nil {
		return err
	}
	d.inApp = r
	d.app.SetMonitor(r.Mon)
	return nil
}

func (d *linuxDesktop) stopInApp() {
	d.inAppMu.Lock()
	defer d.inAppMu.Unlock()
	if d.inApp != nil {
		d.app.SetMonitor(nil)
		d.inApp.Stop()
		d.inApp = nil
	}
}

// startUserMode starts the desktop app in user mode: if a system service is
// running and its live status can be seen, the app just shows it (it can
// read but not change it); otherwise it runs the monitor itself. The first
// time, it also asks to start with the desktop.
func (d *linuxDesktop) startUserMode() error {
	sysLogs := filepath.Join(config.SystemLogDir(), config.ReadProfileName(config.SystemConfigRoot()))
	if s, fresh := engine.ReadStatus(sysLogs); s != nil && fresh {
		os.Setenv(platform.EnvPrefix+"LOG_DIR", sysLogs)
		d.viewer = true
		d.app.Mu.Lock()
		d.app.Fixed = true // the system's profiles aren't this app's to switch
		d.app.Mu.Unlock()
		d.app.SetMonitor(nil) // re-read the settings with the system's logs
		return nil
	}
	requestAutostart()
	return d.startInApp()
}

// requestAutostart asks the desktop (through the Flatpak Background portal)
// to start the app, in the tray, when the person logs in. It's asked once;
// the answer is the person's to give, and a refusal is final until they
// change it in their desktop's settings.
func requestAutostart() {
	if os.Getenv("FLATPAK_ID") == "" {
		return
	}
	marker := filepath.Join(platform.UserConfigDir(), ".autostart-asked")
	if human.FileExists(marker) {
		return
	}
	if _, err := exec.LookPath("gdbus"); err != nil {
		return
	}
	os.MkdirAll(platform.UserConfigDir(), 0o755)
	os.WriteFile(marker, []byte("asked\n"), 0o644)
	go exec.Command("gdbus", "call", "--session",
		"--dest", "org.freedesktop.portal.Desktop",
		"--object-path", "/org/freedesktop/portal/desktop",
		"--method", "org.freedesktop.portal.Background.RequestBackground", "",
		"{'reason': <'Keep logging internet dropouts after you log in'>, 'autostart': <true>, 'commandline': <['droptrace-gui', '--background']>, 'dbus-activatable': <false>}").Run()
}

// inAppControl starts, stops or restarts the in-app monitor.
func (d *linuxDesktop) inAppControl(action string) error {
	if d.viewer {
		return errors.New("this app is showing the system service; control it with: sudo droptrace " + action)
	}
	if action != "start" {
		d.stopInApp()
	}
	if action == "stop" {
		return nil
	}
	return d.startInApp()
}

// serviceState is what the tray and page say about the monitor.
func (d *linuxDesktop) serviceState() string {
	if !platform.UserMode() || d.viewer {
		return platform.ServiceStateText()
	}
	d.inAppMu.Lock()
	defer d.inAppMu.Unlock()
	if d.inApp != nil {
		return "running"
	}
	return "stopped"
}

// monitorPath is the config the monitor runs with in user mode: the active
// profile's, unless --config chose one.
func (d *linuxDesktop) monitorPath() string {
	if config.ProfileOf(d.cfgPath) == "" {
		return d.cfgPath
	}
	return config.DefaultConfigPath()
}

func newLinuxDesktop(cfgPath string, ui desktopUI) *linuxDesktop {
	d := &linuxDesktop{cfgPath: cfgPath, ui: ui}
	d.app = web.NewApp(cfgPath)
	update.Reporter = d.app.NoteUpdateCheck
	update.StepReporter = d.app.NoteUpdateStep
	d.app.Fixed = config.ProfileOf(cfgPath) == "" // --config: no profiles; otherwise the window follows them
	d.app.Native = d.nativeHandler()
	d.app.UpdateReady = func() bool { return d.update.Load() != nil && canInstallUpdates() }
	return d
}

// bridge answers one message from the page (the same JSON as on Windows) and
// returns the reply. It's called on a worker goroutine.
func (d *linuxDesktop) bridge(msg string) string {
	var req struct {
		ID     int64  `json:"id"`
		Op     string `json:"op"`
		Method string `json:"method"`
		Path   string `json:"path"`
		Body   string `json:"body"`
	}
	if json.Unmarshal([]byte(msg), &req) != nil {
		return ""
	}
	reply := map[string]any{"id": req.ID}
	switch req.Op {
	case "req":
		if !strings.HasPrefix(req.Path, "/") {
			reply["status"], reply["body"] = 400, "bad path"
			break
		}
		method := req.Method
		if method == "" {
			method = "GET"
		}
		status, _, body := web.ServeInProcess(d.app.Routes(), method, req.Path, []byte(req.Body))
		reply["status"], reply["body"] = status, string(body)
	case "save", "save-image":
		var file string
		var err error
		if req.Op == "save" {
			file, err = d.saveExport(req.Path)
		} else if name, png, e := web.GraphImage([]byte(req.Body)); e != nil {
			err = e
		} else {
			file, err = d.saveAs(name, png)
		}
		switch {
		case errors.Is(err, web.ErrCancelled):
			reply["cancelled"] = true
		case err != nil:
			reply["error"] = err.Error()
		default:
			reply["ok"], reply["file"] = true, file
		}
	}
	b, _ := json.Marshal(reply)
	return string(b)
}

// saveExport makes an export and asks where to save it.
func (d *linuxDesktop) saveExport(path string) (string, error) {
	if !strings.HasPrefix(path, "/export/") {
		return "", errors.New("not an export")
	}
	status, hdr, body := web.ServeInProcess(d.app.Routes(), "GET", path, nil)
	if status != 200 {
		return "", fmt.Errorf("%s", strings.TrimSpace(string(body)))
	}
	name := "droptrace-export"
	if _, params, err := mime.ParseMediaType(hdr.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		name = params["filename"]
	}
	return d.saveAs(name, body)
}

// saveAs asks where to save a file and writes it there.
func (d *linuxDesktop) saveAs(name string, body []byte) (string, error) {
	file, ok := d.ui.SaveFile(name)
	if !ok {
		return "", web.ErrCancelled
	}
	if err := os.WriteFile(file, body, 0o644); err != nil {
		return "", err
	}
	return file, nil
}

// asAdmin runs this program again as root through pkexec, with the given
// command (apply-config, service-control or cleanup). It returns the
// command's exit code, ErrCancelled when the password prompt was closed or
// refused, or another error when no prompt could be shown.
func (d *linuxDesktop) asAdmin(args ...string) (int, error) {
	code, _, err := d.asAdminOut(args...)
	return code, err
}

// asAdminOut is asAdmin that also gives what the command printed (the last
// 64 KB), for saying why it failed.
func (d *linuxDesktop) asAdminOut(args ...string) (int, string, error) {
	pkexec := PkexecPath()
	if pkexec == "" {
		return -1, "", errors.New("no password prompt can be shown: pkexec isn't installed (it comes with polkit)" + sudoInstead(args))
	}
	self, err := os.Executable()
	if err != nil {
		return -1, "", err
	}
	self, _ = filepath.EvalSymlinks(self)
	// pkexec starts with a clean environment, so the config is passed explicitly.
	// Settings go through standard input, not the command line, which any
	// user on the machine can read.
	var input string
	if len(args) == 2 && (args[0] == "apply-config" || args[0] == "save-baseline" || args[0] == "keep-baseline" || args[0] == "save-diagnostics") {
		input, args = args[1], []string{args[0], "-"} // #nosec G602 -- len(args) == 2 is checked on the line above
	}
	full := append([]string{self, "--config", d.app.Path()}, args...)
	cmd := exec.Command(pkexec, full...) // #nosec G204 G702 -- pkexec by full path, this program by its own path, a fixed allowlisted command; no shell
	cmd.Stdin = strings.NewReader(input)
	var out tailBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String(), nil
	case errors.As(err, &ee):
		return ee.ExitCode(), out.String(), pkexecError(ee.ExitCode(), out.String(), args)
	}
	return -1, out.String(), err
}

// pkexecError tells how pkexec ended without running the command (#195), or
// nil when it ran it. 126 is a dismissed prompt. 127 is everything else, so
// its message says which: "Not authorized" is a wrong password or an account
// that isn't allowed, and also Cancel in KDE's prompt; the rest never got to
// a prompt. pkexec doesn't translate these messages.
func pkexecError(code int, out string, args []string) error {
	switch {
	case code == 126, code == 127 && strings.Contains(out, "Not authorized"):
		return web.ErrCancelled
	case code != 127:
		return nil
	case strings.Contains(out, "No authentication agent found"), strings.Contains(out, "textual authentication agent"):
		return errors.New("no password prompt could be shown: this desktop session has no polkit agent running" + sudoInstead(args))
	}
	why := "it gave no reason"
	if l := LastLines(strings.TrimSpace(out), 1); l != "" {
		why = l
	}
	return fmt.Errorf("pkexec couldn't ask for an administrator's password (%s)%s", why, sudoInstead(args))
}

// sudoInstead ends a message with the command that does in a terminal what
// args would have done through pkexec, if there is one. It never holds the
// values being saved.
func sudoInstead(args []string) string {
	what := args[0]
	switch what {
	case "apply-config":
		what = "set KEY=value"
	case "service-control":
		what = args[1]
	case "save-baseline":
		what = "setup"
	case "keep-baseline": // only the app and the web page can
		return ""
	case "save-diagnostics":
		what = "diagnostics add, edit or delete"
	case "profile", "test-alert":
		what = strings.Join(args, " ")
	}
	return ". In a terminal: sudo " + about.Name + " " + what
}

// tailBuffer keeps the last 64 KB written to it.
type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 64<<10 {
		t.b = t.b[len(t.b)-64<<10:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b) }

// installUpdateUI is the desktop app's Install update (gui_linux.go): it
// asks, runs `droptrace update --yes` through pkexec and opens the new
// version. Without it (no GTK), or where the app can't install, the
// release page opens instead.
var installUpdateUI func()

// reportUpdateStep puts a step of Install update in the system log
// (update.StepReporter, which this app sets).
func reportUpdateStep(step, to, reason string) { update.ReportStep(step, to, reason) }

// canInstallUpdates says whether this desktop app installs updates itself:
// the system install, with pkexec. The Flatpak (user mode) is updated by
// Flatpak, and an install a package manager made by that.
func canInstallUpdates() bool {
	return installUpdateUI != nil && update.InstalledByOther() == "" && !platform.UserMode() && PkexecPath() != ""
}

// LastLines is the end of a command's output, for a message.
func LastLines(out string, n int) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// openPath opens a folder, file or web address with the desktop's usual app.
func openPath(p string) error {
	return exec.Command("xdg-open", p).Start() // #nosec G204 -- an argument vector, no shell; only the app's own page asks
}

// notifyDesktop shows a desktop notification, when notify-send is installed.
func notifyDesktop(title, body string) {
	if _, err := exec.LookPath("notify-send"); err == nil {
		exec.Command("notify-send", "--app-name=DropTrace", title, body).Start() // #nosec G204 -- an argument vector, no shell
	}
}

// backgroundUpdateCheck asks GitHub for the latest release when UPDATE_CHECK
// is on, and mentions a new version once; the tray menu then links to it.
func (d *linuxDesktop) backgroundUpdateCheck() {
	cfg, _ := d.app.Config()
	if !cfg.UpdateCheck {
		return
	}
	info, err := update.Check(false)
	if err != nil || !update.NewerVersion(info.Version, about.Version) {
		return
	}
	if d.update.Swap(info) == nil {
		what := "to install it"
		if !canInstallUpdates() {
			what = "for the release page"
		}
		s, cfg := d.app.TrayStatus()
		if title, show := updatePopup(info, s, cfg); show {
			notifyDesktop(title, "Choose the update in the tray menu "+what+".")
		}
	}
}

// checkUpdateNow is "Check for updates now" (tray menu and Settings): it
// asks whatever UPDATE_CHECK says, and a newer version goes in the tray menu.
func (d *linuxDesktop) checkUpdateNow() update.UpdateAnswer {
	a := update.CheckUpdateNow()
	if a.Newer {
		d.update.Store(a.Info)
	}
	return a
}

// nativeHandler is POST /app/native/<what>: the same requests the Windows
// app answers, so the page and the Settings page work unchanged.
func (d *linuxDesktop) nativeHandler() http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		what := strings.TrimPrefix(r.URL.Path, "/app/native/")
		var in map[string]any
		json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
		str := func(k string) string { s, _ := in[k].(string); return s }
		out := map[string]any{}
		fail := func(err error) {
			if errors.Is(err, web.ErrCancelled) {
				out["cancelled"] = true
			} else if err != nil {
				out["error"] = err.Error()
			}
		}
		updateCheckSaved := false
		switch what {
		case "save-settings":
			values := map[string]string{}
			if m, ok := in["values"].(map[string]any); ok {
				for k, v := range m {
					if s, ok := v.(string); ok {
						values[k] = s
					}
				}
			}
			changes, check := config.PendingSettings(d.app.Path(), values)
			_, updateCheckSaved = changes["UPDATE_CHECK"]
			if len(changes) == 0 {
				out["ok"], out["nothing"] = true, true
				break
			}
			if _, err := config.BuildConfig(check, false); err != nil {
				out["errors"] = config.ErrorsByKey(err)
				break
			}
			if platform.UserMode() { // the person's own files: no administrator needed
				if d.viewer {
					out["error"] = "This app is showing the system service, whose settings need an administrator: sudo droptrace set KEY=value"
					break
				}
				if err := config.ApplySettingsNoted(d.app.Path(), changes, config.ChangeSettings); err != nil {
					out["error"] = err.Error()
					break
				}
				if !config.IsActiveConfig(d.app.Path()) { // another profile's: used when it's switched to
					out["ok"], out["changed"] = true, len(changes)
					break
				}
				if err := d.inAppControl("restart"); err != nil {
					out["ok"], out["warning"] = true, "Saved, but the monitor didn't restart: "+err.Error()
				} else {
					out["ok"] = true
				}
				out["changed"] = len(changes)
				break
			}
			b, _ := json.Marshal(changes)
			code, err := d.asAdmin("apply-config", base64.RawURLEncoding.EncodeToString(b))
			if err != nil {
				fail(err)
				break
			}
			switch code {
			case web.ApplyOK:
				out["ok"] = true
			case web.ApplyNoRestart:
				out["ok"], out["warning"] = true, "Saved, but the service didn't restart. See: journalctl -u droptrace"
			case web.ApplyInvalid:
				out["error"] = "The settings were refused as invalid. Nothing was changed."
			default:
				out["error"] = fmt.Sprintf("Saving failed (code %d).", code)
			}
			out["changed"] = len(changes)
		case "save-baseline", "keep-baseline":
			out = web.SaveRecordNative(what, in, d.app.Path(), platform.UserMode(), d.viewer, d.asAdmin)
		case "save-diagnostics": // the requests folder refused it (LOGS_READABLE_BY=admins, #100)
			out = web.SaveDiagnosticsNative(in, d.asAdmin)
		case "profile":
			if platform.UserMode() && d.viewer {
				out["error"] = "This app is showing the system service, whose profiles need an administrator: sudo droptrace profile ..."
				break
			}
			out = web.ProfileNative(d.app, in, platform.UserMode(), d.asAdmin, func() error { return d.inAppControl("restart") })
		case "import-pick": // Import…: pick a Viewer export for a new profile (#32)
			if platform.UserMode() && d.viewer {
				out["error"] = "This app is showing the system service, whose profiles need an administrator: sudo droptrace import FILE"
				break
			}
			if !ViewerCanPick() {
				out["error"] = "There's no Open box here (it needs kdialog or zenity): run droptrace import FILE in a terminal instead (with sudo on a system install)."
				break
			}
			if f, ok := PickImportFile(); ok {
				out = d.app.ImportPick(f)
			} else {
				out["cancelled"] = true
			}
		case "logs-access":
			// This account into droptrace-logs, with an administrator's
			// password (#77); it reads the logs once the person logs in again.
			code, text, err := d.asAdminOut("logs-access")
			fail(err)
			if err == nil && code != 0 {
				out["error"] = strings.TrimPrefix(LastLines(text, 2), about.Name+": ")
			}
			out["ok"] = err == nil && code == 0
		case "service":
			action := str("action")
			if action != "start" && action != "stop" && action != "restart" {
				out["error"] = "unknown action"
				break
			}
			if platform.UserMode() {
				err := d.inAppControl(action)
				fail(err)
				out["ok"], out["service"] = err == nil, d.serviceState()
				break
			}
			code, err := d.asAdmin("service-control", action)
			fail(err)
			if err == nil && code != 0 {
				out["error"] = "The service didn't " + action + ". See: journalctl -u droptrace"
			}
			out["ok"] = err == nil && code == 0
			out["service"] = platform.ServiceStateText()
		case "cleanup":
			if platform.UserMode() && !d.viewer {
				cfg, store := d.app.Config()
				engine.RunCleanupPass(cfg, store, time.Now())
				out["ok"] = true
				break
			}
			code, err := d.asAdmin("cleanup")
			fail(err)
			out["ok"] = err == nil && code == 0
		case "pick-folder":
			if p, ok := d.ui.PickFolder("Choose the folder for the logs"); ok {
				out["path"] = p
			} else {
				out["cancelled"] = true
			}
		case "open-folder":
			p := str("path")
			cfg, _ := d.app.Config()
			if p == "" {
				p = cfg.LogDir
			}
			if !web.OpenableFolder(p, cfg) {
				out["error"] = "Only DropTrace's own folders can be opened from here."
			} else if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				fail(openPath(p))
				out["ok"] = true
			} else {
				out["error"] = "That folder doesn't exist yet."
			}
		case "open-config":
			if _, err := os.Stat(d.app.Path()); err != nil {
				out["error"] = "There's no config file yet: the defaults are in use."
				break
			}
			fail(openPath(d.app.Path()))
			out["ok"] = true
		case "open-url":
			u := str("url")
			if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
				fail(openPath(u))
				out["ok"] = true
			}
		case "check-update":
			a := d.checkUpdateNow()
			out["ok"], out["text"] = !a.Failed, a.Text
			if a.Newer && a.Info.URL != "" {
				out["url"] = a.Info.URL
			}
			if a.Newer && canInstallUpdates() {
				out["install"] = true
			}
		case "test-ping":
			ip := net.ParseIP(strings.Trim(str("ip"), "[] "))
			if ip == nil {
				out["error"] = "not an IP address"
				break
			}
			// Raw sockets need root, which the desktop app doesn't have, so
			// this uses the system's ping instead.
			ms, err := systemPing(ip)
			if err != nil {
				out["error"] = err.Error()
			} else {
				out["ok"], out["ms"] = true, ms
			}
		case "test-dns":
			server, name := str("server"), str("name")
			if name == "" {
				name = "google.com"
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			start := time.Now()
			_, err := engine.ResolverFor(server, "").LookupIP(ctx, "ip4", name)
			cancel()
			if err != nil {
				out["error"] = engine.ShortErr(err)
			} else {
				out["ok"], out["ms"] = true, human.Round1(float64(time.Since(start).Microseconds())/1000)
			}
		case "test-tcp":
			res := engine.RunTCPChecks([]string{str("hostport")}, "")
			if res[0].OK {
				out["ok"], out["ms"] = true, res[0].Ms
			} else {
				out["error"] = res[0].Err
			}
		case "test-tls":
			if ms, why := engine.TestTLS(str("hostport")); why == "" {
				out["ok"], out["ms"] = true, ms
			} else {
				out["error"] = why
			}
		case "test-alert":
			n, vals := web.TestAlertArgs(in)
			if vals == nil { // the saved one, which only an administrator can read
				if platform.UserMode() {
					cfg, _, _ := config.LoadConfig(d.app.Path())
					if cfg == nil {
						out["error"] = "the settings can't be read"
					} else if err := analyser.TestChannel(n, cfg.Raw); err != nil {
						out["error"] = err.Error()
					} else {
						out["ok"] = true
					}
					break
				}
				code, err := d.asAdmin("test-alert", strconv.Itoa(n))
				switch {
				case errors.Is(err, web.ErrCancelled):
					out["cancelled"] = true
				case err != nil:
					out["error"] = err.Error()
				case code != 0:
					out["error"] = fmt.Sprintf("it didn't send. To see why, run in a terminal: sudo %s test-alert %d", about.Name, n)
				default:
					out["ok"] = true
				}
				break
			}
			if err := analyser.TestChannel(n, vals); err != nil {
				out["error"] = err.Error()
			} else {
				out["ok"] = true
			}
		case "test-publicip":
			ip, err := engine.FetchPublicIP([]string{str("url")}, "")
			if err != nil {
				out["error"] = engine.ShortErr(err)
			} else {
				out["ok"], out["ip"] = true, ip
			}
		case "update-check":
			info, err := update.Check(true)
			if err != nil {
				out["error"] = err.Error()
				break
			}
			out["current"], out["latest"], out["url"] = about.Version, info.Version, info.URL
			out["available"] = update.NewerVersion(info.Version, about.Version)
			if out["available"] == true {
				d.update.Store(info)
			}
		case "update-install", "install-update":
			if canInstallUpdates() {
				go installUpdateUI()
				out["ok"] = true
				break
			}
			// The Flatpak, or no pkexec: the release page, with the instructions.
			u := "https://github.com/PaulTizzone/droptrace/releases/latest"
			if up := d.update.Load(); up != nil && up.URL != "" {
				u = up.URL
			}
			fail(openPath(u))
			out["ok"] = true
		default:
			http.NotFound(rw, r)
			return
		}
		if updateCheckSaved && out["ok"] == true {
			go d.backgroundUpdateCheck() // turned on: check now, not tomorrow (#11)
		}
		web.WriteJSON(rw, out)
	})
}

// systemPing pings once with the system's ping (which is allowed to send
// pings without root) and returns the time in ms.
func systemPing(ip net.IP) (float64, error) {
	args := []string{"-c", "1", "-W", "2", ip.String()}
	if ip.To4() == nil {
		args = append([]string{"-6"}, args...)
	}
	out, err := exec.Command("ping", args...).CombinedOutput() // #nosec G204 -- the address is a parsed net.IP
	if err != nil {
		return 0, errors.New("no reply")
	}
	if i := strings.Index(string(out), "time="); i >= 0 {
		var ms float64
		if _, err := fmt.Sscanf(string(out[i+5:]), "%g", &ms); err == nil {
			return human.Round1(ms), nil
		}
	}
	return 0, errors.New("no reply")
}

// trayIconFiles writes the tray icons as PNGs (the tray takes file paths)
// and returns their paths by state.
func trayIconFiles() (map[IconState]string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, fmt.Sprintf("droptrace-icons-%d", os.Getuid()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	out := map[IconState]string{}
	for st, name := range map[IconState]string{IconApp: "app", IconUp: "up", IconDegraded: "degraded", IconDown: "down", IconStopped: "stopped"} {
		p := filepath.Join(dir, "droptrace-"+name+".png")
		if err := os.WriteFile(p, IconPNG(st, 64), 0o644); err != nil {
			return nil, err
		}
		out[st] = p
	}
	return out, nil
}

// PkexecPath is polkit's pkexec from the system's own folders (never looked
// up on PATH, which the user's environment controls), or "".
func PkexecPath() string {
	for _, p := range []string{"/usr/bin/pkexec", "/bin/pkexec", "/usr/local/bin/pkexec"} {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}
