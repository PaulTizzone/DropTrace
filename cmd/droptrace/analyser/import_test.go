// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// viewerExportFile writes a Viewer export of viewerTestData's logs.
func viewerExportFile(t *testing.T) (zipPath, logDir string) {
	t.Helper()
	cfg, store, now := viewerTestData(t)
	out := filepath.Join(t.TempDir(), "viewer.zip")
	if err := human.WriteOutput(out, func(w io.Writer) error {
		return WriteViewerExport(w, cfg, store, human.StartOfDay(now).AddDate(0, 0, -1), now.Add(time.Minute), false)
	}); err != nil {
		t.Fatal(err)
	}
	return out, cfg.LogDir
}

// An import takes the export's settings, and its logs byte for byte with
// its manifest beside them, into a new folder only.
func TestImportViewerExport(t *testing.T) {
	keepZone(t)
	file, srcLogs := viewerExportFile(t)
	im, err := OpenImport(file)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	host, _ := os.Hostname()
	if !strings.Contains(im.Summary(), "recorded on "+host+" by DropTrace ") || im.ProfileName() == "" {
		t.Errorf("summary %q, name %q", im.Summary(), im.ProfileName())
	}
	if im.Cfg.Service.ISP != "Test ISP" || im.Cfg.Raw["ALERT_1_URL"] != "" || im.Cfg.WebUser != "" {
		t.Errorf("settings: ISP %q, webhook %q, web user %q", im.Cfg.Service.ISP, im.Cfg.Raw["ALERT_1_URL"], im.Cfg.WebUser)
	}

	cfgDir, logDir := t.TempDir(), filepath.Join(t.TempDir(), "imported")
	if err := im.WriteConfig(filepath.Join(cfgDir, "droptrace.conf")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(cfgDir, "report.conf")); !strings.Contains(string(b), "Test ISP") {
		t.Errorf("report.conf:\n%s", b)
	}
	if err := im.WriteLogs(logDir); err != nil {
		t.Fatal(err)
	}
	src, _ := os.ReadDir(srcLogs)
	for _, e := range src {
		a, _ := os.ReadFile(filepath.Join(srcLogs, e.Name()))
		b, err := os.ReadFile(filepath.Join(logDir, e.Name()))
		if err != nil || !bytes.Equal(a, b) {
			t.Errorf("%s isn't the same after the import (%v)", e.Name(), err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(logDir, ImportedFile)); err != nil || !strings.Contains(string(b), `"sha256"`) {
		t.Errorf("%s: %v", ImportedFile, err)
	}
	if err := im.WriteLogs(logDir); err == nil {
		t.Error("an import wrote into a log folder with files in it")
	}
}

// A file changed after the export, or anything that isn't a Viewer export,
// is refused.
func TestImportRefuses(t *testing.T) {
	keepZone(t)
	file, _ := viewerExportFile(t)
	b, _ := os.ReadFile(file)
	zr, _ := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(body)
	}
	for name := range files {
		if strings.HasPrefix(name, "logs/") && strings.HasSuffix(name, ".log") {
			files[name] += "[2026-01-01 00:00:00 +0000] PING 8.8.8.8 1.0\n"
			break
		}
	}
	if _, err := OpenImport(writeTestZip(t, files)); err == nil || !strings.Contains(err.Error(), "don't match its manifest") {
		t.Errorf("a changed log: %v", err)
	}
	delete(files, viewerManifest)
	if _, err := OpenImport(writeTestZip(t, files)); err == nil || !strings.Contains(err.Error(), "isn't a Viewer export") {
		t.Errorf("no manifest: %v", err)
	}
	if _, err := OpenImport(t.TempDir()); err == nil || !strings.Contains(err.Error(), "isn't a Viewer export") {
		t.Errorf("a folder: %v", err)
	}
}

func TestImportProfileName(t *testing.T) {
	for host, want := range map[string]string{
		"office-pc": "office-pc", "Office PC.local": "Office-PC-local", "": "imported", "---": "imported", "CON": "imported",
		"café": "caf", strings.Repeat("a", 40): strings.Repeat("a", 32),
	} {
		im := &Import{Manifest: ViewerManifest{Host: host}}
		if got := im.ProfileName(); got != want {
			t.Errorf("%q: %q, want %q", host, got, want)
		}
	}
}

// TIMEZONE is set to the export's zone only when it isn't this computer's
// and the settings don't name one.
func TestImportZone(t *testing.T) {
	t.Setenv("TZ", "Australia/Sydney")
	cases := []struct{ export, setting, want string }{
		{"Australia/Perth", "", "Australia/Perth"},
		{"Australia/Sydney", "", ""},
		{"Australia/Perth", "Australia/Perth", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		cfg, _, _ := viewerTestData(t)
		cfg.Timezone = c.setting
		im := &Import{Manifest: ViewerManifest{TimeZone: c.export}, Cfg: cfg}
		if got := im.Zone(); got != c.want {
			t.Errorf("export %q, TIMEZONE %q: %q, want %q", c.export, c.setting, got, c.want)
		}
	}
}

// The Diagnostics entries come with their photos (#122), and a photo that
// isn't the one its name says is refused, even when the manifest agrees.
func TestImportDiagPhotos(t *testing.T) {
	keepZone(t)
	cfg, store, now := viewerTestData(t)
	hash, err := SaveDiagPhoto(cfg.LogDir, mustPrep(t, testJPEG(t, 60, 40, 1)))
	if err != nil {
		t.Fatal(err)
	}
	SaveDiagnostics(cfg.LogDir, &DiagFile{Next: 2, Entries: []DiagEntry{{ID: 1, When: now.Add(-time.Minute).Unix(), Photos: []DiagPhoto{{SHA256: hash, Caption: "The lights"}}}}})
	export := func() string {
		t.Helper()
		out := filepath.Join(t.TempDir(), "viewer.zip")
		if err := human.WriteOutput(out, func(w io.Writer) error {
			return WriteViewerExport(w, cfg, store, human.StartOfDay(now).AddDate(0, 0, -1), now.Add(time.Minute), false)
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	file := export()
	im, err := OpenImport(file)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	logDir := filepath.Join(t.TempDir(), "imported")
	if err := im.WriteLogs(logDir); err != nil {
		t.Fatal(err)
	}
	es := LoadDiagnostics(logDir)
	if len(es) != 1 || len(es[0].Photos) != 1 || es[0].Photos[0].Caption != "The lights" {
		t.Fatalf("the entries: %+v", es)
	}
	want, _ := ReadDiagPhoto(cfg.LogDir, hash)
	if got, err := ReadDiagPhoto(logDir, hash); err != nil || !bytes.Equal(got, want) {
		t.Errorf("the photo didn't come with its entry: %v", err)
	}

	zr, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	other := strings.Repeat("0a", 32)
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		files[strings.ReplaceAll(f.Name, hash, other)] = string(body)
	}
	files[viewerManifest] = strings.ReplaceAll(files[viewerManifest], "/"+hash+".jpg", "/"+other+".jpg")
	if _, err := OpenImport(writeTestZip(t, files)); err == nil || !strings.Contains(err.Error(), "isn't the photo its name says") {
		t.Errorf("a photo under another's name: %v", err)
	}
}
