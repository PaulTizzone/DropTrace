// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func rawLog(t *testing.T, logDir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(logDir, logstore.FilePrefix+"*"+logstore.RawExt))
	var s strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, logstore.EventsExt) || strings.HasSuffix(f, logstore.SystemExt) {
			continue
		}
		b, _ := os.ReadFile(f)
		s.Write(b)
	}
	return s.String()
}

func diagMonitor(t *testing.T) *Monitor {
	t.Helper()
	profileEnv(t)
	path := config.ProfileConfigPath(config.DefaultProfile)
	if err := config.SaveConfigSet(path, nil, true); err != nil {
		t.Fatal(err)
	}
	return startMonitor(t, path, time.Now())
}

// #100: a change is saved in diagnostics.json and noted in the raw log
// without the entry's text; changes are limited to a few a minute.
func TestDiagnose(t *testing.T) {
	m := diagMonitor(t)
	now := time.Now()
	e := &analyser.DiagEntry{Conditions: []string{"rain"}, Notes: "secret words"}
	id, err := m.Diagnose(now, analyser.DiagChange{Op: "add", Entry: e}, logstore.DiagFromWeb)
	if err != nil || id != 1 {
		t.Fatalf("add: %d %v", id, err)
	}
	e2 := &analyser.DiagEntry{Notes: "more secret words", When: now.Add(-time.Hour).Unix()}
	if id, err := m.Diagnose(now, analyser.DiagChange{Op: "edit", ID: 1, Entry: e2}, logstore.DiagFromApp); err != nil || id != 1 {
		t.Fatalf("edit: %d %v", id, err)
	}
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "delete", ID: 7}, logstore.DiagFromApp); err == nil {
		t.Error("deleting an entry that isn't there should fail")
	}
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}}, logstore.DiagFromApp); err == nil {
		t.Error("an empty entry should be refused")
	}
	es := analyser.LoadDiagnostics(m.Cfg.LogDir)
	if len(es) != 1 || es[0].Notes != "more secret words" || es[0].Edited == 0 || len(es[0].Conditions) != 0 {
		t.Fatalf("saved: %+v", es)
	}
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "delete", ID: 1}, logstore.DiagFromCommand); err != nil {
		t.Fatal(err)
	}
	raw := rawLog(t, m.Cfg.LogDir)
	for _, want := range []string{
		"DIAGNOSTICS added entry 1 (from the web page)",
		"DIAGNOSTICS edited entry 1 (from the desktop app)",
		"DIAGNOSTICS deleted entry 1 (from the command line)",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the raw log doesn't have %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "secret") || strings.Contains(raw, "rain") {
		t.Errorf("the raw log holds the entry's text:\n%s", raw)
	}
	if n := strings.Count(raw, "DIAGNOSTICS"); n != 3 {
		t.Errorf("%d DIAGNOSTICS lines, want 3 (refused changes aren't logged)", n)
	}
	// An ID isn't used again after a delete.
	if id, _ := m.Diagnose(now, analyser.DiagChange{Op: "add", Entry: e}, logstore.DiagFromWeb); id != 2 {
		t.Errorf("the next ID is %d, want 2", id)
	}

	// At most diagPerMinute changes a minute (4 so far).
	var err2 error
	for i := 0; i < diagPerMinute; i++ {
		_, err2 = m.Diagnose(now.Add(time.Second), analyser.DiagChange{Op: "add", Entry: e}, logstore.DiagFromWeb)
	}
	if err2 == nil || !strings.Contains(err2.Error(), "too many") {
		t.Errorf("the rate limit didn't refuse: %v", err2)
	}
	if _, err := m.Diagnose(now.Add(61*time.Second), analyser.DiagChange{Op: "add", Entry: e}, logstore.DiagFromWeb); err != nil {
		t.Errorf("a minute later a change is taken again: %v", err)
	}

	// A file in another format is refused, never written over.
	p := analyser.DiagnosticsPath(m.Cfg.LogDir)
	os.WriteFile(p, []byte(`{"format":99,"entries":[]}`), 0o640)
	if _, err := m.Diagnose(now.Add(2*time.Minute), analyser.DiagChange{Op: "add", Entry: e}, logstore.DiagFromWeb); err == nil || !strings.Contains(err.Error(), "format 99") {
		t.Errorf("another format: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != `{"format":99,"entries":[]}` {
		t.Errorf("another format's file was written over: %s", b)
	}
}

func TestDiagRequests(t *testing.T) {
	long := strings.Repeat("x", 300)
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"diagnostics":{"op":"add","entry":{"notes":"` + long + `"},"from":"app"}}`, true},
		{`{"diagnostics":{"op":"delete","id":3,"from":"command"}}`, true},
		{`{"diagnostics":{"op":"add","entry":{"notes":"x"},"from":"web"}}`, false},            // only the service says "web page"
		{`{"diagnostics":{"op":"add","entry":{"notes":"x"}}}`, false},                         // no from
		{`{"diagnostics":{"op":"add","entry":{"notes":"x","script":1},"from":"app"}}`, false}, // unknown field
		{`{"diagnostics":{"op":"add","extra":1,"from":"app"}}`, false},
		{`{"test":"quick","diagnostics":{"op":"delete","id":3,"from":"app"}}`, false}, // mixed
		{`{"test":"quick","provider":"` + long + `"}`, false},                         // too long for anything else
	} {
		r, err := ParseSpeedRequest([]byte(tc.body))
		if (err == nil) != tc.ok {
			t.Errorf("%.80s: ok=%v, err %v", tc.body, tc.ok, err)
		}
		if tc.ok && r.Diagnostics == nil {
			t.Errorf("%.80s: no change read", tc.body)
		}
	}

	// Through the folder, with the answer the app waits for.
	m := diagMonitor(t)
	reqs := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchSpeedRequests(ctx, NewSpeedTests(m.Cfg, nil), reqs, m.Cfg.LogDir, m)
	id, err := RequestDiagnostics(reqs, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{Lights: "the optical light was red"}}, DiagFromApp)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := WaitDiagnostics(m.Cfg.LogDir, id, 5*time.Second); err != nil || n != 1 {
		t.Fatalf("answer: %d %v", n, err)
	}
	id, _ = RequestDiagnostics(reqs, analyser.DiagChange{Op: "edit", ID: 9, Entry: &analyser.DiagEntry{Notes: "x"}}, DiagFromCommand)
	if _, err := WaitDiagnostics(m.Cfg.LogDir, id, 5*time.Second); err == nil || !strings.Contains(err.Error(), "no entry 9") {
		t.Errorf("a refused change's answer: %v", err)
	}
	if !strings.Contains(rawLog(t, m.Cfg.LogDir), "DIAGNOSTICS added entry 1 (from the desktop app)") {
		t.Error("the request's change isn't in the raw log")
	}
	// A request too big is deleted unread.
	big, _ := json.Marshal(map[string]any{"diagnostics": map[string]any{"op": "add", "from": "app", "entry": map[string]any{"notes": strings.Repeat("y", diagRequestMax)}}})
	os.WriteFile(filepath.Join(reqs, strings.Repeat("a", 32)+".json"), big, 0o644)
	time.Sleep(1200 * time.Millisecond)
	if left, _ := os.ReadDir(reqs); len(left) != 0 {
		t.Errorf("requests left: %v", left)
	}
	if es := analyser.LoadDiagnostics(m.Cfg.LogDir); len(es) != 1 {
		t.Errorf("entries: %+v", es)
	}
}
