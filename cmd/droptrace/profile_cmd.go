package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// `droptrace profile ...`: list, make, switch, rename and delete profiles
// (see profile.go). The desktop apps run the same commands through their
// admin prompt, so there's one way of doing each.

const profileUsage = `usage: droptrace profile [list]
       droptrace profile new NAME [--blank | --copy-from PROFILE]
       droptrace profile use NAME
       droptrace profile rename OLD NEW
       droptrace profile delete NAME [--logs [--yes]]
       droptrace profile network [list | add | forget] [NAME]

Names use letters, numbers, - and _ only. "default" always exists.
A new profile copies the active one's settings unless --blank or --copy-from.
Each profile remembers the networks it's used on (by the router's MAC
address) and warns when it's on another one: "network add" remembers the
network the service sees now, "network forget" clears them (the next one is
learned). NAME is the active profile unless given.
`

func cmdProfile(cfgPath string, opts []string) int {
	sub := "list"
	if len(opts) > 0 {
		sub, opts = opts[0], opts[1:]
	}
	if cfgExplicit && sub != "list" {
		fmt.Fprintf(os.Stderr, "%s: profiles aren't used with --config or DT_CONFIG\n", progName)
		return 1
	}
	readOnly := sub == "list" || sub == "help" || (sub == "network" && (len(opts) == 0 || opts[0] == "list"))
	if !readOnly && !profileAdmin() {
		fmt.Fprintf(os.Stderr, "%s: changing profiles needs administrator rights. %s\n", progName, adminHint())
		return 1
	}
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, progName+": "+err.Error())
		return 1
	}
	switch sub {
	case "list", "ls":
		if cfgExplicit {
			fmt.Println("Profiles aren't used: the settings come from", cfgPath)
			return 0
		}
		active := activeProfile()
		for _, p := range listProfiles() {
			mark, logs := " ", profileLogDir(p)
			if p == active {
				mark = "*"
			}
			if cfg, _, _ := LoadConfig(profileConfigPath(p)); cfg != nil {
				logs = cfg.LogDir
			}
			fmt.Printf("%s %-*s  %s\n", mark, maxProfileName, p, logs)
		}
		fmt.Println("\n* = active (the one being monitored)")
		return 0
	case "new", "add", "create":
		var name, from string
		blank := false
		for i := 0; i < len(opts); i++ {
			switch o := opts[i]; {
			case o == "--blank":
				blank = true
			case o == "--copy-from" && i+1 < len(opts):
				from = opts[i+1]
				i++
			case strings.HasPrefix(o, "--copy-from="):
				from = strings.TrimPrefix(o, "--copy-from=")
			case name == "" && !strings.HasPrefix(o, "--"):
				name = o
			default:
				fmt.Fprint(os.Stderr, profileUsage)
				return 1
			}
		}
		if !blank && from == "" {
			from = activeProfile()
		}
		if blank {
			from = ""
		}
		if _, err := profileNew(name, from); err != nil {
			return fail(err)
		}
		how := "with the standard settings"
		if from != "" {
			how = "with " + from + "'s settings"
		}
		fmt.Printf("Made the profile %s %s. Start monitoring it with: %s profile use %s\n", name, how, progName, name)
		return 0
	case "use", "switch", "select":
		if len(opts) != 1 {
			fmt.Fprint(os.Stderr, profileUsage)
			return 1
		}
		name, restarted, err := profileUse(opts[0])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("Now monitoring %s.", name)
		if restarted {
			fmt.Print(" The service restarted.")
		}
		fmt.Println()
		return 0
	case "rename", "mv":
		if len(opts) != 2 {
			fmt.Fprint(os.Stderr, profileUsage)
			return 1
		}
		if err := profileRename(opts[0], opts[1]); err != nil {
			return fail(err)
		}
		fmt.Printf("Renamed %s to %s.\n", opts[0], opts[1])
		return 0
	case "delete", "remove", "rm":
		var name string
		logs, yes := false, false
		for _, o := range opts {
			switch {
			case o == "--logs":
				logs = true
			case o == "--yes" || o == "-y":
				yes = true
			case name == "" && !strings.HasPrefix(o, "--"):
				name = o
			default:
				fmt.Fprint(os.Stderr, profileUsage)
				return 1
			}
		}
		p := findProfile(configRoot(), name)
		if p == "" {
			return fail(fmt.Errorf("there's no profile called %s", name))
		}
		if logs && !yes {
			fmt.Printf("This deletes %s's settings AND its logs (%s), which can't be undone.\nType the profile's name to go ahead: ", p, profileLogDir(p))
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			if strings.TrimSpace(line) != p {
				fmt.Println("Nothing was deleted.")
				return 1
			}
		}
		if err := deleteProfile(p, logs); err != nil {
			return fail(err)
		}
		if logs {
			fmt.Printf("Deleted the profile %s and its logs.\n", p)
		} else {
			fmt.Printf("Deleted the profile %s. Its logs are still in %s.\n", p, profileLogDir(p))
		}
		return 0
	case "network", "networks":
		return profileNetwork(opts)
	case "help", "--help", "-h":
		fmt.Print(profileUsage)
		return 0
	}
	fmt.Fprint(os.Stderr, profileUsage)
	return 1
}

