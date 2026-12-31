// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Settings as DT_ environment variables, to copy into docker-compose.yml
// (#176). A container can't save its own settings: they come from its
// environment, and /config is read-only. So its web page's Settings page
// works out which lines to add, replace or remove, and the person does it.
// Secrets are never in them, only the name to put in .env.

// EnvLine is one environment variable to change. The texts are empty when
// it's to be removed.
type EnvLine struct {
	Name    string `json:"name"`             // DT_KEEP_DAYS
	Action  string `json:"action"`           // add, replace (the container has it already) or remove
	Value   string `json:"value"`            // for a form with a name and a value
	Compose string `json:"compose"`          // a line of docker-compose.yml's environment:
	Run     string `json:"run"`              // an option for docker run
	Secret  bool   `json:"secret,omitempty"` // its value isn't here: it goes in .env
	Dotenv  string `json:"dotenv,omitempty"` // a secret's name in .env
}

// RunningChanges is what the page's values change from the settings the
// monitor is running with (files and environment together), and all of them
// to check. Secrets sent by the page are ignored.
func (c *Config) RunningChanges(values map[string]string) (changes, check map[string]string) {
	own := map[string]string{}
	for k, v := range values {
		if !IsSecretKey(k) {
			own[k] = v
		}
	}
	changes = SettingsChanges(c.Raw, own, false)
	return changes, MergeValues(c.Raw, changes)
}

// EnvLines are the environment variables that make changes, in the settings'
// order. files are the config files' own values, which apply when a
// variable is removed.
func (c *Config) EnvLines(changes, files map[string]string) []EnvLine {
	env := map[string]bool{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k, ok := strings.CutPrefix(strings.ToUpper(k), platform.EnvPrefix); ok {
			env[k] = true
		}
	}
	var keys, own []string
	for _, d := range SettingDefs {
		if _, ok := changes[d.Key]; ok && !IsSecretKey(d.Key) {
			keys = append(keys, d.Key)
		}
	}
	for k := range changes {
		if !HasDefault(k) && !IsSecretKey(k) {
			own = append(own, k)
		}
	}
	sortOwnKeys(own)
	var out []EnvLine
	for _, k := range append(keys, own...) {
		v := changes[k]
		without, ok := files[k]
		if !ok {
			without = SettingDefault(k)
		}
		l := EnvLine{Name: platform.EnvPrefix + k, Action: "add"}
		if env[k] {
			l.Action = "replace"
		}
		if v == without && env[k] {
			l.Action = "remove"
		} else {
			l.Value = v
			l.Compose = l.Name + ": " + composeQuote(v)
			l.Run = "-e " + l.Name + "=" + shellQuote(v)
		}
		out = append(out, l)
	}
	return append(out, c.secretLines(changes, env)...)
}

// secretLines are the alert channels' secrets that go with changes: the one
// a new channel (or one of another type) needs, and those it no longer uses.
func (c *Config) secretLines(changes map[string]string, env map[string]bool) []EnvLine {
	all := MergeValues(c.Raw, changes)
	var out []EnvLine
	for n := 1; n <= MaxAlertChannels; n++ {
		touched := false
		for k := range changes {
			touched = touched || strings.HasPrefix(k, AlertKey(n, ""))
		}
		if !touched {
			continue
		}
		get := func(f string) string { return strings.TrimSpace(all[AlertKey(n, f)]) }
		_, typeChanged := changes[AlertKey(n, "TYPE")]
		uses := map[string]bool{} // secret field -> needed
		switch t := get("TYPE"); {
		case t == "":
		case t == "email":
			if get("SMTP_USER") != "" {
				uses["PASSWORD"] = true
			}
		default:
			uses["URL"] = true
			if t == "ntfy" || t == "gotify" {
				uses["TOKEN"] = false // optional
			}
		}
		for _, f := range []string{"URL", "TOKEN", "PASSWORD"} {
			k := AlertKey(n, f)
			needed, used := uses[f]
			l := EnvLine{Name: platform.EnvPrefix + k, Secret: true, Dotenv: "DROPTRACE_" + k}
			switch {
			case !used && env[k]:
				l.Action = "remove"
			case needed && (typeChanged || get(f) == ""):
				l.Action = "add"
				if env[k] {
					l.Action = "replace"
				}
				l.Compose = fmt.Sprintf("%s: \"${%s}\"", l.Name, l.Dotenv)
				l.Run = "-e " + l.Name // docker run takes the value from the shell's own
			default:
				continue
			}
			out = append(out, l)
		}
	}
	return out
}

// shellQuote writes a value as one word for a POSIX shell.
func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(cleanValue(v), "'", `'\''`) + "'"
}
