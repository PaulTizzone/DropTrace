// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || windows

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// The settings helper's work (#80, dev-docs/design/web-page.md): it applies
// what was saved on the web page. It runs as root (Linux: systemd's
// droptrace-settings.service, confined to DropTrace's folders) or SYSTEM
// with a write-restricted token (Windows: the droptrace-settings service).
// It trusts nothing in a request: the service that wrote it faces the
// network. Every request is checked again here, against the files as they
// are now, and only files it works out itself are written.

// processWebSaves takes every waiting request, applies each that passes,
// answers each, and then restarts the service if a change needs it. It
// says whether there were any.
func processWebSaves(cfgPath string) bool {
	reqs, bad := system.TakeWebSaveRequests(time.Now())
	for _, b := range bad {
		platform.LogWarn("A save from the web page was refused: " + b)
	}
	if len(reqs) == 0 {
		return len(bad) > 0
	}
	active := webSaveActivePath(cfgPath)
	why := webSaveRefusal(active)
	restart := false
	for _, req := range reqs {
		res := system.WebSaveResult{ID: req.ID}
		switch {
		case why != "":
			res.Error = why
		case req.Kind == system.WebSaveSettings:
			webSaveSettings(active, req, &res)
		case req.Kind == system.WebSaveProfile:
			webSaveProfile(active, req, &res)
		case req.Kind == system.WebSaveMFA:
			webSaveMFA(active, req, &res)
		}
		if res.OK && res.Restart {
			restart = true
		}
		if err := system.AnswerWebSave(res); err != nil {
			platform.LogWarn("The web page's save was done, but its answer couldn't be written: " + err.Error())
		}
	}
	if restart {
		time.Sleep(2 * time.Second) // the service passes the answer on first
		restartAfterSave(webSaveActivePath(cfgPath))
	}
	return true
}

// webSaveActivePath is the monitored profile's droptrace.conf (or the one
// the service was given with --config).
func webSaveActivePath(cfgPath string) string {
	if config.CfgExplicit {
		return cfgPath
	}
	return config.DefaultConfigPath()
}

// webSaveRefusal says why the web page may not save at all right now, from
// the monitored profile's settings, or "".
func webSaveRefusal(active string) string {
	cfg, _, err := config.LoadConfig(active)
	if cfg == nil || err != nil {
		return "the settings have problems: fix them on the computer itself"
	}
	return cfg.WebSaveOff()
}

// webSaveSettings saves changes to the monitored profile's settings, after
// the fences (config.WebSaveCheck) and the config's own checks.
func webSaveSettings(active string, req system.WebSaveRequest, res *system.WebSaveResult) {
	if want := config.ProfileOf(active); config.CfgExplicit && req.Profile != "" || !config.CfgExplicit && req.Profile != want {
		res.Error = "only the monitored profile's settings can be saved from the web page"
		return
	}
	changes := map[string]string{}
	for k, v := range req.Changes {
		if config.IsChangeKey(k) {
			changes[k] = v
		}
	}
	if len(changes) == 0 {
		res.OK = true
		return
	}
	vals, _, _ := config.FileValues(active)
	if bad := config.WebSaveCheck(changes, vals); len(bad) > 0 {
		res.Errors = bad
		return
	}
	switch saveSettings(active, changes, config.ChangeWeb, req.By) {
	case web.ApplyOK:
		res.OK, res.Restart = true, true
	case web.ApplyInvalid:
		res.Error = "the settings have problems, so nothing was saved"
	default:
		res.Error = "the settings couldn't be written (see the system log)"
	}
}

// webSaveMFA saves two-step sign-in's secret and recovery codes (#109): set
// up, new recovery codes, or off. The service asked for the password and a
// code first; this checks only what's saved: a secret and codes that parse,
// or both empty, and never codes without a secret.
func webSaveMFA(active string, req system.WebSaveRequest, res *system.WebSaveResult) {
	if want := config.ProfileOf(active); config.CfgExplicit && req.Profile != "" || !config.CfgExplicit && req.Profile != want {
		res.Error = "only the monitored profile's sign-in can be changed from the web page"
		return
	}
	changes := map[string]string{}
	for _, k := range []string{"WEB_TOTP_SECRET", "WEB_RECOVERY_CODES"} {
		if v, ok := req.Changes[k]; ok {
			changes[k] = strings.TrimSpace(v)
		}
	}
	if len(changes) != len(req.Changes) || len(changes) == 0 {
		res.Error = "a two-step sign-in save can change only its secret and recovery codes"
		return
	}
	vals, _, _ := config.FileValues(active)
	secret, hasSecret := changes["WEB_TOTP_SECRET"]
	if !hasSecret {
		secret = strings.TrimSpace(vals["WEB_TOTP_SECRET"])
	}
	codes, hasCodes := changes["WEB_RECOVERY_CODES"]
	switch {
	case secret == "" && (!hasCodes || codes != ""):
		res.Error = "two-step sign-in isn't set up, so it has no recovery codes"
		return
	case secret != "":
		if _, err := config.ParseTOTPSecret(secret); err != nil {
			res.Errors = map[string]string{"WEB_TOTP_SECRET": err.Error()}
			return
		}
		if _, err := config.ParseRecoveryCodes(codes); err != nil {
			res.Errors = map[string]string{"WEB_RECOVERY_CODES": err.Error()}
			return
		}
	}
	switch saveSettings(active, changes, config.ChangeWeb, req.By) {
	case web.ApplyOK:
		res.OK, res.Restart = true, true
	case web.ApplyInvalid:
		res.Error = "the settings have problems, so nothing was saved"
	default:
		res.Error = "the settings couldn't be written (see the system log)"
	}
}