// profileNetwork is `profile network [list | add | forget] [NAME]`.
func profileNetwork(opts []string) int {
	action := "list"
	if len(opts) > 0 {
		action, opts = opts[0], opts[1:]
	}
	if len(opts) > 1 {
		fmt.Fprint(os.Stderr, profileUsage)
		return 1
	}
	name := activeProfile()
	if len(opts) == 1 {
		if name = findProfile(configRoot(), opts[0]); name == "" {
			fmt.Fprintf(os.Stderr, "%s: there's no profile called %s\n", progName, opts[0])
			return 1
		}
	}
	switch action {
	case "list", "ls":
		cfg, _, err := LoadConfig(profileConfigPath(name))
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 1
		}
		nets := loadNetworks(cfg.LogDir)
		if len(nets) == 0 {
			fmt.Printf("%s doesn't remember a network yet: it learns the first one it's used on.\n", name)
			return 0
		}
		fmt.Printf("%s's networks (by the router's MAC address):\n", name)
		for _, n := range nets {
			fmt.Printf("  %s  since %s\n", networkText(n.Router, n.MAC, n.Wifi), time.Unix(n.Learned, 0).Format("2006-01-02 15:04"))
		}
		return 0
	case "add":
		n, err := addNetwork(name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 1
		}
		fmt.Printf("%s remembers this network: router %s (at most %d networks; the oldest goes first).\n", name, networkText(n.Router, n.MAC, n.Wifi), maxNetworks)
		return 0
	case "forget", "clear":
		if err := forgetNetworks(name); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
			return 1
		}
		fmt.Printf("%s's networks are forgotten: it learns the next one it's used on.\n", name)
		return 0
	}
	fmt.Fprint(os.Stderr, profileUsage)
	return 1
}

// profileNew makes a profile and readies its log folder.
func profileNew(name, from string) (string, error) {
	path, err := createProfile(name, from)
	if err != nil {
		return "", err
	}
	if cfg, _, err := LoadConfig(path); err == nil {
		if err := prepareProfile(cfg); err != nil {
			logWarn(err.Error())
		}
	}
	return path, nil
}

// profileUse makes a profile the active one and restarts the service, if
// it's running, so it monitors that profile. It refuses a profile whose
// settings have problems, as the service couldn't start with them.
func profileUse(name string) (string, bool, error) {
	p := findProfile(configRoot(), name)
	if p == "" {
		return "", false, fmt.Errorf("there's no profile called %s", name)
	}
	path := profileConfigPath(p)
	if p == defaultProfile && !fileExists(path) {
		if err := saveConfigSet(path, nil, true); err != nil {
			return "", false, err
		}
	}
	cfg, _, err := LoadConfig(path)
	if err != nil {
		return "", false, fmt.Errorf("%s's settings have problems, so it can't be monitored:\n%s", p, indent(err.Error()))
	}
	if err := prepareProfile(cfg); err != nil {
		logWarn(err.Error())
	}
	old := activeProfile()
	if err := setActiveProfile(p); err != nil {
		return "", false, err
	}
	logInfo("Active profile: " + p + " (was " + old + ")")
	if p == old || !profileServiceRunning() {
		return p, false, nil
	}
	if err := profileServiceStop(); err == nil {
		err = profileServiceStart()
		if err != nil {
			return p, false, fmt.Errorf("switched to %s, but the service didn't start again: %v", p, err)
		}
	} else {
		return p, false, fmt.Errorf("switched to %s, but the service didn't restart: %v", p, err)
	}
	return p, true, nil
}

