// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// `droptrace diagnostics` (#100): the Diagnostics tab from a terminal. list
// reads diagnostics.json; add, edit, upgrade and delete hand the change to the
// service through its requests folder, as the desktop app does, and the
// service saves it and notes it in the raw log ("from the command line").

const diagnosticsUsage = `Usage: droptrace diagnostics [list [--json] | add OPTIONS | edit N OPTIONS | upgrade N [OPTIONS] [--yes] | photo N FILE [--caption TEXT] | delete N [--yes]]

Your own record of what you tried and what was going on, shown on the fault
report as your account (never as a cause). Everything is optional but one
thing besides the date.

  --when "YYYY-MM-DD HH:MM"    when it happened (the logs' time zone; default now)
  --until "YYYY-MM-DD HH:MM"   when it ended, for a period
  --by ID                      who did it: me (the default) or technician
  --device ID                  a step tried, or the technician's work: which
                               device (again for another step)
  --event ID                   and what was done to it, or what happened to it
  --event-note TEXT            a note on that step (optional)
  --device-other TEXT          a device in your own words, instead of --device
  --event-other TEXT           an event in your own words, instead of --event
                               (with no device: a step all in your own words)
  --condition ID               a condition (again for more): %s
  --conditions-other TEXT      other conditions
  --isp-reported               you reported it to the ISP
  --isp-ref TEXT               the ISP's reference or ticket number
  --line-test                  a line test was run
  --line-test-notes TEXT       who ran it and what it found, in your words
  --indicators TEXT            indicator status: what the lights or screens showed
  --notes TEXT                 anything else
  --compare yes|no             show what was measured before and since it, up to
                               a week each side, here and in the fault report
  --photo FILE                 add: a photo (JPEG or PNG, up to 10 MB)
  --caption TEXT               add: the photo's caption

Devices, and the events that go with each (--event-other goes with any):
%s
For example: --device router --event restarted --device cable --event replaced

edit N changes only what's given: a --device replaces every step, --device
none and --condition none clear them, an empty TEXT ("") clears a part, and
--until none ends a period. With edit:
  --remove-photo K             take photo K off (list shows their numbers)
  --photo-caption K TEXT       change photo K's caption

upgrade N brings an entry from an older DropTrace (list marks them) into the
current layout. It shows the entry as it is and as it would be, with any
options given applied as in an edit, and asks before saving it.

photo N FILE adds a photo to entry N (FILE "-" reads it from what's piped
in, as with docker exec -i): up to 4 an entry, 500 MB in all. The
service keeps a copy without EXIF (no location, no camera details), at most
2048 pixels across.

The service saves it: it needs the service running, and the rights to its
requests folder (root or administrator, or the droptrace-logs group on Linux).
`

func diagIDs(list []analyser.DiagChoice) string {
	var ids []string
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	return strings.Join(ids, ", ")
}

// diagDeviceHelp lists each device's ID and its events' IDs.
func diagDeviceHelp() string {
	var b strings.Builder
	for _, d := range analyser.DiagDevices {
		if len(d.Events) > 0 {
			fmt.Fprintf(&b, "  %-14s%s\n", d.ID, wrapIDs(d.Events, 62, "                "))
		}
	}
	return b.String()
}

