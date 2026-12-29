// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"
)

// A Diagnostics entry's layout: which fields it has, and which choices. Each
// entry stores its own (#131), and every release reads every layout and can
// bring an entry of any age up to the current one, unlike the program's other
// formats before v1.0.
//
// A layout is never changed once released, and nothing here is ever taken
// out: old entries are shown in their own words until the person has checked
// each one's upgrade. A new layout adds its fields to DiagEntry, one to
// DiagLayout, and its step to diagUpgrades.
//
//	1 (v0.7.1-beta to v0.9.0-beta; entries with none): Steps, StepsOther,
//	  Affected and Lights
//	2 (from v0.10.0-beta): By, Tried, a row for each device and event, and
//	  Indicators; the line test no longer says the ISP ran it

// DiagLayout is the layout new entries are saved in.
const DiagLayout = 2

const (
	DiagMaxTried = 20 // rows in an entry
	diagOther    = "other"
)

// DiagTechnician is DiagEntry.By when the work was a technician's, whoever
// sent them.
const DiagTechnician = "technician"

// DiagBy are who can have done what an entry's rows say. The first is the
// person themselves, saved as nothing.
var DiagBy = []DiagChoice{
	{"me", "Me"},
	{DiagTechnician, "A technician"},
}

// diagWorkBy heads a technician's rows in the reports, in place of "Steps
// tried": the person didn't do them.
const diagWorkBy = "Work done by a technician"

// DiagTried is one row of the steps tried: a device, and what was done to it
// or happened to it.
type DiagTried struct {
	Device      string `json:"device"`                 // an ID of DiagDevices
	DeviceOther string `json:"device_other,omitempty"` // with "other": which, in their words
	Event       string `json:"event"`                  // an ID of DiagEvents
	EventOther  string `json:"event_other,omitempty"`  // with "other": what, in their words
	Note        string `json:"note,omitempty"`
}

// DiagEvents are what can have been done to a device, or happened to it.
var DiagEvents = []DiagChoice{
	{"restarted", "Restarted"},
	{"turned_off", "Turned off"},
	{"factory_reset", "Factory reset"},
	{"replaced", "Replaced or swapped"},
	{"reconnected", "Unplugged and plugged back in"},
	{"removed", "Removed or bypassed"},
	{"moved", "Moved"},
	{"direct", "Connected straight to the router"},
	{"firmware", "Firmware updated"},
	{"settings", "Settings changed"},
	{"indicators", "Indicators checked"},
	{"damage", "Checked for damage"},
	{"tested_ok", "Tested: passed"},
	{"tested_fault", "Tested: fault found"},
	{"lost", "Lost connection"},
	{"kept", "Kept its connection"},
	{diagOther, "Other (your own words)"},
}

// DiagDevice is a device, and the events that make sense for it. "Other" is
// always offered as well, and a device in their own words has every event.
type DiagDevice struct {
	DiagChoice
	Events []string
}

// networkBox is what can happen to anything with a power supply, settings
// and lights.
var networkBox = []string{"restarted", "turned_off", "factory_reset", "replaced", "removed", "moved", "firmware", "settings", "indicators", "damage", "tested_ok", "tested_fault", "lost", "kept"}

