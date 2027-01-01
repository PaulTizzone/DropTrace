// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// What the dashboard page can ask the tray app for, beyond reading data:
// the bridge from the page's postMessage to the in-process handler, file
// dialogs, opening folders, Settings tests, and the UAC-elevated helper for
// anything that changes the system.

// handleBridgeMessage answers one message from the page (on a worker goroutine).
func handleBridgeMessage(msg string) {
	var req struct {
		ID     int64  `json:"id"`
		Op     string `json:"op"`
		Method string `json:"method"`
		Path   string `json:"path"`
		Body   string `json:"body"`
	}
	if json.Unmarshal([]byte(msg), &req) != nil {
		return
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
		status, _, body := web.ServeInProcess(tray.app.Routes(), method, req.Path, []byte(req.Body))
		reply["status"], reply["body"] = status, string(body)
	case "save", "save-image":
		var file string
		var err error
		if req.Op == "save" {
			file, err = saveExport(req.Path, dash.hwnd)
		} else if name, png, e := web.GraphImage([]byte(req.Body)); e != nil {
			err = e
		} else {
			file, err = saveAs(name, png, dash.hwnd)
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
	runOnUI(func() { postToPage(string(b)) })
}

// saveExport makes an export and asks where to save it.
func saveExport(path string, owner uintptr) (string, error) {
	if !strings.HasPrefix(path, "/export/") {
		return "", errors.New("not an export")
	}
	status, hdr, body := web.ServeInProcess(tray.app.Routes(), "GET", path, nil)
	if status != 200 {
		return "", fmt.Errorf("%s", strings.TrimSpace(string(body)))
	}
	name := "droptrace-export"
	if _, params, err := mime.ParseMediaType(hdr.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		name = params["filename"]
	}
	return saveAs(name, body, owner)
}

// saveAs asks where to save a file and writes it there.
func saveAs(name string, body []byte, owner uintptr) (string, error) {
	var file string
	var ok bool
	onUI(func() { file, ok = saveFileDialog(owner, name) })
	if !ok {
		return "", web.ErrCancelled
	}
	if err := os.WriteFile(file, body, 0o644); err != nil {
		return "", err
	}
	return file, nil
}

// ---- dialogs and shell ----

type openFileName struct {
	StructSize    uint32
	Owner         uintptr
	Instance      uintptr
	Filter        *uint16
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32
	File          *uint16
	MaxFile       uint32
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExtension uint16
	DefExt        *uint16
	CustData      uintptr
	FnHook        uintptr
	TemplateName  *uint16
	Reserved      uintptr
	ReservedDW    uint32
	FlagsEx       uint32
}

// saveFileDialog shows the standard Save As box. It runs on the window thread.
func saveFileDialog(owner uintptr, suggested string) (string, bool) {
	ext := strings.TrimPrefix(filepath.Ext(suggested), ".")
	desc := map[string]string{"pdf": "PDF report", "zip": "ZIP archive", "txt": "Text file", "log": "Log file", "png": "PNG image"}[ext]
	if desc == "" {
		desc = "File"
	}
	filter := utf16.Encode([]rune(desc + " (*." + ext + ")\x00*." + ext + "\x00All files (*.*)\x00*.*\x00\x00"))
	buf := make([]uint16, 1024)
	copy(buf, platform.Utf16z(suggested))
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Downloads")
	if _, err := os.Stat(dir); err != nil {
		dir = home
	}
	ofn := openFileName{Owner: owner, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), // #nosec G115 -- a small fixed buffer
		InitialDir: platform.U16(dir), Title: platform.U16("Save export"), DefExt: platform.U16(ext),
		Flags: 0x2 | 0x800 | 0x8 | 0x80000} // OVERWRITEPROMPT | PATHMUSTEXIST | NOCHANGEDIR | EXPLORER
	ofn.StructSize = uint32(unsafe.Sizeof(ofn))
	r, _, _ := platform.ProcGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

type browseInfo struct {
	Owner       uintptr
	Root        uintptr
	DisplayName *uint16
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	LParam      uintptr
	Image       int32
}

func pickFolder(owner uintptr, title string) (string, bool) {
	name := make([]uint16, 260)
	bi := browseInfo{Owner: owner, DisplayName: &name[0], Title: platform.U16(title), Flags: 0x1 | 0x40 | 0x10} // ONLY FS DIRS | NEW DIALOG | EDIT BOX
	pidl, _, _ := platform.ProcSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", false
	}
	defer platform.ProcCoTaskMemFree.Call(pidl)
	path := make([]uint16, 1024)
	if r, _, _ := platform.ProcSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&path[0]))); r == 0 {
		return "", false
	}
	return syscall.UTF16ToString(path), true
}

