//go:build linux

package main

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
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
	app     *app
	ui      desktopUI
	watch   trayWatch
	update  atomic.Pointer[releaseInfo] // set by the update check's goroutine, read by the GTK thread

	// User mode (see usermode.go): the app runs the monitor itself, or
	// only shows a system service it can see (viewer).
	inAppMu sync.Mutex
	inApp   *runner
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
	if err := saveConfigSet(path, nil, true); err != nil {
		return err
	}
	cfg, _, err := LoadConfig(path)
	if err != nil {
		return err
	}
	applyTimezone(cfg)
	r, err := startMonitor(cfg)
	if err != nil {
		return err
	}
	d.inApp = r
	d.app.setMonitor(r.mon)
	return nil
}

func (d *linuxDesktop) stopInApp() {
	d.inAppMu.Lock()
	defer d.inAppMu.Unlock()
	if d.inApp != nil {
		d.app.setMonitor(nil)
		d.inApp.stop()
		d.inApp = nil
	}
}

// startUserMode starts the desktop app in user mode: if a system service is
// running and its live status can be seen, the app just shows it (it can
// read but not change it); otherwise it runs the monitor itself. The first
// time, it also asks to start with the desktop.
func (d *linuxDesktop) startUserMode() error {
	sysLogs := filepath.Join(systemLogDir(), readProfileName(systemConfigRoot()))
	if s, fresh := readStatus(sysLogs); s != nil && fresh {
		os.Setenv(envPrefix+"LOG_DIR", sysLogs)
		d.viewer = true
		d.app.mu.Lock()
		d.app.fixed = true // the system's profiles aren't this app's to switch
		d.app.mu.Unlock()
		d.app.setMonitor(nil) // re-read the settings with the system's logs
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
	marker := filepath.Join(userConfigDir(), ".autostart-asked")
	if fileExists(marker) {
		return
	}
	if _, err := exec.LookPath("gdbus"); err != nil {
		return
	}
	os.MkdirAll(userConfigDir(), 0o755)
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
	if !userMode() || d.viewer {
		return serviceStateText()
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
	if profileOf(d.cfgPath) == "" {
		return d.cfgPath
	}
	return defaultConfigPath()
}

func newLinuxDesktop(cfgPath string, ui desktopUI) *linuxDesktop {
	d := &linuxDesktop{cfgPath: cfgPath, ui: ui}
	d.app = newApp(cfgPath)
	d.app.fixed = profileOf(cfgPath) == "" // --config: no profiles; otherwise the window follows them
	d.app.native = d.nativeHandler()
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
		status, _, body := serveInProcess(d.app.routes(), method, req.Path, []byte(req.Body))
		reply["status"], reply["body"] = status, string(body)
	case "save":
		file, err := d.saveExport(req.Path)
		switch {
		case errors.Is(err, errCancelled):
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
	status, hdr, body := serveInProcess(d.app.routes(), "GET", path, nil)
	if status != 200 {
		return "", fmt.Errorf("%s", strings.TrimSpace(string(body)))
	}
	name := "droptrace-export"
	if _, params, err := mime.ParseMediaType(hdr.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		name = params["filename"]
	}
	file, ok := d.ui.SaveFile(name)
	if !ok {
		return "", errCancelled
	}
	if err := os.WriteFile(file, body, 0o644); err != nil {
		return "", err
	}
	return file, nil
}

// asAdmin runs this program again as root through pkexec, with the given
// command (apply-config, service-control or cleanup). It returns the
// command's exit code, or errCancelled when the password prompt was closed.
func (d *linuxDesktop) asAdmin(args ...string) (int, error) {
	pkexec := pkexecPath()
	if pkexec == "" {
		return -1, errors.New("pkexec isn't installed (it comes with polkit), so settings can't be saved from here. Use: sudo droptrace set KEY=value")
	}
	self, err := os.Executable()
	if err != nil {
		return -1, err
	}
	self, _ = filepath.EvalSymlinks(self)
	// pkexec starts with a clean environment, so the config is passed explicitly.
	// Settings go through standard input, not the command line, which any
	// user on the machine can read.
	var input string
	if len(args) == 2 && (args[0] == "apply-config" || args[0] == "save-baseline" || args[0] == "save-speedtest") {
		input, args = args[1], []string{args[0], "-"} // #nosec G602 -- len(args) == 2 is checked on the line above
	}
	full := append([]string{self, "--config", d.app.path()}, args...)
	cmd := exec.Command(pkexec, full...) // #nosec G204 G702 -- pkexec by full path, this program by its own path, a fixed allowlisted command; no shell
	cmd.Stdin = strings.NewReader(input)
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &ee):
		// 126: the prompt was dismissed or the password was wrong; 127: not allowed.
		if c := ee.ExitCode(); c == 126 || c == 127 {
			return c, errCancelled
		}
		return ee.ExitCode(), nil
	}
	return -1, err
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
	cfg, _ := d.app.config()
	if !cfg.UpdateCheck {
		return
	}
	info, err := fetchLatestRelease()
	if err != nil || !newerVersion(info.Version, version) {
		return
	}
	if d.update.Swap(info) == nil {
		notifyDesktop("DropTrace "+info.Version+" is available", "Choose \"Update available\" in the tray menu for the release page.")
	}
}

// checkUpdateNow is "Check for updates now" (tray menu and Settings): it
// asks whatever UPDATE_CHECK says, and a newer version goes in the tray menu.
func (d *linuxDesktop) checkUpdateNow() updateAnswer {
	a := checkUpdateNow()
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
			if errors.Is(err, errCancelled) {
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
			changes, check := pendingSettings(d.app.path(), values)
			_, updateCheckSaved = changes["UPDATE_CHECK"]
			if len(changes) == 0 {
				out["ok"], out["nothing"] = true, true
				break
			}
			if _, err := buildConfig(check, false); err != nil {
				out["errors"] = errorsByKey(err)
				break
			}
			if userMode() { // the person's own files: no administrator needed
				if d.viewer {
					out["error"] = "This app is showing the system service, whose settings need an administrator: sudo droptrace set KEY=value"
					break
				}
				if err := applySettings(d.app.path(), changes); err != nil {
					out["error"] = err.Error()
					break
				}
				if !isActiveConfig(d.app.path()) { // another profile's: used when it's switched to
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
			case applyOK:
				out["ok"] = true
			case applyNoRestart:
				out["ok"], out["warning"] = true, "Saved, but the service didn't restart. See: journalctl -u droptrace"
			case applyInvalid:
				out["error"] = "The settings were refused as invalid. Nothing was changed."
			default:
				out["error"] = fmt.Sprintf("Saving failed (code %d).", code)
			}
			out["changed"] = len(changes)
		case "save-baseline", "save-speedtest":
			out = saveRecordNative(what, in, d.app.path(), userMode(), d.viewer, d.asAdmin)
		case "profile":
			if userMode() && d.viewer {
				out["error"] = "This app is showing the system service, whose profiles need an administrator: sudo droptrace profile ..."
				break
			}
			out = profileNative(d.app, in, userMode(), d.asAdmin, func() error { return d.inAppControl("restart") })
		case "service":
			action := str("action")
			if action != "start" && action != "stop" && action != "restart" {
				out["error"] = "unknown action"
				break
			}
			if userMode() {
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
			out["service"] = serviceStateText()
		case "cleanup":
			if userMode() && !d.viewer {
				cfg, store := d.app.config()
				runCleanupPass(cfg, store, time.Now())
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
			cfg, _ := d.app.config()
			if p == "" {
				p = cfg.LogDir
			}
			if !openableFolder(p, cfg) {
				out["error"] = "Only DropTrace's own folders can be opened from here."
			} else if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				fail(openPath(p))
				out["ok"] = true
			} else {
				out["error"] = "That folder doesn't exist yet."
			}
		case "open-config":
			if _, err := os.Stat(d.app.path()); err != nil {
				out["error"] = "There's no config file yet: the defaults are in use."
				break
			}
			fail(openPath(d.app.path()))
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
			_, err := resolverFor(server, "").LookupIP(ctx, "ip4", name)
			cancel()
			if err != nil {
				out["error"] = shortErr(err)
			} else {
				out["ok"], out["ms"] = true, round1(float64(time.Since(start).Microseconds())/1000)
			}
		case "test-tcp":
			res := runTCPChecks([]string{str("hostport")}, "")
			if res[0].OK {
				out["ok"], out["ms"] = true, res[0].Ms
			} else {
				out["error"] = res[0].Err
			}
		case "test-webhook":
			if str("url") == "" { // the saved one, which only an administrator can read
				if userMode() {
					cfg, _, _ := LoadConfig(d.app.path())
					if cfg == nil || cfg.WebhookURL == "" {
						out["error"] = "no webhook URL is saved"
					} else if err := sendTestAlert(cfg.WebhookURL, cfg.WebhookFormat); err != nil {
						out["error"] = err.Error()
					} else {
						out["ok"] = true
					}
					break
				}
				code, err := d.asAdmin("test-webhook")
				switch {
				case errors.Is(err, errCancelled):
					out["cancelled"] = true
				case err != nil:
					out["error"] = err.Error()
				case code != 0:
					out["error"] = "it didn't send. To see why, run in a terminal: sudo " + progName + " test-webhook"
				default:
					out["ok"] = true
				}
				break
			}
			if err := sendTestAlert(str("url"), str("format")); err != nil {
				out["error"] = err.Error()
			} else {
				out["ok"] = true
			}
		case "test-publicip":
			ip, err := fetchPublicIP([]string{str("url")}, "")
			if err != nil {
				out["error"] = shortErr(err)
			} else {
				out["ok"], out["ip"] = true, ip
			}
		case "update-check":
			info, err := fetchLatestRelease()
			if err != nil {
				out["error"] = err.Error()
				break
			}
			out["current"], out["latest"], out["url"] = version, info.Version, info.URL
			out["available"] = newerVersion(info.Version, version)
			if out["available"] == true {
				d.update.Store(info)
			}
		case "update-install":
			// Linux updates come from the same place as the install (the
			// install script, a package, or a release download), so this
			// opens the release page with the instructions.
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
		writeJSON(rw, out)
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
			return round1(ms), nil
		}
	}
	return 0, errors.New("no reply")
}

// trayIconFiles writes the tray icons as PNGs (the tray takes file paths)
// and returns their paths by state.
func trayIconFiles() (map[iconState]string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, fmt.Sprintf("droptrace-icons-%d", os.Getuid()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	out := map[iconState]string{}
	for st, name := range map[iconState]string{iconApp: "app", iconUp: "up", iconDegraded: "degraded", iconDown: "down", iconStopped: "stopped"} {
		p := filepath.Join(dir, "droptrace-"+name+".png")
		if err := os.WriteFile(p, iconPNG(st, 64), 0o644); err != nil {
			return nil, err
		}
		out[st] = p
	}
	return out, nil
}

// ---- desktop integration: menu entry, autostart, admin prompt, icon ----

//go:embed desktop/io.github.paultizzone.DropTrace.desktop
var desktopEntry []byte

//go:embed desktop/droptrace-autostart.desktop
var autostartEntry []byte

//go:embed desktop/io.github.paultizzone.droptrace.policy
var polkitPolicy []byte

//go:embed desktop/io.github.paultizzone.DropTrace.svg
var desktopIcon []byte

const guiBinPath = "/usr/local/bin/droptrace-gui"

// desktopFiles are where the desktop app's files go, and what's in them.
// The same places on every distro and desktop (GNOME, KDE, XFCE, Cinnamon...).
func desktopFiles() map[string][]byte {
	return map[string][]byte{
		"/usr/share/applications/" + appID + ".desktop":                      desktopEntry,
		"/etc/xdg/autostart/" + appID + ".desktop":                           autostartEntry,
		"/usr/share/polkit-1/actions/io.github.paultizzone.droptrace.policy": polkitPolicy,
		"/usr/share/icons/hicolor/scalable/apps/" + appID + ".svg":           desktopIcon,
		"/usr/share/icons/hicolor/128x128/apps/" + appID + ".png":            iconPNG(iconApp, 128),
		"/usr/share/icons/hicolor/48x48/apps/" + appID + ".png":              iconPNG(iconApp, 48),
	}
}

// oldDesktopFiles are the names used before the app ID, removed on install
// and uninstall.
var oldDesktopFiles = []string{
	"/usr/share/applications/droptrace.desktop",
	"/etc/xdg/autostart/droptrace.desktop",
	"/usr/share/icons/hicolor/scalable/apps/droptrace.svg",
	"/usr/share/icons/hicolor/128x128/apps/droptrace.png",
	"/usr/share/icons/hicolor/48x48/apps/droptrace.png",
}

// cmdDesktopInstall sets up the desktop app: `droptrace desktop-install`
// (as root), run by install.sh --gui after droptrace-gui is in place.
func cmdDesktopInstall(_ string, opts []string) int {
	needRoot("desktop-install")
	if _, err := os.Stat(guiBinPath); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s isn't there: install the desktop app first (install.sh --gui)\n", progName, guiBinPath)
		return 1
	}
	for _, path := range oldDesktopFiles {
		os.Remove(path)
	}
	for path, data := range desktopFiles() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 1
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 1
		}
	}
	refreshDesktopCaches()
	fmt.Println("Desktop app set up: DropTrace is in your applications menu, and starts in the tray when you log in.")
	// The dashboard reads the logs, which the droptrace-logs group can read.
	for _, n := range upgradeLayout() {
		fmt.Println(n)
	}
	if activeLogsAdminOnly() {
		fmt.Println("Note: LOGS_READABLE_BY is admins, so only root can read the logs and the dashboard will be empty. Set LOGS_READABLE_BY=users to let the droptrace-logs group read them.")
	} else if who := os.Getenv("SUDO_USER"); who != "" {
		if err := ensureServiceUser(); err == nil {
			if err := addToLogGroup(who); err != nil {
				fmt.Println("Note:", err)
			} else {
				fmt.Printf("Added %s to the %s group, so the dashboard can read the logs: log out and back in once for it to take effect.\n", who, logGroup)
			}
		}
	}
	fmt.Printf("Anyone else who uses the desktop app needs: sudo usermod -aG %s <their user name>\n", logGroup)
	if pkexecPath() == "" {
		fmt.Println("Note: pkexec (polkit) isn't installed, so the Settings page can't save. Install polkit, or use: sudo droptrace set KEY=value")
	}
	return 0
}

