// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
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

// #131: old entries are upgraded one at a time, each its own line in the raw
// log, with no limit on how many a minute: there's only one for each.
func TestUpgradeEntries(t *testing.T) {
	m := diagMonitor(t)
	now := time.Now()
	f := &analyser.DiagFile{Next: 31}
	for i := 1; i <= 30; i++ {
		f.Entries = append(f.Entries, analyser.DiagEntry{ID: i, When: now.Unix() - int64(i), Added: 5, Steps: []string{"restarted"}})
	}
	if err := analyser.SaveDiagnostics(m.Cfg.LogDir, f); err != nil {
		t.Fatal(err)
	}
	for _, old := range analyser.LoadDiagnostics(m.Cfg.LogDir) {
		e := analyser.UpgradeDiag(old)
		if _, err := m.Diagnose(now, analyser.DiagChange{Op: "upgrade", ID: old.ID, Entry: &e}, logstore.DiagFromWeb); err != nil {
			t.Fatalf("entry %d: %v", old.ID, err)
		}
	}
	for _, e := range analyser.LoadDiagnostics(m.Cfg.LogDir) {
		if e.Old() || e.Added != 5 || e.Edited == 0 || len(e.Tried) != 2 {
			t.Errorf("%+v", e)
		}
	}
	if raw := rawLog(t, m.Cfg.LogDir); strings.Count(raw, "DIAGNOSTICS upgraded entry ") != 30 || strings.Contains(raw, "restarted") {
		t.Errorf("raw log:\n%s", raw)
	}
	// They don't use up the minute's changes.
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{Notes: "x"}}, logstore.DiagFromWeb); err != nil {
		t.Error(err)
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
	id, err := RequestDiagnostics(reqs, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{Indicators: "the optical light was red"}}, DiagFromApp)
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

func smallJPEG(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// #106: a photo is kept as the monitor's own copy, named by its hash, which
// the raw log's line records; one no entry names any more is deleted, and
// the limits are checked before anything is decoded.
func TestDiagnosePhotos(t *testing.T) {
	m := diagMonitor(t)
	dir := m.Cfg.LogDir
	now := time.Now()
	red, blue := smallJPEG(t, 40, 30, color.RGBA{200, 0, 0, 255}), smallJPEG(t, 30, 40, color.RGBA{0, 0, 200, 255})
	id, err := m.Diagnose(now, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}, Photo: red, Caption: "The lights"}, logstore.DiagFromWeb)
	if err != nil {
		t.Fatal(err)
	}
	es := analyser.LoadDiagnostics(dir)
	if len(es) != 1 || len(es[0].Photos) != 1 || es[0].Photos[0].Caption != "The lights" {
		t.Fatalf("saved: %+v", es)
	}
	h1 := es[0].Photos[0].SHA256
	if _, err := analyser.ReadDiagPhoto(dir, h1); err != nil {
		t.Fatalf("kept: %v", err)
	}
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "photo", ID: id, Photo: blue}, logstore.DiagFromApp); err != nil {
		t.Fatal(err)
	}
	h2 := analyser.LoadDiagnostics(dir)[0].Photos[1].SHA256
	// Refused: an unknown entry, a photo that isn't one, with nothing kept.
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "photo", ID: 9, Photo: red}, logstore.DiagFromApp); err == nil || !strings.Contains(err.Error(), "no entry 9") {
		t.Errorf("no entry: %v", err)
	}
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "photo", ID: id, Photo: []byte("GIF89a")}, logstore.DiagFromApp); err == nil || !strings.Contains(err.Error(), "only JPEG and PNG") {
		t.Errorf("not a photo: %v", err)
	}
	if _, err := m.Diagnose(now, analyser.DiagChange{Op: "edit", ID: id, Entry: &analyser.DiagEntry{Notes: "x"}, Photo: red}, logstore.DiagFromApp); err == nil {
		t.Error("an edit took a photo")
	}
	// Taking one off deletes it; deleting the entry deletes the rest.
	if _, err := m.Diagnose(now.Add(time.Second), analyser.DiagChange{Op: "edit", ID: id, Entry: &analyser.DiagEntry{Photos: []analyser.DiagPhoto{{SHA256: h2}}}}, logstore.DiagFromApp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(analyser.DiagPhotoPath(dir, h1)); !os.IsNotExist(err) {
		t.Error("a photo taken off was kept")
	}
	if _, err := m.Diagnose(now.Add(2*time.Second), analyser.DiagChange{Op: "delete", ID: id}, logstore.DiagFromApp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(analyser.DiagPhotoPath(dir, h2)); !os.IsNotExist(err) {
		t.Error("a deleted entry's photo was kept")
	}
	raw := rawLog(t, dir)
	for _, want := range []string{
		"DIAGNOSTICS added entry 1 (from the web page); photos sha256 " + h1 + "\n",
		"DIAGNOSTICS edited entry 1 (from the desktop app); photos sha256 " + h1 + ", " + h2 + "\n",
		"DIAGNOSTICS edited entry 1 (from the desktop app); photos sha256 " + h2 + "\n",
		"DIAGNOSTICS deleted entry 1 (from the desktop app)\n",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the raw log lacks %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "The lights") {
		t.Error("the raw log holds a caption")
	}

	// The profile's photos are full: refused before decoding.
	big := filepath.Join(dir, config.DiagPhotosDir, "big")
	f, _ := os.Create(big)
	f.Truncate(analyser.DiagPhotoMaxTotal)
	f.Close()
	if _, err := m.Diagnose(now.Add(time.Minute), analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}, Photo: red}, logstore.DiagFromApp); err == nil || !strings.Contains(err.Error(), "delete some first") {
		t.Errorf("full: %v", err)
	}
}