// webSaveProfile makes, renames, deletes or monitors a profile. From the web
// page: never the monitored profile's rename (the service would stop while
// the page waits), a delete never takes the logs (evidence), and never
// monitoring a profile whose page couldn't save, which would leave the page
// no way back (#87). So a profile made with the standard settings keeps the
// monitored profile's web page settings and login (active).
func webSaveProfile(active string, req system.WebSaveRequest, res *system.WebSaveResult) {
	if config.CfgExplicit {
		res.Error = "profiles aren't used with --config"
		return
	}
	var err error
	what := ""
	switch req.Action {
	case "new":
		from := ""
		if req.Profile != "" {
			if from = config.FindProfile(config.ConfigRoot(), req.Profile); from == "" {
				err = fmt.Errorf("there's no profile called %s to copy", req.Profile)
				break
			}
		}
		var made string
		if made, err = system.ProfileNew(req.Name, from); err == nil && from == "" {
			err = keepWebPage(active, made, req.By)
		}
		what = "made " + req.Name
	case "rename":
		if p := config.FindProfile(config.ConfigRoot(), req.Name); p != "" && p == config.ActiveProfile() {
			err = fmt.Errorf("%s is being monitored: rename it on the computer itself, or monitor another profile first", p)
			break
		}
		err = system.ProfileRename(req.Name, req.NewName)
		what = "renamed " + req.Name + " to " + req.NewName
	case "delete":
		err = system.DeleteProfile(req.Name, false) // its logs stay: they're evidence
		what = "deleted " + req.Name + " (its logs kept)"
	case "use":
		if err = webPageStays(req.Name); err != nil {
			break
		}
		var p, old string
		p, old, err = system.ProfileUseLater(req.Name)
		res.Restart = err == nil && p != old
		what = "now monitoring " + p
	default:
		err = fmt.Errorf("can't %q a profile", req.Action)
	}
	if err != nil {
		res.Error = err.Error()
		return
	}
	res.OK = true
	platform.LogInfo("Profiles: " + what + ", from the web page by " + req.By)
}

// webPageStays refuses monitoring a profile from the web page when that
// profile's page couldn't save: it would close this page, or leave it
// read-only, with no way back from it (#87).
func webPageStays(name string) error {
	p := config.FindProfile(config.ConfigRoot(), name)
	if p == "" {
		return nil // ProfileUseLater says there's none
	}
	cfg, _, err := config.LoadConfig(config.ProfileConfigPath(p))
	if cfg == nil || err != nil {
		return fmt.Errorf("%s's settings have problems: fix them on the computer itself", p)
	}
	if why := cfg.WebSaveOff(); why != "" {
		return fmt.Errorf("%s can't be monitored from the web page: on it, %s, so you couldn't come back from here. Use the computer itself: %s profile use %s", p, why, about.Name, p)
	}
	return nil
}

// keepWebPage gives a profile just made with the standard settings the
// monitored profile's web page settings and login (#87), so the web page can
// monitor it and come back. It's saved as any save from the web page is.
func keepWebPage(active, made, by string) error {
	vals, _, _ := config.FileValues(active)
	keep := map[string]string{}
	for _, k := range config.WebPageKeys {
		if v, ok := vals[k]; ok && v != config.SettingDefault(k) {
			keep[k] = v
		}
	}
	if len(keep) == 0 {
		return nil
	}
	if saveSettings(made, keep, config.ChangeWeb, by) != web.ApplyOK {
		return fmt.Errorf("the profile was made, but its web page settings couldn't be saved: monitor it only from the computer itself")
	}
	return nil
}