// DiagDevices are the devices, as the form lists them.
var DiagDevices = []DiagDevice{
	{DiagChoice{"ntd", "NTD, NTU or modem"}, networkBox},
	{DiagChoice{"router", "Router or gateway"}, networkBox},
	{DiagChoice{"modem_router", "Modem and router in one"}, networkBox},
	{DiagChoice{"switch", "Switch"}, networkBox},
	{DiagChoice{"access_point", "Access point or mesh unit"}, networkBox},
	{DiagChoice{"extender", "Range extender or powerline adapter"}, networkBox},
	{DiagChoice{"cable", "Cable"}, []string{"replaced", "reconnected", "removed", "moved", "damage", "tested_ok", "tested_fault"}},
	{DiagChoice{"connector", "Connector"}, []string{"replaced", "reconnected", "removed", "damage", "tested_ok", "tested_fault"}},
	{DiagChoice{"wall_socket", "Wall socket"}, []string{"replaced", "damage", "tested_ok", "tested_fault"}},
	{DiagChoice{"splitter", "Splitter, isolator, filter or surge board"}, []string{"replaced", "reconnected", "removed", "moved", "damage", "tested_ok", "tested_fault"}},
	{DiagChoice{"power_supply", "Power supply"}, []string{"replaced", "reconnected", "moved", "damage", "tested_ok", "tested_fault"}},
	{DiagChoice{"computer", "Computer"}, []string{"restarted", "turned_off", "replaced", "moved", "direct", "settings", "tested_ok", "tested_fault", "lost", "kept"}},
	{DiagChoice{"security", "VPN, firewall or security software"}, []string{"restarted", "turned_off", "removed", "settings"}},
	{DiagChoice{"all", "Every device"}, []string{"restarted", "turned_off", "lost", "kept"}},
	{DiagChoice{"wifi", "Wi-Fi devices"}, []string{"turned_off", "lost", "kept"}},
	{DiagChoice{"cabled", "Cabled devices"}, []string{"turned_off", "lost", "kept"}},
	{DiagChoice{"one", "One device"}, []string{"restarted", "turned_off", "lost", "kept"}},
	{DiagChoice{"others", "Other devices on the network"}, []string{"restarted", "turned_off", "lost", "kept"}},
	{DiagChoice{diagOther, "Other (your own words)"}, nil},
}

// DiagDeviceEvents are the events a device offers, in DiagEvents' order; nil
// for a device that isn't in the list.
func DiagDeviceEvents(device string) []string {
	i := slices.IndexFunc(DiagDevices, func(d DiagDevice) bool { return d.ID == device })
	if i < 0 {
		return nil
	}
	var out []string
	for _, e := range DiagEvents {
		if device == diagOther || e.ID == diagOther || slices.Contains(DiagDevices[i].Events, e.ID) {
			out = append(out, e.ID)
		}
	}
	return out
}

func deviceLabel(id string) string {
	for _, d := range DiagDevices {
		if d.ID == id {
			return d.Label
		}
	}
	return id
}

// Text is a row as the reports show it: "Router or gateway: Restarted (at
// the wall)". One with neither a device nor an event from the lists is just
// their words.
func (r DiagTried) Text() string {
	device, event := deviceLabel(r.Device), DiagLabel(DiagEvents, r.Event)
	if r.Device == diagOther {
		device = r.DeviceOther
	}
	if r.Event == diagOther {
		event = r.EventOther
	}
	s := event
	if device != "" {
		s = device + ": " + event
	}
	if r.Note != "" {
		s += " (" + r.Note + ")"
	}
	return s
}

