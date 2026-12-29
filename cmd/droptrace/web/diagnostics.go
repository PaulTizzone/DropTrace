// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The Diagnostics tab (#100): GET /api/diagnostics lists the entries for
// every front end (the Viewer's from its export), and GET
// /api/diagnostics/photo?h=SHA256 is one of their photos (#106); POST
// /app/diagnostics makes a change, a photo one at a time. The monitor makes every change (engine.Monitor.Diagnose):
// straight away when it runs in this process (the service's web page, the
// desktop app in user mode), otherwise through the requests folder, and
// where that's refused (LOGS_READABLE_BY=admins) the page asks for the
// admin prompt (native "save-diagnostics").

// diagMaxBody is the most a change's request may be: a photo of
// analyser.DiagPhotoMaxUpload bytes in base64, and the rest.
const diagMaxBody = 14 << 20

// diagPhotoWait is how long the page may take to send a photo.
const diagPhotoWait = 5 * time.Minute

// diagWebOff says why the web page can't change entries, or "" when it can:
// the same rule as its settings (WEB_SETTINGS on and a login), without the
// root helper, which the entries don't need.
func diagWebOff(cfg *config.Config) string {
	switch {
	case !cfg.WebSettings:
		return "Changing entries from the web page is turned off (WEB_SETTINGS). Add them in the desktop app or with droptrace diagnostics."
	case cfg.WebNoLogin || !cfg.WebHasLogin():
		return "Changing entries from the web page needs its login."
	}
	return ""
}

// diagPosts are the web page's POST paths for the entries, when it may
// change them.
func (a *App) diagPosts() []string {
	if a.diagWhy != "" {
		return nil
	}
	return []string{"/app/diagnostics"}
}

// diagChoices are the form's fixed lists and limits.
type diagChoices struct {
	By         []analyser.DiagChoice `json:"by"`
	Devices    []diagDevice          `json:"devices"`
	Events     []analyser.DiagChoice `json:"events"`
	Conditions []analyser.DiagChoice `json:"conditions"`
	Limits     map[string]int        `json:"limits"`
}

// diagDevice is a device in the form, with the events it offers.
type diagDevice struct {
	analyser.DiagChoice
	Events []string
}

func diagDevices() []diagDevice {
	var out []diagDevice
	for _, d := range analyser.DiagDevices {
		out = append(out, diagDevice{d.DiagChoice, analyser.DiagDeviceEvents(d.ID)})
	}
	return out
}

var theDiagChoices = diagChoices{analyser.DiagBy, diagDevices(), analyser.DiagEvents, analyser.DiagConditions,
	map[string]int{"tried": analyser.DiagMaxTried, "notes": analyser.DiagMaxNotes, "text": analyser.DiagMaxText, "short": analyser.DiagMaxShort, "ref": analyser.DiagMaxRef,
		"photos": analyser.DiagMaxPhotos, "photo_bytes": analyser.DiagPhotoMaxUpload, "caption": analyser.DiagMaxCaption}}

// diagView is an entry as the page shows it, with its times worded in the
// logs' time zone (the page's pickers are in it too).
type diagView struct {
	analyser.DiagEntry
	WhenText   string      `json:"when_text"`
	WhenAt     string      `json:"when_at"`            // for the form: YYYY-MM-DDTHH:MM
	UntilAt    string      `json:"until_at,omitempty"` // likewise
	AddedText  string      `json:"added_text"`
	EditedText string      `json:"edited_text,omitempty"`
	Parts      [][2]string `json:"parts"`
	Summary    string      `json:"summary"`
	// An entry in an older layout (#131): as the current one would have it,
	// for the wizard to check before anything is saved.
	Upgraded *analyser.DiagEntry `json:"upgraded,omitempty"`
}

