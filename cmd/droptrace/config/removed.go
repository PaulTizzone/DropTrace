// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"sort"
	"strings"
)

// Clearing removed settings (#107) takes out what DropTrace wrote around them
// too (#134): the help above each, and a section's heading once nothing is
// left under it. Only text DropTrace wrote itself goes, matched word for word:
// the person's own comments stay.

// removedHelp is the help the releases wrote above each removed setting, as
// it was in the file (without its "# ").
var removedHelp = map[string]string{
	"WEBHOOK_SEVERITY": "Webhook alerts for events of this severity or worse: info, low, medium, high,\n" +
		"critical, or off. Alerts that can't be sent during a dropout go when it ends.",
	"WEBHOOK_FORMAT": "auto (worked out from the URL), discord, slack, ntfy, gotify or json.",
	"WEBHOOK_URL": "Where to send webhook alerts (WEBHOOK_SEVERITY and WEBHOOK_FORMAT are in\n" +
		"events.conf). Empty turns them off. Works with Discord, Slack, ntfy, Gotify, or\n" +
		"any service that accepts a JSON POST. The URL is usually the secret itself.",
	"EVENT_WRONG_NETWORK": "With two or more profiles: the router (by its MAC address) isn't one this profile has been used on.",
	"STEP_RESTARTED": "The date you restarted the modem and router (YYYY-MM-DD, not after today),\n" +
		"or empty. Each step's date goes in the fault report as your own account, so\n" +
		"the ISP's help desk can see it's done.",
	"STEP_OTHER_CABLE": "The date you tried another cable, or empty.",
	"STEP_WIRED":       "The date you plugged a computer straight into the router with a cable, or empty.",
	"STEP_NBN_LIGHTS":  "The date you checked the lights on the NBN connection box (or modem), or empty.",
	"STEP_DEVICES_OFF": "The date you turned off or disconnected the other devices on the network, or empty.",
	"STEPS_OTHER":      "Anything else you've tried, in your own words, with when.",
}

// removedSections are the headings DropTrace wrote over removed settings.
var removedSections = []string{"Steps already taken", "Alerts"}

// removedNotes are the removed settings that held the person's own dates and
// words, with what each was: they're shown before they're taken out.
var removedNotes = []struct{ key, label string }{
	{"STEP_RESTARTED", "Restarted the modem and router"},
	{"STEP_OTHER_CABLE", "Tried another cable"},
	{"STEP_WIRED", "Plugged a computer straight into the router"},
	{"STEP_NBN_LIGHTS", "Checked the lights on the NBN connection box (or modem)"},
	{"STEP_DEVICES_OFF", "Turned off the other devices on the network"},
	{"STEPS_OTHER", "Other steps"},
}

// RemovedNote is a removed setting that still holds the person's own words.
type RemovedNote struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// RemovedNotes lists the removed settings in the files that hold the
// person's own dates and words, for them to see before they go.
func (set *configSet) RemovedNotes() []RemovedNote {
	var out []RemovedNote
	for _, n := range removedNotes {
		for _, name := range ConfigFileNames {
			for _, l := range strings.Split(set.Text[name], "\n") {
				if k, v, ok := parseConfigLine(l); ok && k == n.key && v != "" {
					out = append(out, RemovedNote{k, n.label, v})
				}
			}
		}
	}
	return out
}

// RemovedNotes is RemovedNotes for the config files beside path.
func RemovedNotes(path string) []RemovedNote {
	set, err := ReadConfigSet(path)
	if err != nil {
		return nil
	}
	return set.RemovedNotes()
}

// sectionLine is a section's heading as DefaultConfigText writes it.
func sectionLine(section string) string {
	return "# ---- " + section + " " + strings.Repeat("-", max(0, 60-len(section)))
}

// dropRemovedHelp takes out the help and headings DropTrace wrote for
// settings it no longer has and that have no line left in text.
func dropRemovedHelp(text string) string {
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	blank := func(i int) bool { return i < 0 || i >= len(lines) || strings.TrimSpace(lines[i]) == "" }
	// cut takes out n lines at i, and the blank line above when there's one below too.
	cut := func(i, n int) {
		if i > 0 && blank(i-1) && blank(i+n) {
			i, n = i-1, n+1
		}
		lines = append(lines[:i:i], lines[i+n:]...)
	}
	keys := make([]string, 0, len(removedHelp))
	for k := range removedHelp {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if hasKeyLine(text, k) {
			continue
		}
		help := strings.Split(removedHelp[k], "\n")
		for i := 0; i+len(help) <= len(lines); i++ {
			same := true
			for j, h := range help {
				same = same && strings.TrimRight(lines[i+j], " \t") == "# "+h
			}
			if same {
				cut(i, len(help))
				break
			}
		}
	}
	for _, s := range removedSections {
		for i := range lines {
			if strings.TrimRight(lines[i], " \t") != sectionLine(s) {
				continue
			}
			next := i + 1
			for next < len(lines) && blank(next) {
				next++
			}
			if next == len(lines) || strings.HasPrefix(lines[next], "# ---- ") {
				cut(i, 1)
			}
			break
		}
	}
	return strings.Join(lines, nl)
}