// wrapIDs joins IDs with commas, over lines of up to width characters.
func wrapIDs(ids []string, width int, indent string) string {
	out, line := "", ""
	for i, id := range ids {
		if i < len(ids)-1 {
			id += ","
		}
		if line != "" && len(line)+1+len(id) > width {
			out += line + "\n" + indent
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += id
	}
	return out + line
}

func cmdDiagnostics(cfgPath string, opts []string) int {
	usage := fmt.Sprintf(diagnosticsUsage, diagIDs(analyser.DiagConditions), diagDeviceHelp())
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
	case "photo":
		if len(opts) < 3 {
			fmt.Fprint(os.Stderr, usage)
			return 1
		}
		id, err := strconv.Atoi(opts[1])
		if err != nil || id < 1 {
			fmt.Fprintf(os.Stderr, "%s: %q isn't an entry's number (droptrace diagnostics list shows them)\n", about.Name, opts[1])
			return 1
		}
		c := analyser.DiagChange{Op: "photo", ID: id}
		rest := opts[3:]
		switch {
		case len(rest) == 2 && rest[0] == "--caption":
			c.Caption = rest[1]
		case len(rest) == 1 && strings.HasPrefix(rest[0], "--caption="):
			c.Caption = strings.TrimPrefix(rest[0], "--caption=")
		case len(rest) != 0:
			fmt.Fprint(os.Stderr, usage)
			return 1
		}
		if c.Photo, err = diagReadPhoto(opts[2]); err == nil {
			_, err = analyser.CleanCaption(c.Caption)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		return diagSend(cfg, c, "Added the photo to entry %d.\n")
	case "edit", "delete", "upgrade":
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
		upgrade := opts[0] == "upgrade"
		switch {
		case old.Old() && !upgrade:
			fmt.Fprintf(os.Stderr, "%s: entry %d is from an older DropTrace: droptrace diagnostics upgrade %d changes it and brings it up to date\n", about.Name, id, id)
			return 1
		case !old.Old() && upgrade:
			fmt.Printf("Entry %d is already up to date.\n", id)
			return 0
		}
		e := analyser.UpgradeDiag(*old) // as it is, when it's up to date
		e.Conditions = append([]string(nil), old.Conditions...)
		e.Photos = append([]analyser.DiagPhoto(nil), old.Photos...)
		c := analyser.DiagChange{Op: opts[0], ID: id, Entry: &e}
		given, yes := opts[2:], false
		if upgrade {
			given = nil
			for _, o := range opts[2:] {
				if o == "--yes" {
					yes = true
				} else {
					given = append(given, o)
				}
			}
		}
		if err := diagFlags(&c, given, true); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n\n%s", about.Name, err, usage)
			return 1
		}
		if upgrade {
			fmt.Printf("Entry %d as it is:\n", id)
			diagPrint(cfg, *old)
			fmt.Println("\nAs it would be:")
			diagPrint(cfg, e)
			fmt.Println()
			if !yes && !diagAsk("Save it like this? To change it first, answer n and add options (droptrace diagnostics help). [y/N] ") {
				fmt.Println("Nothing was changed.")
				return 1
			}
			return diagSend(cfg, c, "Upgraded entry %d.\n")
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
	removed := map[int]bool{}
	photoNum := func(v string) (int, error) {
		k, err := strconv.Atoi(v)
		if err != nil || k < 1 || k > len(e.Photos) {
			return 0, fmt.Errorf("%q isn't one of the entry's photos (it has %d)", v, len(e.Photos))
		}
		return k, nil
	}
	// row is the step a --device, --event or note belongs to: a new one for
	// each device, and for an event when the last step already has one.
	started := false
	newRow := func() *analyser.DiagTried {
		if !started {
			e.Tried, started = nil, true
		}
		e.Tried = append(e.Tried, analyser.DiagTried{})
		return &e.Tried[len(e.Tried)-1]
	}
	lastRow := func() *analyser.DiagTried {
		if !started || len(e.Tried) == 0 {
			return nil
		}
		return &e.Tried[len(e.Tried)-1]
	}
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
		case "--by":
			e.By = v
		case "--device":
			if v == "none" {
				e.Tried, started = nil, true
			} else {
				newRow().Device = v
			}
		case "--device-other":
			r := newRow()
			r.Device, r.DeviceOther = "other", v
		case "--event":
			r := lastRow()
			if r == nil || r.Event != "" {
				return errors.New("--event goes after its --device or --device-other")
			}
			r.Event = v
		case "--event-other":
			r := lastRow()
			if r == nil || r.Event != "" { // a step all in their own words
				r = newRow()
				r.Device = "other"
			}
			r.Event, r.EventOther = "other", v
		case "--event-note":
			r := lastRow()
			if r == nil || r.Event == "" {
				return errors.New("--event-note goes after its --event")
			}
			r.Note = v
		case "--condition":
			list(name, &e.Conditions, v)
		case "--conditions-other":
			e.ConditionsOther = v
		case "--isp-ref":
			e.ISPRef = v
		case "--line-test-notes":
			e.LineTestNotes = v
		case "--indicators":
			e.Indicators = v
		case "--notes":
			e.Notes = v
		case "--compare":
			if v != "yes" && v != "no" {
				return errors.New("--compare takes yes or no")
			}
			e.Compare = v == "yes"
		case "--photo":
			if edit || c.Photo != nil {
				return errors.New("--photo adds one photo to a new entry: add more with droptrace diagnostics photo N FILE")
			}
			if c.Photo, err = diagReadPhoto(v); err != nil {
				return err
			}
		case "--caption":
			if edit {
				return errors.New("with edit, a photo's caption is --photo-caption K TEXT")
			}
			c.Caption = v
		case "--remove-photo":
			if !edit {
				return errors.New("--remove-photo goes with edit")
			}
			k, err := photoNum(v)
			if err != nil {
				return err
			}
			removed[k] = true
		case "--photo-caption":
			if !edit {
				return errors.New("--photo-caption goes with edit")
			}
			k, err := photoNum(v)
			if err != nil {
				return err
			}
			if i+1 >= len(opts) {
				return errors.New("--photo-caption needs the photo's number and its caption")
			}
			i++
			e.Photos[k-1].Caption = opts[i]
		default:
			return fmt.Errorf("unknown option %q", o)
		}
	}
	if len(removed) > 0 {
		var keep []analyser.DiagPhoto
		for k, p := range e.Photos {
			if !removed[k+1] {
				keep = append(keep, p)
			}
		}
		e.Photos = keep
	}
	if c.Caption != "" && c.Photo == nil {
		return errors.New("--caption is for the photo given with --photo")
	}
	// Checked here first, so a mistake is told before the service is asked.
	check := *e
	cc := *c
	cc.Entry = &check
	if err := cc.ResolveTimes(); err != nil {
		return err
	}
	if c.Photo != nil {
		if _, err := analyser.CleanCaption(c.Caption); err != nil {
			return err
		}
		check.Photos = []analyser.DiagPhoto{{SHA256: strings.Repeat("0", 64)}} // it isn't empty
	}
	_, err := analyser.CleanDiagEntry(check, time.Now())
	return err
}