// shellOpen opens a folder, file or web address the normal way.
func shellOpen(target string) {
	platform.ProcShellExecuteW.Call(0, uintptr(unsafe.Pointer(platform.U16("open"))), uintptr(unsafe.Pointer(platform.U16(target))), 0, 0, 1)
}

type shellExecuteInfo struct {
	Size       uint32
	Mask       uint32
	Hwnd       uintptr
	Verb       *uint16
	File       *uint16
	Parameters *uint16
	Directory  *uint16
	Show       int32
	InstApp    uintptr
	IDList     uintptr
	Class      *uint16
	KeyClass   uintptr
	HotKey     uint32
	Icon       uintptr
	Process    uintptr
}

// runElevated runs a program through UAC ("runas"): an administrator clicks
// Yes, or someone types an administrator's name and password. It waits for
// the program and returns its exit code.
func runElevated(exe string, args []string, withConfig bool) (int, error) {
	// Quoted the way Windows splits a command line (empty arguments, quotes
	// and trailing backslashes included).
	var params []string
	if withConfig {
		params = append(params, "--config", syscall.EscapeArg(tray.app.Path()))
	}
	for _, a := range args {
		params = append(params, syscall.EscapeArg(a))
	}
	sei := shellExecuteInfo{Mask: 0x40 | 0x100, Verb: platform.U16("runas"), File: platform.U16(exe), Parameters: platform.U16(strings.Join(params, " ")), Show: 0} // NOCLOSEPROCESS | NOASYNC
	sei.Hwnd = dash.hwnd
	sei.Size = uint32(unsafe.Sizeof(sei))
	if r, _, err := platform.ProcShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei))); r == 0 {
		if e, ok := err.(syscall.Errno); ok && e == 1223 { // ERROR_CANCELLED: No in the UAC prompt
			return 0, web.ErrCancelled
		}
		return 0, err
	}
	if sei.Process == 0 {
		return 0, nil
	}
	h := syscall.Handle(sei.Process)
	defer syscall.CloseHandle(h)
	syscall.WaitForSingleObject(h, syscall.INFINITE)
	var code uint32
	syscall.GetExitCodeProcess(h, &code)
	return int(code), nil
}

// ---- the page's native requests: POST /app/native/<what> ----