// profileRename renames a profile, stopping the service around it when it's
// the active one (its log files are open).
func profileRename(oldName, newName string) error {
	src := findProfile(configRoot(), oldName)
	running := src != "" && src == activeProfile() && profileServiceRunning()
	if running {
		if err := profileServiceStop(); err != nil {
			return fmt.Errorf("the service didn't stop, so nothing was renamed: %v", err)
		}
	}
	err := renameProfile(oldName, newName)
	if running {
		if e := profileServiceStart(); e != nil && err == nil {
			err = fmt.Errorf("renamed, but the service didn't start again: %v", e)
		}
	}
	return err
}

// ---- the desktop apps ----

// profileView is POST /app/profile/view {"name": "..."}: which profile the
// window shows. Viewing needs no administrator; it doesn't change what's
// monitored.
func (a *app) profileView(rw http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
	if a.fixed {
		http.Error(rw, "profiles aren't used with --config", 400)
		return
	}
	name := ""
	if in.Name != "" {
		if name = findProfile(configRoot(), in.Name); name == "" {
			http.Error(rw, "there's no profile called "+in.Name, 404)
			return
		}
		if name == activeProfile() {
			name = ""
		}
	}
	a.viewProfile(name)
	writeJSON(rw, map[string]any{"ok": true, "profile": profileOf(a.path())})
}

// profileNative answers the page's native "profile" request: new, use,
// rename or delete. On a system install it runs `droptrace profile ...`
// through the admin prompt; in user mode it changes the files directly and
// restart restarts the monitor in the app.
func profileNative(a *app, in map[string]any, direct bool, asAdmin func(args ...string) (int, error), restart func() error) map[string]any {
	str := func(k string) string { s, _ := in[k].(string); return strings.TrimSpace(s) }
	out := map[string]any{}
	action, name := str("action"), str("name")
	var args []string
	var check error
	switch action {
	case "new":
		check = validProfileName(name)
		if check == nil && findProfile(configRoot(), name) != "" {
			check = fmt.Errorf("there's already a profile called %s", findProfile(configRoot(), name))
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
		check = validProfileName(str("to"))
		args = []string{"profile", "rename", name, str("to")}
	case "delete":
		args = []string{"profile", "delete", name}
		if b, _ := in["logs"].(bool); b {
			args = append(args, "--logs", "--yes")
		}
	case "remember": // the wrong-network banner: remember this network for name
		args = []string{"profile", "network", "add", name}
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
			_, err = profileNew(name, str("from"))
		case "use":
			_, _, err = profileUse(name)
			if err == nil && restart != nil {
				err = restart()
			}
		case "rename":
			wasActive := findProfile(configRoot(), name) == activeProfile()
			err = renameProfile(name, str("to"))
			if err == nil && wasActive && restart != nil {
				err = restart()
			}
		case "delete":
			b, _ := in["logs"].(bool)
			err = deleteProfile(name, b)
		case "remember":
			_, err = addNetwork(name)
		}
		if err != nil {
			out["error"] = err.Error()
			return out
		}
	} else {
		code, err := asAdmin(args...)
		switch {
		case errors.Is(err, errCancelled):
			out["cancelled"] = true
			return out
		case err != nil:
			out["error"] = err.Error()
			return out
		case code != 0:
			out["error"] = "That didn't work (code " + fmt.Sprint(code) + "). Try it from a terminal to see why: " + progName + " " + strings.Join(args, " ")
			return out
		}
	}
	// What the window shows next.
	switch action {
	case "new":
		a.viewProfile(findProfile(configRoot(), name))
	case "use", "delete", "remember":
		a.viewProfile("")
	case "rename":
		a.viewProfile(str("to"))
	}
	out["ok"], out["profile"], out["active"] = true, profileOf(a.path()), activeProfile()
	return out
}
