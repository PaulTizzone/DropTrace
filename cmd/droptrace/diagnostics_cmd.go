// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// `droptrace diagnostics` (#100): the Diagnostics tab from a terminal. list
// reads diagnostics.json; add, edit and delete hand the change to the
// service through its requests folder, as the desktop app does, and the
// service saves it and notes it in the raw log ("from the command line").

const diagnosticsUsage = `Usage: droptrace diagnostics [list [--json] | add OPTIONS | edit N OPTIONS | delete N [--yes]]

Your own record of what you tried and what was going on, shown on the fault
report as your account (never as a cause). Everything is optional but one
thing besides the date.

  --when "YYYY-MM-DD HH:MM"    when it happened (the logs' time zone; default now)
  --until "YYYY-MM-DD HH:MM"   when it ended, for a period
  --step ID                    a step tried (again for more): %s
  --steps-other TEXT           other steps, in your words
  --condition ID               a condition (again for more): %s
  --conditions-other TEXT      other conditions
  --affected ID                what was affected: %s
  --isp-reported               you reported it to the ISP
  --isp-ref TEXT               the ISP's reference or ticket number
  --line-test                  the ISP ran a line test
  --line-test-notes TEXT       its result, in your words
  --lights TEXT                what the lights on the NTD, NTU or modem showed
  --notes TEXT                 anything else

edit N changes only what's given: --step none, --condition none and an empty
TEXT ("") clear a part, and --until none ends a period. The service saves it:
it needs the service running, and the rights to its requests folder (root or
administrator, or the droptrace-logs group on Linux).
`

func diagIDs(list []analyser.DiagChoice) string {
	var ids []string
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	return strings.Join(ids, ", ")
}

func cmdDiagnostics(cfgPath string, opts []string) int {
	usage := fmt.Sprintf(diagnosticsUsage, diagIDs(analyser.DiagSteps), diagIDs(analyser.DiagConditions), diagIDs(analyser.DiagAffected))
	if len(opts) == 0 {
		opts = []string{"list"}
	}
	cfg := mustConfig(cfgPath)
	switch opts[0] {
	case "list":
		asJSON := false
		for _, o := range opts[1:] {
			if o != "--json" {
				fmt.Fprint(os.Stderr, usage)
				return 1
			}
			asJSON = true
		}
		return diagList(cfg, asJSON)
	case "add":
		e := &analyser.DiagEntry{}
		c := analyser.DiagChange{Op: "add", Entry: e}
		if err := diagFlags(&c, opts[1:], false); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n\n%s", about.Name, err, usage)
			return 1
		}
		return diagSend(cfg, c, "Added entry %d.\n")
	case "edit", "delete":
		if len(opts) < 2 {
			fmt.Fprint(os.Stderr, usage)
			return 1
		}
		id, err := strconv.Atoi(opts[1])
		if err != nil || id < 1 {
			fmt.Fprintf(os.Stderr, "%s: %q isn't an entry's number (droptrace diagnostics list shows them)\n", about.Name, opts[1])
			return 1
		}
		f, err := analyser.ReadDiagnostics(cfg.LogDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		var old *analyser.DiagEntry
		for i := range f.Entries {
			if f.Entries[i].ID == id {
				old = &f.Entries[i]
			}
		}
		if old == nil {
			fmt.Fprintf(os.Stderr, "%s: there's no entry %d\n", about.Name, id)
			return 1
		}
		if opts[0] == "delete" {
			yes := false
			for _, o := range opts[2:] {
				if o != "--yes" {
					fmt.Fprint(os.Stderr, usage)
					return 1
				}
				yes = true
			}
			if !yes && !diagAsk(fmt.Sprintf("Delete entry %d (%s): %s? [y/N] ", id, old.WhenText("2006-01-02 15:04"), old.Summary())) {
				fmt.Println("Nothing was deleted.")
				return 1
			}
			return diagSend(cfg, analyser.DiagChange{Op: "delete", ID: id}, "Deleted entry %d.\n")
		}
		e := *old
		e.Steps, e.Conditions = append([]string(nil), old.Steps...), append([]string(nil), old.Conditions...)
		c := analyser.DiagChange{Op: "edit", ID: id, Entry: &e}
		if err := diagFlags(&c, opts[2:], true); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n\n%s", about.Name, err, usage)
			return 1
		}
		return diagSend(cfg, c, "Saved entry %d.\n")
	case "help", "--help", "-h":
		fmt.Print(usage)
		return 0
	}
	fmt.Fprint(os.Stderr, usage)
	return 1
}