// cleanTried checks an entry's rows: known choices that go together, their
// own words where the choice is Other and nowhere else, each once.
func cleanTried(rows []DiagTried) ([]DiagTried, error) {
	var out []DiagTried
	for i, r := range rows {
		n := fmt.Sprintf("Steps tried, row %d", i+1)
		r.DeviceOther, r.EventOther, r.Note = cleanDiagText(r.DeviceOther, false), cleanDiagText(r.EventOther, false), cleanDiagText(r.Note, false)
		if r.Device != diagOther {
			r.DeviceOther = ""
		}
		if r.Event != diagOther {
			r.EventOther = ""
		}
		offered := DiagDeviceEvents(r.Device)
		switch {
		case r.Device == "":
			return nil, fmt.Errorf("%s has no device", n)
		case offered == nil:
			return nil, fmt.Errorf("%s has an unknown device %q", n, r.Device)
		case r.Event == "":
			return nil, fmt.Errorf("%s has no event: say what was done to it, or what happened to it", n)
		case diagIndex(DiagEvents, r.Event) < 0:
			return nil, fmt.Errorf("%s has an unknown event %q", n, r.Event)
		case !slices.Contains(offered, r.Event):
			return nil, fmt.Errorf("%s: %q doesn't go with %q", n, DiagLabel(DiagEvents, r.Event), deviceLabel(r.Device))
		case r.Event == diagOther && r.EventOther == "":
			return nil, fmt.Errorf("%s: say what happened, in your own words", n)
		case r.Device == diagOther && r.DeviceOther == "" && r.Event != diagOther:
			return nil, fmt.Errorf("%s: say which device, in your own words", n)
		case utf8.RuneCountInString(r.DeviceOther) > DiagMaxShort || utf8.RuneCountInString(r.Note) > DiagMaxShort:
			return nil, fmt.Errorf("%s: a device's name and a note are %d characters at most", n, DiagMaxShort)
		case utf8.RuneCountInString(r.EventOther) > DiagMaxText:
			return nil, fmt.Errorf("%s is longer than %d characters", n, DiagMaxText)
		}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	if len(out) > DiagMaxTried {
		return nil, fmt.Errorf("an entry takes %d rows of steps at most", DiagMaxTried)
	}
	return out, nil
}

// Old says an entry is in an older layout, and can be upgraded.
func (e DiagEntry) Old() bool { return e.Layout < DiagLayout }

// hasLayout1 says any field only layout 1 has is filled in.
func (e DiagEntry) hasLayout1() bool {
	return len(e.Steps) > 0 || e.StepsOther != "" || e.Affected != "" || e.Lights != ""
}

// diagUpgrades take an entry from each layout to the next.
var diagUpgrades = map[int]func(DiagEntry) DiagEntry{
	1: upgradeDiag1,
}

// UpgradeDiag is an entry as it would be in the current layout, for the
// person to check: nothing is saved. Everything the layouts share (the date,
// the photos and so on) stays as it is.
func UpgradeDiag(e DiagEntry) DiagEntry {
	for e.Layout < DiagLayout {
		from := max(e.Layout, 1)
		e = diagUpgrades[from](e)
		e.Layout = from + 1
	}
	return e
}

// upgradeDiag1 is layout 1 to 2, from the table agreed in #131.
func upgradeDiag1(e DiagEntry) DiagEntry {
	steps := map[string][]DiagTried{
		"restarted":   {{Device: "ntd", Event: "restarted"}, {Device: "router", Event: "restarted"}},
		"other_cable": {{Device: "cable", Event: "replaced"}},
		"wired":       {{Device: "computer", Event: "direct"}},
		"lights":      {{Device: "ntd", Event: "indicators"}},
		"devices_off": {{Device: "others", Event: "turned_off"}},
	}
	e.Tried = nil
	for _, s := range e.Steps {
		e.Tried = append(e.Tried, steps[s]...)
	}
	if e.StepsOther != "" {
		e.Tried = append(e.Tried, DiagTried{Device: diagOther, Event: diagOther, EventOther: e.StepsOther})
	}
	if e.Affected != "" {
		e.Tried = append(e.Tried, DiagTried{Device: e.Affected, Event: "lost"}) // the same IDs: all, wifi, cabled, one
	}
	if e.LineTest {
		// Layout 1 said the ISP ran it; the current one names nobody, so
		// their words do.
		by := "run by the ISP"
		if e.LineTestNotes != "" {
			by = e.LineTestNotes + " (" + by + ")"
		}
		if utf8.RuneCountInString(by) <= DiagMaxText {
			e.LineTestNotes = by
		}
	}
	e.Indicators = e.Lights
	e.Steps, e.StepsOther, e.Affected, e.Lights = nil, "", "", ""
	return e
}

// checkLayouts refuses a file with an entry this version can't read.
func checkLayouts(f *DiagFile) error {
	for i := range f.Entries {
		e := &f.Entries[i]
		if f.Format == 1 || e.Layout == 0 {
			e.Layout = 1
		}
		if e.Layout < 1 || e.Layout > DiagLayout {
			return fmt.Errorf("entry %d is in layout %d, from a newer DropTrace, and this version reads up to %d: update DropTrace to use it", e.ID, e.Layout, DiagLayout)
		}
	}
	return nil
}

var errDiagOld = errors.New("the entry is in an older layout: upgrade it first")