func viewDiag(e analyser.DiagEntry) diagView {
	at := func(t int64) string { return time.Unix(t, 0).Format("2006-01-02T15:04") }
	v := diagView{DiagEntry: e, WhenText: e.WhenText("Mon 2 Jan 2006 15:04"), WhenAt: at(e.When),
		AddedText: time.Unix(e.Added, 0).Format("2 Jan 2006 15:04"), Parts: e.DiagParts(), Summary: e.Summary()}
	if e.Until != 0 {
		v.UntilAt = at(e.Until)
	}
	if e.Edited != 0 {
		v.EditedText = time.Unix(e.Edited, 0).Format("2 Jan 2006 15:04")
	}
	if e.Old() {
		u := analyser.UpgradeDiag(e)
		v.Upgraded = &u
	}
	if v.Parts == nil {
		v.Parts = [][2]string{}
	}
	return v
}

// diagList is GET /api/diagnostics.
type diagList struct {
	Entries []diagView  `json:"entries"`
	Error   string      `json:"error,omitempty"`  // the file can't be used
	Hidden  bool        `json:"hidden,omitempty"` // left out: a web page with no login
	Locked  string      `json:"locked,omitempty"` // this account can't read the logs (LOGS_READABLE_BY=admins)
	CanEdit bool        `json:"can_edit"`         // this page may make changes
	Why     string      `json:"why,omitempty"`    // why it can't
	Choices diagChoices `json:"choices"`
	Now     string      `json:"now"` // now in the logs' time zone, for the form's default
}

func (a *App) diagnosticsList(rw http.ResponseWriter, r *http.Request) {
	out := diagList{Entries: []diagView{}, Choices: theDiagChoices}
	cfg, _ := a.Config()
	switch {
	case a.hideService:
		out.Hidden, out.Why = true, "Your Diagnostics entries are left out of the web page while it has no login."
		WriteJSON(rw, out)
		return
	case a.Viewer != nil:
		out.Why = "This is an export: its entries can't be changed here."
	case a.ReadOnly:
		out.Why = a.diagWhy
	}
	out.CanEdit = out.Why == ""
	if out.CanEdit && engine.LogsLocked(cfg.LogDir) {
		// LOGS_READABLE_BY=admins: the entries can't be read, but one can
		// still be added through the admin prompt.
		out.Locked = "Only administrators can read DropTrace's logs on this computer, so the entries aren't shown here. You can still add one: saving asks for an administrator. To see or change them: droptrace diagnostics, as an administrator."
	} else if f, err := analyser.ReadDiagnostics(cfg.LogDir); err != nil {
		out.Error = err.Error()
		out.CanEdit = false
	} else {
		for _, e := range f.Entries {
			out.Entries = append(out.Entries, viewDiag(e))
		}
	}
	out.Now = time.Now().Format("2006-01-02T15:04")
	WriteJSON(rw, out)
}

func (a *App) diagnosticsChange(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(rw, "POST only", http.StatusMethodNotAllowed)
		return
	}
	// A photo over a slow connection takes longer than the server's usual
	// 30 seconds.
	http.NewResponseController(rw).SetReadDeadline(time.Now().Add(diagPhotoWait))
	b, err := io.ReadAll(io.LimitReader(r.Body, diagMaxBody+1))
	if err != nil || len(b) > diagMaxBody {
		http.Error(rw, fmt.Sprintf("the entry is too long: a photo can be %s at most", human.Bytes(analyser.DiagPhotoMaxUpload)), http.StatusRequestEntityTooLarge)
		return
	}
	c, err := analyser.ParseDiagChange(b)
	if err == nil {
		err = diagPrecheck(c) // here first, for the form; the monitor checks again
	}
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	id, needsAdmin, err := a.diagnose(c)
	switch {
	case needsAdmin:
		WriteJSON(rw, map[string]any{"needs_admin": true})
	case err != nil:
		http.Error(rw, err.Error(), http.StatusConflict)
	default:
		WriteJSON(rw, map[string]any{"ok": true, "id": id})
	}
}

