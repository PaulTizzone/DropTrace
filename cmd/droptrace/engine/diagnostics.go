// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The Diagnostics tab's entries (#100) are written by the monitor alone:
// straight from the web page it serves and from the desktop app running it
// in user mode, and from the requests folder for the desktop app and the
// command line (as speed tests are, #36). Each change is checked
// (analyser.CleanDiagEntry), saved in diagnostics.json and noted in the raw
// log as a DIAGNOSTICS line without the entry's text.
//
// A request can be up to diagRequestMax bytes (the others stay at
// requestMaxRead), or diagPhotoRequestMax with a photo (#106), one photo a
// request. Anyone who may drop requests may add an entry: these are the
// person's own notes, not measurements, and every change is logged.

const (
	diagRequestMax      = 8 << 10  // bytes read from a Diagnostics request
	diagPhotoRequestMax = 14 << 20 // with a photo: 10 MB in base64, and the entry
	diagPerMinute       = 10       // changes taken a minute, from anywhere
	diagAnswersKept     = 20       // answers kept in the status file
)

// Where a request says it came from.
const (
	DiagFromApp     = "app"
	DiagFromCommand = "command"
)

// DiagRequest is a Diagnostics change in a request file.
type DiagRequest struct {
	Op    string              `json:"op"`
	ID    int                 `json:"id,omitempty"`
	Entry *analyser.DiagEntry `json:"entry,omitempty"`
	From  string              `json:"from"` // DiagFromApp or DiagFromCommand

	WhenAt  string `json:"when_at,omitempty"` // as analyser.DiagChange's
	UntilAt string `json:"until_at,omitempty"`

	Photo   []byte `json:"photo,omitempty"` // as analyser.DiagChange's (#106)
	Caption string `json:"caption,omitempty"`
}