// diagReadPhoto reads a photo to send, from a file or "-" (what's piped in:
// docker exec -i): within the size the service takes.
func diagReadPhoto(path string) ([]byte, error) {
	var f io.Reader = os.Stdin
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		f = file
	}
	b, err := io.ReadAll(io.LimitReader(f, analyser.DiagPhotoMaxUpload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > analyser.DiagPhotoMaxUpload {
		return nil, fmt.Errorf("%s is more than %s: make it smaller first", path, human.Bytes(analyser.DiagPhotoMaxUpload))
	}
	return b, nil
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
	old := 0
	for i, e := range f.Entries {
		if i > 0 {
			fmt.Println()
		}
		note := ""
		if i == 0 {
			note = "  (latest)"
		}
		if e.Old() {
			note += "  (can be upgraded)"
			old++
		}
		fmt.Printf("%d. %s%s\n", e.ID, e.WhenText("Mon 2 Jan 2006 15:04"), note)
		diagPrint(cfg, e)
		if e.Compare {
			diagPrintSides(cfg, e)
		}
		meta := "   Added " + time.Unix(e.Added, 0).Format("2006-01-02 15:04")
		if e.Edited != 0 {
			meta += ", edited " + time.Unix(e.Edited, 0).Format("2006-01-02 15:04")
		}
		fmt.Println(meta)
	}
	if old > 0 {
		s := "1 entry"
		if old > 1 {
			s = fmt.Sprintf("%d entries", old)
		}
		fmt.Printf("\n%s from an older DropTrace can be upgraded, one at a time: droptrace diagnostics upgrade N\n", s)
	}
	return 0
}

// diagPrint prints what an entry says.
func diagPrint(cfg *config.Config, e analyser.DiagEntry) {
	for _, p := range e.DiagParts() {
		fmt.Printf("   %s: %s\n", p[0], strings.ReplaceAll(p[1], "\n", "\n     "))
	}
	for k, p := range e.Photos {
		text := p.Caption
		if text == "" {
			text = "(no caption)"
		}
		fmt.Printf("   Photo %d: %s\n     %s\n", k+1, text, analyser.DiagPhotoPath(cfg.LogDir, p.SHA256))
	}
}

// diagPrintSides prints what was measured either side of an entry (#138).
func diagPrintSides(cfg *config.Config, e analyser.DiagEntry) {
	b := analyser.MeasureBeforeSince(cfg, &logstore.Store{Dir: cfg.LogDir}, e, time.Now(), nil)
	if b == nil {
		fmt.Printf("   %s: shown from %s\n", analyser.BeforeSinceHeading, analyser.BeforeSinceReady(e).Format("2006-01-02 15:04"))
		return
	}
	fmt.Printf("   %s:\n", analyser.BeforeSinceHeading)
	for _, r := range b.Rows() {
		fmt.Printf("     %-30s%-40s%s\n", r[0], r[1], r[2])
	}
	fmt.Println("     " + b.Note())
}

// diagAsk asks at the terminal; with none, the answer is no and it says to
// add --yes.
func diagAsk(question string) bool {
	in, out, closeIt, ok := platform.OpenTerminal()
	if !ok {
		fmt.Println("There's no terminal to ask on: add --yes to go ahead without asking.")
		return false
	}
	defer closeIt()
	fmt.Fprint(out, question)
	line, _ := bufio.NewReader(in).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}