// diagnose hands a change to the monitor. needsAdmin says the requests
// folder refused it, so the page should ask for the admin prompt.
func (a *App) diagnose(c analyser.DiagChange) (id int, needsAdmin bool, err error) {
	if a.Viewer != nil {
		return 0, false, errors.New("an export's entries can't be changed")
	}
	if mon := a.monitor(); mon != nil {
		from := logstore.DiagFromApp
		if a.ReadOnly {
			from = logstore.DiagFromWeb
		}
		id, err := mon.Diagnose(time.Now(), c, from)
		return id, false, err
	}
	if a.ReadOnly {
		return 0, false, errors.New("this page isn't served by the monitor")
	}
	cfg, _ := a.Config()
	if cfg == nil {
		return 0, false, errors.New("the settings can't be read")
	}
	if a.RequestsDir == "" {
		return 0, false, errors.New("the monitor isn't running, so it can't save the entry: start it first")
	}
	if !a.Fixed && !config.IsActiveConfig(a.Path()) {
		return 0, false, fmt.Errorf("entries are saved by the monitor, which records %s: show that profile to change them", config.ActiveProfile())
	}
	if engine.LogsLocked(cfg.LogDir) {
		// LOGS_READABLE_BY=admins: this account can't see the monitor's
		// status or use the requests folder, so the admin prompt saves it,
		// but not a photo (too big for the prompt's command line).
		if len(c.Photo) > 0 {
			return 0, false, errLockedPhoto
		}
		return 0, true, nil
	}
	if _, fresh := engine.ReadStatus(cfg.LogDir); !fresh {
		return 0, false, errors.New("the monitor isn't running, so it can't save the entry: start it first")
	}
	rid, err := engine.RequestDiagnostics(a.RequestsDir, c, engine.DiagFromApp)
	switch {
	case errors.Is(err, fs.ErrPermission) && len(c.Photo) > 0:
		return 0, false, errLockedPhoto
	case errors.Is(err, fs.ErrPermission):
		return 0, true, nil
	case errors.Is(err, fs.ErrNotExist):
		return 0, false, fmt.Errorf("the requests folder %s is missing: install DropTrace again to make it", a.RequestsDir)
	case err != nil:
		return 0, false, fmt.Errorf("couldn't hand the entry to the monitor: %v", err)
	}
	id, err = engine.WaitDiagnostics(cfg.LogDir, rid, diagWait)
	return id, false, err
}

// errLockedPhoto: the requests folder is for administrators only, and a
// photo can't go through the admin prompt.
var errLockedPhoto = errors.New("only administrators can hand changes to the monitor here (LOGS_READABLE_BY=admins), and a photo can't go through the administrator prompt: add it as an administrator with droptrace diagnostics photo, or on the web page")

// diagPrecheck checks a change's entry as the monitor will, on a copy (the
// times stay as typed, for the monitor to read).
func diagPrecheck(c analyser.DiagChange) error {
	if len(c.Photo) > analyser.DiagPhotoMaxUpload {
		return fmt.Errorf("the photo is %s: %s at most", human.Bytes(int64(len(c.Photo))), human.Bytes(analyser.DiagPhotoMaxUpload))
	}
	if _, err := analyser.CleanCaption(c.Caption); err != nil {
		return err
	}
	if c.Entry == nil {
		return nil
	}
	e := *c.Entry
	c.Entry = &e
	if err := c.ResolveTimes(); err != nil {
		return err
	}
	if c.Op == "add" && len(c.Photo) > 0 {
		e.Photos = []analyser.DiagPhoto{{SHA256: strings.Repeat("0", 64)}} // it isn't empty
	}
	_, err := analyser.CleanDiagEntry(e, time.Now())
	return err
}

// diagnosticsPhoto is GET /api/diagnostics/photo?h=SHA256: a photo an
// entry names, as it's kept (a JPEG with no EXIF), in base64 in JSON's
// "jpeg". Left out as the entries are.
func (a *App) diagnosticsPhoto(rw http.ResponseWriter, r *http.Request) {
	h := r.URL.Query().Get("h")
	cfg, _ := a.Config()
	if a.hideService || cfg == nil || !analyser.ValidPhotoHash(h) {
		http.NotFound(rw, r)
		return
	}
	named := false
	for _, e := range analyser.LoadDiagnostics(cfg.LogDir) {
		for _, p := range e.Photos {
			named = named || p.SHA256 == h
		}
	}
	if !named {
		http.NotFound(rw, r)
		return
	}
	b, err := analyser.ReadDiagPhoto(cfg.LogDir, h)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	// As JSON, so it comes through the desktop app's bridge as on the web
	// page; the page shows it as a data: URL.
	WriteJSON(rw, map[string][]byte{"jpeg": b})
}