// #106: a photo comes through the requests folder one a file, up to
// diagPhotoRequestMax; only one such file is read each time.
func TestDiagPhotoRequests(t *testing.T) {
	m := diagMonitor(t)
	reqs := t.TempDir()
	jpg := smallJPEG(t, 50, 50, color.RGBA{0, 200, 0, 255})
	// Big enough to be read as a photo's request.
	pad := append(append([]byte{}, jpg...), make([]byte, diagRequestMax)...)
	for i := 0; i < 2; i++ {
		if _, err := RequestDiagnostics(reqs, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}, Photo: pad}, DiagFromApp); err != nil {
			t.Fatal(err)
		}
	}
	got := takeRequests(reqs, time.Now(), map[string]bool{})
	if left, _ := os.ReadDir(reqs); len(got) != 1 || len(left) != 1 || len(got[0].Diagnostics.Photo) != len(pad) {
		t.Fatalf("took %d, left %d", len(got), len(left))
	}
	if got = takeRequests(reqs, time.Now(), map[string]bool{}); len(got) != 1 {
		t.Fatalf("the second time: %d", len(got))
	}
	// Long without a photo, or too long: deleted unread.
	long, _ := json.Marshal(map[string]any{"diagnostics": map[string]any{"op": "add", "from": "app", "entry": map[string]any{"notes": strings.Repeat("y", 2*diagRequestMax)}}})
	os.WriteFile(filepath.Join(reqs, strings.Repeat("b", 32)+".json"), long, 0o644)
	huge := make([]byte, diagPhotoRequestMax+1)
	os.WriteFile(filepath.Join(reqs, strings.Repeat("c", 32)+".json"), huge, 0o644)
	takeRequests(reqs, time.Now(), map[string]bool{})
	got = takeRequests(reqs, time.Now(), map[string]bool{})
	if left, _ := os.ReadDir(reqs); len(got) != 0 || len(left) != 0 {
		t.Errorf("took %d, left %v", len(got), left)
	}

	// Through the monitor, with its answer.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchSpeedRequests(ctx, NewSpeedTests(m.Cfg, nil), reqs, m.Cfg.LogDir, m)
	id, err := RequestDiagnostics(reqs, analyser.DiagChange{Op: "add", Entry: &analyser.DiagEntry{}, Photo: jpg, Caption: "The NTD"}, DiagFromCommand)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := WaitDiagnostics(m.Cfg.LogDir, id, 5*time.Second); err != nil || n != 1 {
		t.Fatalf("answer: %d %v", n, err)
	}
	if es := analyser.LoadDiagnostics(m.Cfg.LogDir); len(es) != 1 || len(es[0].Photos) != 1 || es[0].Photos[0].Caption != "The NTD" {
		t.Errorf("saved: %+v", es)
	}
}