func nativeHandler() http.Handler {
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
			changes, check := config.PendingSettings(tray.app.Path(), values)
			if len(changes) == 0 {
				out["ok"], out["nothing"] = true, true
				break
			}
			if _, err := config.BuildConfig(check, false); err != nil {
				out["errors"] = config.ErrorsByKey(err)
				break
			}
			b, _ := json.Marshal(changes)
			secret := false
			for k, v := range changes {
				if config.IsSecretKey(k) && v != "" {
					secret = true
				}
			}
			arg, cleanup, err := system.ElevatedPayload(b, secret)
			if err != nil {
				out["error"] = err.Error()
				break
			}
			code, err := runElevated(trayExePath(), []string{"apply-config", arg}, true)
			cleanup()
			if err != nil {
				fail(err)
				break
			}
			if _, ok := changes["UPDATE_CHECK"]; ok && (code == web.ApplyOK || code == web.ApplyNoRestart) {
				go checkForUpdate(false) // turned on: check now, not tomorrow (#11)
			}
			switch code {
			case web.ApplyOK:
				out["ok"] = true
			case web.ApplyNoRestart:
				out["ok"], out["warning"] = true, "Saved, but the service didn't restart. The Application event log has the details."
			case web.ApplyInvalid:
				out["error"] = "The settings were refused as invalid. Nothing was changed."
			default:
				out["error"] = fmt.Sprintf("Saving failed (code %d). The Application event log (source droptrace) has the details.", code)
			}
			out["changed"] = len(changes)
		case "save-baseline", "keep-baseline":
			out = web.SaveRecordNative(what, in, tray.app.Path(), false, false, func(args ...string) (int, error) {
				// args are the command and its base64 payload: send it as a file.
				if len(args) == 2 {
					raw, err := base64.RawURLEncoding.DecodeString(args[1])
					if err != nil {
						return 0, err
					}
					arg, cleanup, err := system.ElevatedPayload(raw, false)
					if err != nil {
						return 0, err
					}
					defer cleanup()
					args = []string{args[0], arg}
				}
				return runElevated(trayExePath(), args, true)
			})
		case "save-diagnostics": // the requests folder refused it (LOGS_READABLE_BY=admins, #100)
			out = web.SaveDiagnosticsNative(in, func(args ...string) (int, error) {
				raw, err := base64.RawURLEncoding.DecodeString(args[1])
				if err != nil {
					return 0, err
				}
				arg, cleanup, err := system.ElevatedPayload(raw, false)
				if err != nil {
					return 0, err
				}
				defer cleanup()
				return runElevated(trayExePath(), []string{args[0], arg}, true)
			})
		case "profile":
			out = web.ProfileNative(tray.app, in, false, func(args ...string) (int, error) {
				return runElevated(trayExePath(), args, false)
			}, nil)
		case "import-pick": // Import…: pick a Viewer export for a new profile (#32)
			if f, ok := PickImportFile(); ok {
				out = tray.app.ImportPick(f)
			} else {
				out["cancelled"] = true
			}
		case "service":
			action := str("action")
			if action != "start" && action != "stop" && action != "restart" {
				out["error"] = "unknown action"
				break
			}
			code, err := runElevated(trayExePath(), []string{"service-control", action}, true)
			fail(err)
			if err == nil && code != 0 {
				out["error"] = "The service didn't " + action + ". The Application event log (source droptrace) has the details."
			}
			out["ok"] = err == nil && code == 0
			out["service"] = platform.ServiceStateText()
		case "cleanup":
			code, err := runElevated(trayExePath(), []string{"cleanup"}, true)
			fail(err)
			out["ok"] = err == nil && code == 0
		case "pick-folder":
			var p string
			var ok bool
			onUI(func() { p, ok = pickFolder(dash.hwnd, "Choose the folder for the logs") })
			if ok {
				out["path"] = p
			} else {
				out["cancelled"] = true
			}
		case "open-folder":
			p := str("path")
			cfg, _ := tray.app.Config()
			if p == "" {
				p = cfg.LogDir
			}
			if !web.OpenableFolder(p, cfg) {
				out["error"] = "Only DropTrace's own folders can be opened from here."
			} else if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				shellOpen(p)
				out["ok"] = true
			} else {
				out["error"] = "That folder doesn't exist yet."
			}
		case "open-config":
			if _, err := os.Stat(tray.app.Path()); err != nil {
				out["error"] = "There's no config file yet: the defaults are in use."
				break
			}
			// Notepad, so it opens as text whatever .conf is associated with.
			platform.ProcShellExecuteW.Call(0, uintptr(unsafe.Pointer(platform.U16("open"))), uintptr(unsafe.Pointer(platform.U16("notepad.exe"))), uintptr(unsafe.Pointer(platform.U16(`"`+tray.app.Path()+`"`))), 0, 1)
			out["ok"] = true
		case "open-url":
			u := str("url")
			if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
				shellOpen(u)
				out["ok"] = true
			}
		case "check-update":
			a := update.CheckUpdateNow()
			if a.Newer && a.Info.MSI == "" {
				a.Text = "DropTrace " + a.Info.Version + " is out, but its release has no installer for this computer."
				a.Newer = false
			}
			if a.Newer && canInstall(a.Info) { // another tool's install (#148) is only told
				offerUpdate(a.Info)
				out["install"] = true
			}
			out["ok"], out["text"] = !a.Failed, a.Text
		case "install-update":
			go installUpdate()
			out["ok"] = true
		case "test-ping":
			ip := net.ParseIP(strings.Trim(str("ip"), "[] "))
			if ip == nil {
				out["error"] = "not an IP address"
				break
			}
			p, err := netprobe.NewPinger("", ip.To4() == nil)
			if err != nil {
				fail(err)
				break
			}
			best := -1.0
			for i := 0; i < 3; i++ {
				if r, ok, _ := p.Probe(ip, 0, 2*time.Second); ok && r.Kind == netprobe.KindEcho {
					ms := float64(r.RTT.Microseconds()) / 1000
					if best < 0 || ms < best {
						best = ms
					}
				}
			}
			if best >= 0 {
				out["ok"], out["ms"] = true, human.Round1(best)
			} else {
				out["error"] = "no reply"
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
				code, err := runElevated(trayExePath(), []string{"test-alert", strconv.Itoa(n)}, true)
				switch {
				case errors.Is(err, web.ErrCancelled):
					out["cancelled"] = true
				case err != nil:
					out["error"] = err.Error()
				case code != 0:
					out["error"] = fmt.Sprintf("it didn't send. To see why, run in an administrator terminal: droptrace test-alert %d", n)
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
			out["available"] = update.NewerVersion(info.Version, about.Version) && canInstall(info)
			if out["available"] == true {
				onUI(func() { tray.update = info })
			}
		case "update-install":
			go installUpdate()
			out["ok"] = true
		default:
			http.NotFound(rw, r)
			return
		}
		web.WriteJSON(rw, out)
	})
}