// parseDiagRequest reads a request file that holds a Diagnostics change:
// nothing else may be in it, and no field it doesn't know.
func parseDiagRequest(b []byte) (*DiagRequest, error) {
	var outer struct {
		Diagnostics json.RawMessage `json:"diagnostics"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&outer); err != nil || len(outer.Diagnostics) == 0 {
		return nil, errors.New("the request can't be read")
	}
	var r DiagRequest
	d = json.NewDecoder(bytes.NewReader(outer.Diagnostics))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return nil, fmt.Errorf("the request can't be read: %v", err)
	}
	if r.From != DiagFromApp && r.From != DiagFromCommand {
		return nil, errors.New("the request says nothing of where it came from")
	}
	return &r, nil
}

// diagFromText is where a change came from, as the raw log words it.
func diagFromText(from string) string {
	if from == DiagFromCommand {
		return logstore.DiagFromCommand
	}
	return logstore.DiagFromApp
}

// Diagnose makes a change to the Diagnostics entries: from is
// logstore.DiagFromApp, DiagFromWeb or DiagFromCommand. It returns the
// entry's ID.
func (m *Monitor) Diagnose(t time.Time, c analyser.DiagChange, from string) (int, error) {
	m.diagMu.Lock()
	defer m.diagMu.Unlock()
	recent := m.diagChanges[:0]
	for _, at := range m.diagChanges {
		if d := t.Sub(at); d >= 0 && d < time.Minute {
			recent = append(recent, at)
		}
	}
	m.diagChanges = recent
	if len(recent) >= diagPerMinute {
		return 0, fmt.Errorf("too many changes in the last minute (%d at most): try again in a minute", diagPerMinute)
	}
	if m.Store.Holding() { // the entry has to go with the logs it's about (#118)
		return 0, errors.New("the network may have changed, and DropTrace is working out which profile this is: try again in a few minutes. An entry can be dated earlier")
	}
	dir := m.Cfg.LogDir
	f, err := analyser.ReadDiagnostics(dir)
	if err != nil {
		return 0, err
	}
	if len(c.Photo) > 0 {
		if err := keepPhoto(dir, f, &c); err != nil {
			return 0, err
		}
		// Whatever happens next, a photo no entry names isn't kept.
		defer func() { analyser.RemoveUnusedPhotos(dir, f) }()
	}
	id, err := analyser.ApplyDiagChange(f, c, t)
	if err != nil {
		return 0, err
	}
	if err := analyser.SaveDiagnostics(dir, f); err != nil {
		if again, rerr := analyser.ReadDiagnostics(dir); rerr == nil {
			f = again // so only what the saved file doesn't name is deleted
		}
		return 0, fmt.Errorf("couldn't save it: %v", err)
	}
	analyser.RemoveUnusedPhotos(dir, f) // an entry deleted, or a photo taken off one
	m.diagChanges = append(m.diagChanges, t)
	line := logstore.DiagLine{ID: id, From: from}
	line.Op = map[string]string{"add": logstore.DiagAdded, "edit": logstore.DiagEdited, "photo": logstore.DiagEdited, "delete": logstore.DiagDeleted}[c.Op]
	for _, e := range f.Entries {
		if e.ID == id && c.Op != "delete" {
			line.Photos = e.PhotoHashes()
		}
	}
	m.Store.Raw(t, logstore.DiagnosticsLine(line))
	return id, nil
}

// keepPhoto checks a change's photo against the limits, makes the copy
// that's kept and keeps it, and sets c.PhotoHash. Nothing is decoded for a
// change that would be refused anyway.
func keepPhoto(dir string, f *analyser.DiagFile, c *analyser.DiagChange) error {
	if c.Op != "add" && c.Op != "photo" {
		return errors.New("only adding an entry or a photo takes a photo")
	}
	if _, err := analyser.CleanCaption(c.Caption); err != nil {
		return err
	}
	if c.Op == "photo" {
		found := false
		for _, e := range f.Entries {
			if e.ID == c.ID {
				found = true
				if len(e.Photos) >= analyser.DiagMaxPhotos {
					return fmt.Errorf("entry %d already has %d photos, the most an entry takes", c.ID, analyser.DiagMaxPhotos)
				}
			}
		}
		if !found {
			return fmt.Errorf("there's no entry %d", c.ID)
		}
	}
	if used := analyser.DiagPhotosSize(dir); used+int64(len(c.Photo)) > analyser.DiagPhotoMaxTotal {
		return fmt.Errorf("the photos already take %s of the %s kept for them: delete some first", human.Bytes(used), human.Bytes(analyser.DiagPhotoMaxTotal))
	}
	jpg, err := analyser.PreparePhoto(c.Photo)
	if err != nil {
		return err
	}
	h, err := analyser.SaveDiagPhoto(dir, jpg)
	if err != nil {
		return fmt.Errorf("couldn't keep the photo: %v", err)
	}
	c.Photo, c.PhotoHash = nil, h
	return nil
}

// DiagAnswer is the service's answer to one request, in the status file.
type DiagAnswer struct {
	Request string `json:"request"`         // the request's ID
	OK      bool   `json:"ok"`              // saved
	Entry   int    `json:"entry,omitempty"` // the entry's ID
	Error   string `json:"error,omitempty"` // why it wasn't
	At      int64  `json:"at"`
}

// diagAnswers keeps the latest answers for the status file.
type diagAnswers struct {
	path string
	list []DiagAnswer
}

func (a *diagAnswers) add(ans DiagAnswer) {
	a.list = append(a.list, ans)
	if len(a.list) > diagAnswersKept {
		a.list = a.list[len(a.list)-diagAnswersKept:]
	}
	if b, err := json.Marshal(a.list); err == nil {
		platform.WriteNewThenReplace(a.path, b, 0o640)
	}
}

// Diagnoser takes Diagnostics changes from requests: the monitor.
type Diagnoser interface {
	Diagnose(t time.Time, c analyser.DiagChange, from string) (int, error)
}

// takeDiagRequest makes the change a request asks for and answers it.
func takeDiagRequest(d Diagnoser, ans *diagAnswers, req SpeedRequest) {
	a := DiagAnswer{Request: req.ID, At: time.Now().Unix()}
	if d == nil {
		a.Error = "the monitor isn't taking Diagnostics changes"
	} else {
		r := req.Diagnostics
		id, err := d.Diagnose(time.Now(), analyser.DiagChange{Op: r.Op, ID: r.ID, Entry: r.Entry, WhenAt: r.WhenAt, UntilAt: r.UntilAt, Photo: r.Photo, Caption: r.Caption}, diagFromText(r.From))
		a.OK, a.Entry = err == nil, id
		if err != nil {
			a.Error = err.Error()
		}
	}
	ans.add(a)
}

// RequestDiagnostics is the app's and the command line's side: a request
// file for the service. It returns the request's ID, for WaitDiagnostics.
func RequestDiagnostics(dir string, c analyser.DiagChange, from string) (string, error) {
	return writeRequest(dir, SpeedRequest{Diagnostics: &DiagRequest{Op: c.Op, ID: c.ID, Entry: c.Entry, From: from, WhenAt: c.WhenAt, UntilAt: c.UntilAt, Photo: c.Photo, Caption: c.Caption}})
}

// WaitDiagnostics waits up to wait for the service's answer to a request.
func WaitDiagnostics(logDir, id string, wait time.Duration) (int, error) {
	p := filepath.Join(logDir, config.DiagStatus)
	end := time.Now().Add(wait)
	for {
		if b, err := os.ReadFile(p); err == nil {
			var list []DiagAnswer
			json.Unmarshal(b, &list)
			for _, a := range list {
				if a.Request != id {
					continue
				}
				if !a.OK {
					return 0, errors.New(a.Error)
				}
				return a.Entry, nil
			}
		}
		if time.Now().After(end) {
			return 0, errors.New("the monitor didn't take up the change. Is the service running?")
		}
		time.Sleep(200 * time.Millisecond)
	}
}
