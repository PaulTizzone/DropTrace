// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Saving from the web page (#80, dev-docs/design/web-page.md). The service
// never writes the settings: it leaves a request in its "in" folder, and the
// root helper (`droptrace apply-web-settings`, which the OS confines to
// DropTrace's own folders) takes it, checks it again, applies it and answers
// in its "out" folder, which only the helper can write.
//
//	<web-settings>/in/<id>.req    the service writes, the helper reads and deletes
//	<web-settings>/out/<id>.json  the helper writes, the service reads
//
// The request names no file: the helper works out every path itself.

// WebSaveFormat is the requests' and answers' format.
const WebSaveFormat = 1

const (
	webSaveMaxBytes = 64 << 10
	webSaveMaxAge   = 2 * time.Minute
	webSaveWait     = 90 * time.Second // how long the service waits for an answer
)

// What a request asks for.
const (
	WebSaveSettings = "settings" // changes to the monitored profile's settings
	WebSaveProfile  = "profile"  // new, rename, delete or use (Monitor) a profile
	WebSaveMFA      = "mfa"      // two-step sign-in set up, off, or new recovery codes (#109)
	WebSaveAuto     = "auto"     // the service switching profiles by itself (#118): use, new or drop
)

// WebSaveRequest is one save from the web page.
type WebSaveRequest struct {
	Format  int               `json:"format"`
	ID      string            `json:"id"` // 32 hex digits, also the file's name
	At      int64             `json:"at"` // Unix
	Kind    string            `json:"kind"`
	Profile string            `json:"profile,omitempty"`  // settings: the monitored profile (the one the page shows)
	Changes map[string]string `json:"changes,omitempty"`  // settings; mfa: WEB_TOTP_SECRET and WEB_RECOVERY_CODES
	Action  string            `json:"action,omitempty"`   // profile: new, rename, delete, use
	Name    string            `json:"name,omitempty"`     // profile: the one acted on
	NewName string            `json:"new_name,omitempty"` // profile: rename's new name
	By      string            `json:"by,omitempty"`       // "USER from ADDRESS", for the change note
}

// WebSaveResult is the helper's answer.
type WebSaveResult struct {
	Format  int               `json:"format"`
	ID      string            `json:"id"`
	OK      bool              `json:"ok"`
	Error   string            `json:"error,omitempty"`
	Errors  map[string]string `json:"errors,omitempty"`  // a setting -> why it wasn't saved
	Restart bool              `json:"restart,omitempty"` // the service restarts in a moment
	Warn    string            `json:"warn,omitempty"`    // done, but something was left (auto: the firewall)
}

var webSaveID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// checkWebSave is checkWebSaveFile; tests stand in for the service's account.
var checkWebSave = checkWebSaveFile

func webSaveIn() string  { return filepath.Join(WebSaveDir(), "in") }
func webSaveOut() string { return filepath.Join(WebSaveDir(), "out") }

// SubmitWebSave asks the helper to save req and waits for its answer (the
// service's side). Only one save runs at a time: the caller holds a lock.
func SubmitWebSave(ctx context.Context, req WebSaveRequest) (*WebSaveResult, error) {
	if WebSaveDir() == "" {
		return nil, errors.New("saving from the web page isn't possible on this system")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	req.Format, req.ID, req.At = WebSaveFormat, hex.EncodeToString(id[:]), time.Now().Unix()
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(b) > webSaveMaxBytes {
		return nil, errors.New("too much to save at once")
	}
	in := filepath.Join(webSaveIn(), req.ID+".req")
	f, err := platform.OpenNoFollow(in, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(in)
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, webSaveWait)
	defer cancel()
	out := filepath.Join(webSaveOut(), req.ID+".json")
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	nudged := time.Time{}
	for {
		if time.Since(nudged) > 2*time.Second {
			nudged = time.Now()
			if err := startWebSaveHelper(); err != nil {
				os.Remove(in)
				return nil, err
			}
		}
		if res, err := readWebSaveResult(out, req.ID); err == nil {
			return res, nil
		}
		select {
		case <-ctx.Done():
			os.Remove(in) // not taken yet (or the helper is gone): don't let it apply later
			return nil, errors.New("the settings helper didn't answer: the settings may not have been saved (see DropTrace's system log)")
		case <-tick.C:
		}
	}
}

func readWebSaveResult(path, id string) (*WebSaveResult, error) {
	f, err := platform.OpenNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, webSaveMaxBytes))
	if err != nil {
		return nil, err
	}
	var res WebSaveResult
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, err // half-written: read again
	}
	if res.ID != id || res.Format != WebSaveFormat {
		return nil, errors.New("not this request's answer")
	}
	return &res, nil
}

// TakeWebSaveRequests is the helper's side: every request waiting, each read
// from a file the service's account made (never a link, nor a file with
// another name for it), deleted, and checked. A request that fails a check
// is dropped, with why in the bad list.
func TakeWebSaveRequests(now time.Time) (reqs []WebSaveRequest, bad []string) {
	entries, err := os.ReadDir(webSaveIn())
	if err != nil {
		return nil, nil
	}
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(webSaveIn(), name)
		req, err := takeWebSave(path, name, now)
		os.Remove(path) // taken, whatever it was
		if err != nil {
			bad = append(bad, name+": "+err.Error())
			continue
		}
		reqs = append(reqs, req)
	}
	return reqs, bad
}

func takeWebSave(path, name string, now time.Time) (WebSaveRequest, error) {
	var req WebSaveRequest
	id, ok := strings.CutSuffix(name, ".req")
	if !ok || !webSaveID.MatchString(id) {
		return req, errors.New("not a request")
	}
	f, err := platform.OpenNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return req, err
	}
	defer f.Close()
	if err := checkWebSave(f); err != nil {
		return req, err
	}
	b, err := io.ReadAll(io.LimitReader(f, webSaveMaxBytes+1))
	if err != nil {
		return req, err
	}
	if len(b) > webSaveMaxBytes {
		return req, errors.New("too big")
	}
	if err := json.Unmarshal(b, &req); err != nil {
		return req, errors.New("not a request")
	}
	at := time.Unix(req.At, 0)
	switch {
	case req.Format != WebSaveFormat:
		return req, errors.New("another format")
	case req.ID != id:
		return req, errors.New("its name and contents differ")
	case now.Sub(at) > webSaveMaxAge || at.Sub(now) > time.Minute:
		return req, errors.New("too old")
	case req.Kind != WebSaveSettings && req.Kind != WebSaveProfile && req.Kind != WebSaveMFA && req.Kind != WebSaveAuto:
		return req, errors.New("asks for something unknown")
	}
	if len(req.By) > 120 {
		req.By = req.By[:120]
	}
	req.By = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, req.By)
	return req, nil
}

// AnswerWebSave writes the helper's answer, and clears answers nobody read.
func AnswerWebSave(res WebSaveResult) error {
	if !webSaveID.MatchString(res.ID) {
		return errors.New("no request to answer")
	}
	res.Format = WebSaveFormat
	b, _ := json.Marshal(res)
	path := filepath.Join(webSaveOut(), res.ID+".json")
	f, err := platform.OpenNoFollow(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	if err := webSaveAnswerOwner(f); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if entries, rerr := os.ReadDir(webSaveOut()); rerr == nil {
		for _, e := range entries {
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 5*time.Minute {
				os.Remove(filepath.Join(webSaveOut(), e.Name()))
			}
		}
	}
	return err
}