// removeDesktop takes the desktop app away again (uninstall does this too).
func removeDesktop() bool {
	found := false
	for _, path := range oldDesktopFiles {
		if os.Remove(path) == nil {
			found = true
		}
	}
	for path := range desktopFiles() {
		if os.Remove(path) == nil {
			found = true
		}
	}
	if os.Remove(guiBinPath) == nil {
		found = true
	}
	if found {
		refreshDesktopCaches()
	}
	return found
}

func cmdDesktopUninstall(_ string, _ []string) int {
	needRoot("desktop-uninstall")
	if removeDesktop() {
		fmt.Println("Desktop app removed (the service is untouched).")
	} else {
		fmt.Println("The desktop app isn't installed.")
	}
	return 0
}

func refreshDesktopCaches() {
	if _, err := exec.LookPath("update-desktop-database"); err == nil {
		exec.Command("update-desktop-database", "-q", "/usr/share/applications").Run()
	}
	if _, err := exec.LookPath("gtk-update-icon-cache"); err == nil {
		exec.Command("gtk-update-icon-cache", "-q", "-t", "-f", "/usr/share/icons/hicolor").Run()
	}
}

func init() {
	platformCommands["desktop-install"] = cmdDesktopInstall
	platformCommands["desktop-uninstall"] = cmdDesktopUninstall
}

// trayAutostarts reports whether the desktop app starts at log-in for everyone.
func trayAutostarts() bool {
	_, err := os.Stat("/etc/xdg/autostart/" + appID + ".desktop")
	return err == nil
}

// pkexecPath is polkit's pkexec from the system's own folders (never looked
// up on PATH, which the user's environment controls), or "".
func pkexecPath() string {
	for _, p := range []string{"/usr/bin/pkexec", "/bin/pkexec", "/usr/local/bin/pkexec"} {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}