// diagFlags reads the options into c's entry. For an edit, a list given
// replaces the entry's (none empties it).
func diagFlags(c *analyser.DiagChange, opts []string, edit bool) error {
	e := c.Entry
	replaced := map[string]bool{}
	list := func(name string, to *[]string, v string) {
		if edit && !replaced[name] {
			*to, replaced[name] = nil, true
		}
		if v != "none" {
			*to = append(*to, v)
		}
	}
	for i := 0; i < len(opts); i++ {
		o := opts[i]
		name, val, hasVal := strings.Cut(o, "=")
		next := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 >= len(opts) {
				return "", fmt.Errorf("%s needs a value", name)
			}
			i++
			return opts[i], nil
		}
		var err error
		var v string
		switch name {
		case "--isp-reported":
			e.ISPReported = true
			continue
		case "--line-test":
			e.LineTest = true
			continue
		}
		if v, err = next(); err != nil {
			return err
		}
		switch name {
		case "--when":
			c.WhenAt = v
		case "--until":
			if v == "none" {
				e.Until = 0
			} else {
				c.UntilAt = v
			}
		case "--step":
			list(name, &e.Steps, v)
		case "--steps-other":
			e.StepsOther = v
		case "--condition":
			list(name, &e.Conditions, v)
		case "--conditions-other":
			e.ConditionsOther = v
		case "--affected":
			e.Affected = v
		case "--isp-ref":
			e.ISPRef = v
		case "--line-test-notes":
			e.LineTestNotes = v
		case "--lights":
			e.Lights = v
		case "--notes":
			e.Notes = v
		default:
			return fmt.Errorf("unknown option %q", o)
		}
	}
	// Checked here first, so a mistake is told before the service is asked.
	check := *e
	cc := *c
	cc.Entry = &check
	if err := cc.ResolveTimes(); err != nil {
		return err
	}
	_, err := analyser.CleanDiagEntry(check, time.Now())
	return err
}

// diagSend hands a change to the service and waits for its answer.
func diagSend(cfg *config.Config, c analyser.DiagChange, done string) int {
	dir := config.DiagRequestsDir()
	if dir == "" {
		fmt.Fprintf(os.Stderr, "%s: there's no service here to save the entry (the desktop app runs the monitor itself, or it runs in a terminal): add it in the desktop app's Diagnostics tab, or on the web page\n", about.Name)
		return 1
	}
	if _, fresh := engine.ReadStatus(cfg.LogDir); !fresh {
		fmt.Fprintf(os.Stderr, "%s: the monitor isn't running, so it can't save the entry: start it first\n", about.Name)
		return 1
	}
	rid, err := engine.RequestDiagnostics(dir, c, engine.DiagFromCommand)
	switch {
	case errors.Is(err, fs.ErrPermission):
		who := "as an administrator"
		if runtime.GOOS == "linux" {
			who = "with sudo, or as a member of the " + platform.LogGroupName + " group"
		}
		fmt.Fprintf(os.Stderr, "%s: you can't hand entries to the service: run it %s (with LOGS_READABLE_BY=admins, only administrators can)\n", about.Name, who)
		return 1
	case err != nil:
		fmt.Fprintf(os.Stderr, "%s: couldn't hand the entry to the service: %v\n", about.Name, err)
		return 1
	}
	id, err := engine.WaitDiagnostics(cfg.LogDir, rid, 8*time.Second)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	fmt.Printf(done, id)
	return 0
}

func diagList(cfg *config.Config, asJSON bool) int {
	f, err := analyser.ReadDiagnostics(cfg.LogDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	if asJSON {
		b, _ := json.MarshalIndent(f.Entries, "", "  ")
		if f.Entries == nil {
			b = []byte("[]")
		}
		fmt.Println(string(b))
		return 0
	}
	if len(f.Entries) == 0 {
		fmt.Println("No Diagnostics entries yet. Add one: droptrace diagnostics add --notes \"...\" (droptrace diagnostics help)")
		return 0
	}
	for i, e := range f.Entries {
		if i > 0 {
			fmt.Println()
		}
		latest := ""
		if i == 0 {
			latest = "  (latest)"
		}
		fmt.Printf("%d. %s%s\n", e.ID, e.WhenText("Mon 2 Jan 2006 15:04"), latest)
		for _, p := range e.DiagParts() {
			fmt.Printf("   %s: %s\n", p[0], strings.ReplaceAll(p[1], "\n", "\n     "))
		}
		meta := "   Added " + time.Unix(e.Added, 0).Format("2006-01-02 15:04")
		if e.Edited != 0 {
			meta += ", edited " + time.Unix(e.Edited, 0).Format("2006-01-02 15:04")
		}
		fmt.Println(meta)
	}
	return 0
}

// diagAsk asks at the terminal; with none, the answer is no and it says to
// add --yes.
func diagAsk(question string) bool {
	in, out, closeIt, ok := platform.OpenTerminal()
	if !ok {
		fmt.Println("There's no terminal to ask on: add --yes to delete without asking.")
		return false
	}
	defer closeIt()
	fmt.Fprint(out, question)
	line, _ := bufio.NewReader(in).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}
