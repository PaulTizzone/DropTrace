// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// ---- the desktop apps ----

// profileView is POST /app/profile/view {"name": "..."}: which profile the
// window shows. Viewing needs no administrator; it doesn't change what's
// monitored.
func (a *App) profileView(rw http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
	if a.Fixed {
		http.Error(rw, "profiles aren't used with --config", 400)
		return
	}
	name := ""
	if in.Name != "" {
		if name = config.FindProfile(config.ConfigRoot(), in.Name); name == "" {
			http.Error(rw, "there's no profile called "+in.Name, 404)
			return
		}
		if name == config.ActiveProfile() {
			name = ""
		}
	}
	a.viewProfile(name)
	WriteJSON(rw, map[string]any{"ok": true, "profile": config.ProfileOf(a.Path())})
}

// ProfileNative answers the page's native "profile" request: new, use,
// rename, delete, auto (switching automatically on or off), merge, remember
// or import (the export ImportPick took). On a system install it runs `droptrace profile ...`
// through the admin prompt; in user mode it changes the files directly and
// restart restarts the monitor in the app.
func ProfileNative(a *App, in map[string]any, direct bool, asAdmin func(args ...string) (int, error), restart func() error) map[string]any {
	str := func(k string) string { s, _ := in[k].(string); return strings.TrimSpace(s) }
	out := map[string]any{}
	action, name := str("action"), str("name")
	var args []string
	var check error
	var file string
	switch action {
	case "new":
		check = config.ValidProfileName(name)
		if check == nil && config.FindProfile(config.ConfigRoot(), name) != "" {
			check = fmt.Errorf("there's already a profile called %s", config.FindProfile(config.ConfigRoot(), name))
		}
		args = []string{"profile", "new", name}
		if from := str("from"); from != "" {
			args = append(args, "--copy-from", from)
		} else {
			args = append(args, "--blank")
		}
	case "use":
		args = []string{"profile", "use", name}
	case "rename":
		check = config.ValidProfileName(str("to"))
		args = []string{"profile", "rename", name, str("to")}
	case "delete":
		args = append([]string{"profile", "delete"}, profileNames(in)...)
		if b, _ := in["logs"].(bool); b {
			args = append(args, "--logs", "--yes")
		}
	case "auto":
		args = []string{"profile", "auto", "off"}
		if b, _ := in["on"].(bool); b {
			args[2] = "on"
		}
	case "merge": // the automatic profile being monitored goes in name's
		args = []string{"profile", "merge", name}
	case "remember": // the wrong-network banner: remember this network for name
		args = []string{"profile", "network", "add", name}
	case "import":
		a.Mu.Lock()
		file = a.importFile
		a.Mu.Unlock()
		if file == "" {
			out["error"] = "Pick the export to import first."
			return out
		}
		check = ImportNameProblem(name)
		args = []string{"import", file, "--name", name}
	default:
		out["error"] = "unknown action"
		return out
	}
	if check != nil {
		out["error"] = check.Error()
		return out
	}
	if direct {
		var err error
		switch action {
		case "new":
			_, err = system.ProfileNew(name, str("from"))
		case "use":
			_, _, err = system.ProfileUse(name)
			if err == nil && restart != nil {
				err = restart()
			}
		case "rename":
			wasActive := config.FindProfile(config.ConfigRoot(), name) == config.ActiveProfile()
			err = config.RenameProfile(name, str("to"))
			if err == nil && wasActive && name != str("to") && restart != nil {
				err = restart()
			}
		case "delete":
			b, _ := in["logs"].(bool)
			for _, n := range profileNames(in) {
				if err = system.DeleteProfile(n, b); err != nil {
					break
				}
			}
		case "auto":
			err = system.TurnAutoSwitch(args[2] == "on")
		case "merge":
			_, _, _, err = engine.MergeInto(name)
			if err == nil && restart != nil {
				err = restart()
			}
		case "remember":
			_, err = engine.AddNetwork(name)
		case "import":
			_, err = ImportExport(file, name)
		}
		if err != nil {
			out["error"] = err.Error()
			return out
		}
	} else {
		code, err := asAdmin(args...)
		switch {
		case errors.Is(err, ErrCancelled):
			out["cancelled"] = true
			return out
		case err != nil:
			out["error"] = err.Error()
			return out
		case code != 0:
			out["error"] = "That didn't work (code " + fmt.Sprint(code) + "). Try it from a terminal to see why: " + about.Name + " " + strings.Join(args, " ")
			return out
		}
	}
	// What the window shows next.
	switch action {
	case "new":
		a.viewProfile(config.FindProfile(config.ConfigRoot(), name))
	case "import":
		a.Mu.Lock()
		a.importFile = ""
		a.Mu.Unlock()
		made := config.FindProfile(config.ConfigRoot(), name)
		a.viewProfile(made)
		if cfg, _, _ := config.LoadConfig(config.ProfileConfigPath(made)); cfg != nil {
			out["timezone"] = cfg.Timezone // set by the import when the export's zone isn't this computer's
		}
	case "use", "delete", "remember", "merge":
		a.viewProfile("")
	case "rename":
		a.viewProfile(str("to"))
	}
	out["ok"], out["profile"], out["active"] = true, config.ProfileOf(a.Path()), config.ActiveProfile()
	return out
}

// profileNames is a profile request's names (several automatic profiles
// deleted at once), or its one name.
func profileNames(in map[string]any) []string {
	var out []string
	list, _ := in["names"].([]any)
	for _, v := range list {
		if s, ok := v.(string); ok && config.ValidProfileName(s) == nil {
			out = append(out, s)
		}
	}
	if s, _ := in["name"].(string); len(out) == 0 {
		out = append(out, strings.TrimSpace(s))
	}
	return out
}
