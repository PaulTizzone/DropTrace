// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The AI export (#61) carries the guide, the data, the settings and the logs
// as stored, each file in its manifest with its SHA-256; never the person's
// name or service number, a secret, the web page's settings or the system
// log.
func TestAIExport(t *testing.T) {
	keepZone(t)
	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	os.MkdirAll(logDir, 0o755)
	cfgPath := filepath.Join(dir, "droptrace.conf")
	if err := config.SaveConfigSet(cfgPath, map[string]string{"TARGETS": "8.8.8.8 Google, 1.1.1.1 Cloudflare", "LOG_DIR": logDir,
		"ISP_NAME": "Test ISP", "CONNECTION_TYPE": "FTTN", "CUSTOMER_NAME": "Jo Citizen", "SERVICE_ID": "SVC-98765",
		"ALERT_1_URL": "https://ntfy.sh/secret-topic", "WEB_USER": "admin", "WEB_PASSWORD": "a long test password"}, true); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	// Midday yesterday: writeDropout writes the 40 minutes before it, which
	// at 00:00 would all be in the day before the one checked below.
	now := human.StartOfDay(time.Now()).Add(-12 * time.Hour)
	writeDropout(t, cfg, now)
	store := &logstore.Store{Dir: cfg.LogDir}
	SaveBaseline(cfg.LogDir, &Baseline{Measured: now.Unix() - 86400, Connection: "wired"})
	day := now.Format(human.DayFormat)
	os.WriteFile(filepath.Join(logDir, logstore.FilePrefix+day+logstore.SystemExt), []byte("[x] WEB LOGIN admin from 192.0.2.77\n"), 0o644)

	from, to := human.StartOfDay(now).AddDate(0, 0, -1), now.Add(time.Minute)
	rep := BuildReport(cfg, store, from, to, nil)
	if rep.Service.Customer != "Jo Citizen" {
		t.Fatalf("the test's report has no account holder: %+v", rep.Service)
	}
	var b bytes.Buffer
	if err := WriteAIExport(&b, cfg, store, rep); err != nil {
		t.Fatal(err)
	}
	if rep.Service.Customer != "Jo Citizen" || rep.Service.ServiceID != "SVC-98765" {
		t.Errorf("the export changed the report it was given: %+v", rep.Service)
	}
	zr, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = body
		for _, bad := range []string{"Jo Citizen", "SVC-98765", "secret-topic", "a long test password", `WEB_USER="admin"`, "192.0.2.77", logDir} {
			if bytes.Contains(body, []byte(bad)) {
				t.Errorf("%s holds %q", f.Name, bad)
			}
		}
	}
	for _, name := range []string{"README-AI.md", "PROMPT.txt", "manifest.json", "report.json", "summary.txt", "tables/incidents.csv", "tables/events.csv",
		"tables/minutes.csv", "tables/speedtests.csv", "config/droptrace.conf", "config/events.conf", "config/report.conf",
		"docs/log-format.md", "docs/logs.md", "data/baseline.json", "logs/" + logstore.FilePrefix + day + logstore.RawExt} {
		if files[name] == nil {
			t.Errorf("no %s", name)
		}
	}
	for name := range files {
		if strings.HasSuffix(name, logstore.SystemExt) {
			t.Errorf("the system log is in it: %s", name)
		}
	}

	// The raw log exactly as stored.
	raw, _ := os.ReadFile(filepath.Join(logDir, logstore.FilePrefix+day+logstore.RawExt))
	if got := files["logs/"+logstore.FilePrefix+day+logstore.RawExt]; !bytes.Equal(got, raw) {
		t.Errorf("the raw log differs from what's stored (%d vs %d bytes)", len(got), len(raw))
	}

	// The guide is filled in, with what's left out and the ISP kept.
	guide := string(files["README-AI.md"])
	for _, want := range []string{"Test ISP", "FTTN", "8.8.8.8", "Left out on purpose", "Router to ISP", "wired"} {
		if !strings.Contains(guide, want) {
			t.Errorf("the guide doesn't say %q", want)
		}
	}
	if strings.Contains(guide, "{{") || strings.Contains(guide, "<no value>") {
		t.Error("the guide has an unfilled field")
	}
	if !bytes.Contains(files["config/report.conf"], []byte(`ISP_NAME="Test ISP"`)) {
		t.Error("report.conf lost the ISP")
	}

	// report.json reads back, without the name and service number.
	var r Report
	if err := json.Unmarshal(files["report.json"], &r); err != nil || r.Totals.Dropouts != rep.Totals.Dropouts || r.Service.ISP != "Test ISP" {
		t.Errorf("report.json: %v %+v", err, r.Service)
	}

	// The manifest lists every other file with its size and SHA-256.
	var man AIManifest
	if err := json.Unmarshal(files["manifest.json"], &man); err != nil || man.Kind != aiExportKind || man.Format != aiExportFormat || len(man.LeftOut) == 0 {
		t.Fatalf("manifest: %v %+v", err, man)
	}
	if len(man.Files) != len(files)-1 {
		t.Errorf("the manifest lists %d files of %d", len(man.Files), len(files)-1)
	}
	for _, f := range man.Files {
		sum := sha256.Sum256(files[f.Name])
		if hex.EncodeToString(sum[:]) != f.SHA256 || int64(len(files[f.Name])) != f.Size {
			t.Errorf("%s: the manifest's size or SHA-256 doesn't match", f.Name)
		}
	}
}

// The guide's copies of the log docs match docs/ (copy them over when docs/
// changes: cp docs/log-format.md docs/logs.md cmd/droptrace/analyser/aidocs/).
func TestAIDocsMatch(t *testing.T) {
	for _, name := range []string{"log-format.md", "logs.md"} {
		want, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", name))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := aiDocs.ReadFile("aidocs/" + name)
		if !bytes.Equal(got, want) {
			t.Errorf("aidocs/%s differs from docs/%s: cp docs/log-format.md docs/logs.md cmd/droptrace/analyser/aidocs/", name, name)
		}
	}
}

// Every layer a verdict can have is explained, in the PDF and the guide.
func TestLayerHelp(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range LayerHelp {
		seen[l.Key] = true
	}
	for k := range LayerNames {
		if !seen[k] {
			t.Errorf("no help for %s", k)
		}
	}
}
