// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The helper takes only well-formed, fresh requests the service's account
// made, named for their own ID, and asking for something it knows (#80).
func TestTakeWebSaveRefuses(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	const id = "0123456789abcdef0123456789abcdef"
	good := WebSaveRequest{Format: WebSaveFormat, ID: id, At: now.Unix(), Kind: WebSaveSettings, By: "admin from 192.0.2.1"}
	write := func(name string, v any) string {
		t.Helper()
		var b []byte
		if s, ok := v.(string); ok {
			b = []byte(s)
		} else {
			b, _ = json.Marshal(v)
		}
		p := filepath.Join(dir, name)
		os.Remove(p)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Made by this test's user, not the service's account: refused by the
	// real check. (On Windows the folder's permissions keep others out: only
	// the service and administrators can add a file.)
	if _, err := takeWebSave(write(id+".req", good), id+".req", now); err == nil && runtime.GOOS == "linux" {
		t.Fatal("a request from another account was taken")
	}

	was := checkWebSave
	checkWebSave = func(*os.File) error { return nil }
	t.Cleanup(func() { checkWebSave = was })

	if req, err := takeWebSave(write(id+".req", good), id+".req", now); err != nil || req.ID != id {
		t.Fatalf("a good request: %+v, %v", req, err)
	}
	with := func(f func(r *WebSaveRequest)) WebSaveRequest { r := good; f(&r); return r }
	cases := []struct {
		name string
		file string
		v    any
		want string
	}{
		{"not its name", "notes.txt", good, "not a request"},
		{"short id", "0123.req", good, "not a request"},
		{"capitals", strings.ToUpper(id) + ".req", good, "not a request"},
		{"not json", id + ".req", "{", "not a request"},
		{"too big", id + ".req", `{"by":"` + strings.Repeat("x", webSaveMaxBytes) + `"}`, "too big"},
		{"format", id + ".req", with(func(r *WebSaveRequest) { r.Format = 2 }), "another format"},
		{"other id", id + ".req", with(func(r *WebSaveRequest) { r.ID = strings.Repeat("f", 32) }), "differ"},
		{"old", id + ".req", with(func(r *WebSaveRequest) { r.At = now.Add(-3 * time.Minute).Unix() }), "too old"},
		{"future", id + ".req", with(func(r *WebSaveRequest) { r.At = now.Add(5 * time.Minute).Unix() }), "too old"},
		{"kind", id + ".req", with(func(r *WebSaveRequest) { r.Kind = "baseline" }), "unknown"},
	}
	for _, c := range cases {
		_, err := takeWebSave(write(c.file, c.v), c.file, now)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}

	// Who saved it can't put new lines (or anything else) into the change note.
	req, err := takeWebSave(write(id+".req", with(func(r *WebSaveRequest) { r.By = "a\nSERVICE START\x1b" + strings.Repeat("y", 200) })), id+".req", now)
	if err != nil || strings.ContainsAny(req.By, "\n\x1b") || len(req.By) > 120 {
		t.Fatalf("by: %q, %v", req.By, err)
	}
}

// A link where a request should be is never followed.
func TestTakeWebSaveFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	const id = "0123456789abcdef0123456789abcdef"
	target := filepath.Join(dir, "elsewhere")
	b, _ := json.Marshal(WebSaveRequest{Format: WebSaveFormat, ID: id, At: time.Now().Unix(), Kind: WebSaveSettings})
	os.WriteFile(target, b, 0o600)
	link := filepath.Join(dir, id+".req")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	was := checkWebSave
	checkWebSave = func(*os.File) error { return nil }
	t.Cleanup(func() { checkWebSave = was })
	if _, err := takeWebSave(link, id+".req", time.Now()); err == nil {
		t.Fatal("a link was followed")
	}
}