// diagWait is how long the app waits for the service to take up a change.
const diagWait = 6 * time.Second

// CmdSaveDiagnostics is `save-diagnostics B64` (B64 as PayloadArg reads it),
// which the desktop app runs through the admin prompt when the requests
// folder is for administrators only (LOGS_READABLE_BY=admins). It hands the
// change to the service as the app would, and waits for the answer. Exit
// codes as apply-config.
func CmdSaveDiagnostics(cfgPath string, opts []string) int {
	if len(opts) != 1 {
		return ApplyInvalid
	}
	b, err := PayloadArg(opts[0])
	if err != nil {
		return ApplyInvalid
	}
	c, err := analyser.ParseDiagChange(b)
	if err == nil {
		err = diagPrecheck(c)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, about.Name+":", err)
		return ApplyInvalid
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if cfg == nil {
		fmt.Fprintln(os.Stderr, about.Name+":", err)
		return ApplyInvalid
	}
	dir := config.RequestsDir()
	if dir == "" {
		return ApplyInvalid
	}
	rid, err := engine.RequestDiagnostics(dir, c, engine.DiagFromApp)
	if err == nil {
		_, err = engine.WaitDiagnostics(cfg.LogDir, rid, diagWait)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, about.Name+":", err)
		return ApplyWriteFailed
	}
	return ApplyOK
}

// SaveDiagnosticsNative answers the page's native "save-diagnostics":
// through asAdmin (one prompt), with the change as its payload.
func SaveDiagnosticsNative(in map[string]any, asAdmin func(args ...string) (int, error)) map[string]any {
	out := map[string]any{}
	raw, _ := json.Marshal(in["data"])
	if string(raw) == "null" || asAdmin == nil {
		out["error"] = "nothing to save"
		return out
	}
	var c analyser.DiagChange
	json.Unmarshal(raw, &c)
	switch { // it goes on a command line, 32 KB at most on Windows
	case len(c.Photo) > 0:
		out["error"] = errLockedPhoto.Error()
		return out
	case len(raw) > 16<<10:
		out["error"] = "the entry is too long for the administrator prompt: shorten it, or add it as an administrator with droptrace diagnostics add"
		return out
	}
	code, err := asAdmin("save-diagnostics", base64.RawURLEncoding.EncodeToString(raw))
	switch {
	case errors.Is(err, ErrCancelled):
		out["cancelled"] = true
	case err != nil:
		out["error"] = err.Error()
	case code == ApplyOK:
		out["ok"] = true
	case code == ApplyInvalid:
		out["error"] = "The entry was refused. Nothing was changed."
	default:
		out["error"] = fmt.Sprintf("Saving failed (code %d): the monitor didn't take the entry. Is the service running?", code)
	}
	return out
}

// diagCompareView is a marked entry's figures from either side of it (#138),
// as the tab shows them.
type diagCompareView struct {
	Wait string     `json:"wait,omitempty"` // too soon: when they start
	Rows [][]string `json:"rows,omitempty"` // label, before, since
	Note string     `json:"note,omitempty"`
}

// diagnosticsCompare is GET /api/diagnostics/compare?id=N, for an entry the
// person marked. Left out as the entries are.
func (a *App) diagnosticsCompare(rw http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	cfg, store := a.Config()
	if a.hideService || cfg == nil || err != nil {
		http.NotFound(rw, r)
		return
	}
	for _, e := range analyser.LoadDiagnostics(cfg.LogDir) {
		if e.ID != id || !e.Compare {
			continue
		}
		_, live := a.live()
		if b := analyser.MeasureBeforeSince(cfg, store, e, human.ClockNow(), live); b != nil {
			WriteJSON(rw, diagCompareView{Rows: b.Rows(), Note: b.Note()})
		} else {
			WriteJSON(rw, diagCompareView{Wait: "Shown from " + analyser.BeforeSinceReady(e).Format("Mon 2 Jan 2006 15:04") + ", a day after this entry, then for longer each hour until there's a week each side."})
		}
		return
	}
	http.NotFound(rw, r)
}