// ---- updates ----

// checkForUpdate asks GitHub for the latest release when UPDATE_CHECK is on,
// and mentions a new version once.
func checkForUpdate(force bool) {
	cfg, _ := tray.app.Config()
	if !cfg.UpdateCheck && !force {
		return
	}
	info, err := update.Check(force)
	if err != nil || !update.NewerVersion(info.Version, about.Version) || !canInstall(info) {
		return
	}
	offerUpdate(info)
}

// canInstall says whether this app can install a release: it has an MSI for
// this computer, and no package manager does the updating.
func canInstall(info *update.ReleaseInfo) bool {
	return info.MSI != "" && update.InstalledByOther() == ""
}

// offerUpdate puts "Install update" in the tray menu and says so once per
// version.
func offerUpdate(info *update.ReleaseInfo) {
	runOnUI(func() {
		tray.update = info
		if tray.updateSeen != info.Version {
			tray.updateSeen = info.Version
			s, cfg := tray.app.TrayStatus()
			if title, show := updatePopup(info, s, cfg); show {
				notify(title, "Right-click the tray icon and choose Install update.")
			}
		}
	})
}

// checkUpdateMenu is the tray's "Check for updates now": it answers either
// way, and a newer version goes straight to the install question.
func checkUpdateMenu() {
	a := update.CheckUpdateNow()
	switch {
	case a.Newer && canInstall(a.Info):
		offerUpdate(a.Info)
		installUpdate() // asks "Install DropTrace X?" first
	case a.Newer:
		messageBox(0, "DropTrace "+a.Info.Version+" is out, but its release has no installer for this computer.", mbIconInfo)
	case a.Failed:
		messageBox(0, a.Text, mbIconWarning)
	default:
		messageBox(0, a.Text, mbIconInfo)
	}
}

func installUpdate() {
	var info *update.ReleaseInfo
	onUI(func() { info = tray.update })
	if info == nil {
		return
	}
	if messageBox(0, "Install DropTrace "+info.Version+"? (You have "+about.Version+".)"+updateFixes(info)+"\n\nThe monitor pauses for a few seconds while it updates, and this window closes. Open DropTrace from the Start menu afterwards.", mbYesNo|mbIconInfo) != idYes {
		return
	}
	// Each step goes in the system log (UPDATE STARTED, CANCELLED, FAILED);
	// install-update logs its own, and the service says at its next start
	// whether the update installed.
	update.ReportStep("started", info.Version, "")
	failed := func(reason, text string) {
		update.ReportStep("failed", info.Version, reason)
		messageBox(0, text, mbIconWarning)
	}
	if info.Sums == "" || info.SumsSig == "" {
		failed("check", "The update wasn't installed: DropTrace "+info.Version+"'s release has no signed checksums (SHA256SUMS and SHA256SUMS.sig), so its installer can't be checked.")
		return
	}
	dir, err := os.MkdirTemp("", "droptrace-update-")
	if err != nil {
		failed("other", "The update couldn't start: "+err.Error())
		return
	}
	msi := filepath.Join(dir, info.MSIName)
	sumsPath := filepath.Join(dir, "SHA256SUMS")
	sigPath := filepath.Join(dir, "SHA256SUMS.sig")
	err = update.DownloadFile(info.MSI, msi, 200<<20)
	if err == nil {
		err = update.DownloadFile(info.Sums, sumsPath, 1<<20)
	}
	if err == nil {
		err = update.DownloadFile(info.SumsSig, sigPath, 4<<10)
	}
	var sums, sig []byte
	if err == nil {
		sums, err = os.ReadFile(sumsPath)
	}
	if err == nil {
		sig, err = os.ReadFile(sigPath)
	}
	if err == nil {
		_, err = update.CheckSignedSHA256(msi, info.MSIName, sums, sig)
	}
	if err != nil {
		os.RemoveAll(dir)
		failed(update.FailReason(err), "The update wasn't installed: "+err.Error())
		return
	}
	// The elevated step checks the signature again itself, copies the MSI
	// somewhere only administrators can change and checks the copy before
	// running it.
	code, err := runElevated(trayExePath(), []string{"install-update", msi, sumsPath, sigPath}, false)
	switch {
	case errors.Is(err, web.ErrCancelled):
		update.ReportStep("cancelled", info.Version, "")
	case err != nil:
		failed("admin", "The update didn't install: "+err.Error())
	case code != 0: // install-update logged why
		messageBox(0, fmt.Sprintf("The update didn't install (code %d).", code), mbIconWarning)
	}
	os.RemoveAll(dir)
}
