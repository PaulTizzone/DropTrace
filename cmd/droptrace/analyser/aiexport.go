// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// The AI Analysis Export (#61): the data and the logs, with a guide for an
// AI that says how it was measured, and which parts are measurements, which
// calculations, and which DropTrace's conclusions and assumptions. Made to be
// uploaded to an outside AI service, so it leaves out the account holder's
// name and service number, secrets and the system log; the logs are as
// stored. aidocs/log-format.md and logs.md are copies of docs/ (a test
// checks they match).

//go:embed aidocs
var aiDocs embed.FS

const (
	aiExportKind   = "droptrace-ai-export"
	aiExportFormat = 1
)

// AIManifest is the AI export's manifest.json.
type AIManifest struct {
	Kind      string       `json:"kind"`
	Format    int          `json:"format"`
	Version   string       `json:"version"` // the DropTrace that made it
	Made      int64        `json:"made"`
	From      int64        `json:"from"`
	To        int64        `json:"to"`
	Host      string       `json:"host"`
	Profile   string       `json:"profile,omitempty"`
	TimeZone  string       `json:"time_zone,omitempty"` // an IANA name, when this system has one
	UTCOffset int          `json:"utc_offset"`          // seconds east of UTC, at the time of the export
	LeftOut   []string     `json:"left_out"`
	Files     []ViewerFile `json:"files"`
}

// aiLeftOut is what the export never carries, as manifest.json says it.
var aiLeftOut = []string{"the account holder's name (CUSTOMER_NAME)", "the service number (SERVICE_ID)",
	"the alert channels and secrets (the web page's password)", "the web page's settings and the log folder", "the system log"}

// aiExcluded are settings never put in an AI export: the Viewer export's,
// and the person's name and service number.
func aiExcluded(k string) bool {
	return viewerExportExcluded(k) || k == "CUSTOMER_NAME" || k == "SERVICE_ID"
}

// WriteAIExport writes the AI Analysis Export of rep's period.
func WriteAIExport(w io.Writer, cfg *config.Config, store *logstore.Store, rep *Report) error {
	now := time.Now()
	r := *rep // the person's name and service number stay out of every file
	r.Service.Customer, r.Service.ServiceID = "", ""
	host := r.Host
	if host == "" {
		host, _ = os.Hostname()
	}
	_, off := now.Zone()
	man := AIManifest{Kind: aiExportKind, Format: aiExportFormat, Version: about.Version, Made: now.Unix(), From: r.From, To: r.To,
		Host: host, Profile: cfg.Profile, TimeZone: logstore.ZoneIANA(cfg), UTCOffset: off, LeftOut: aiLeftOut}
	if man.To > man.Made {
		man.To = man.Made
	}
	zw := zip.NewWriter(w)
	add := func(name string, rd io.Reader) error {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return err
		}
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(f, h), rd)
		if err != nil {
			return err
		}
		man.Files = append(man.Files, ViewerFile{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))})
		return nil
	}
	addBytes := func(name string, b []byte) error { return add(name, bytes.NewReader(b)) }

	guide, err := aiGuide(&r, host, cfg.Profile, man.TimeZone, now)
	if err != nil {
		return err
	}
	if err := addBytes("README-AI.md", guide); err != nil {
		return err
	}
	for _, f := range [][2]string{{"PROMPT.txt", "aidocs/prompt.txt"}, {"docs/log-format.md", "aidocs/log-format.md"}, {"docs/logs.md", "aidocs/logs.md"}} {
		b, err := aiDocs.ReadFile(f[1])
		if err != nil {
			return err
		}
		if err := addBytes(f[0], b); err != nil {
			return err
		}
	}
	js, _ := json.MarshalIndent(&r, "", " ")
	if err := addBytes("report.json", append(js, '\n')); err != nil {
		return err
	}
	if err := addBytes("summary.txt", []byte(SummaryText(&r))); err != nil {
		return err
	}
	for _, t := range csvTables {
		var b bytes.Buffer
		if err := WriteCSV(&b, t, &r, cfg, store); err != nil {
			return err
		}
		if err := addBytes("tables/"+t+".csv", b.Bytes()); err != nil {
			return err
		}
	}

	// The settings in use, written fresh with each one's explanation.
	files := []string{config.FileCore, config.FileEvents, config.FileReport}
	if o := cfg.Origin; o != nil && o.Partial {
		files = []string{config.FileReport} // logs whose settings weren't known (the scripts')
	}
	for _, file := range files {
		vals := map[string]string{}
		for k, v := range cfg.Raw {
			if config.KeyFile(k) == file && !aiExcluded(k) && !(rep.ServiceHidden && file == config.FileReport) {
				vals[k] = v
			}
		}
		if err := addBytes("config/"+file, []byte(config.DefaultConfigText(file, vals))); err != nil {
			return err
		}
	}

	// Each day's logs as stored, uncompressed (not the system log: ExportExts).
	from, to := time.Unix(r.From, 0), time.Unix(r.To, 0)
	for _, day := range logstore.DaysBetween(logstore.FirstDay(store.Dir, from), to.Add(-time.Second)) {
		for _, ext := range logstore.ExportExts {
			name := logstore.FilePrefix + day + ext
			rc, err := logstore.OpenMaybeGz(filepath.Join(store.Dir, name))
			if err != nil {
				continue
			}
			err = add("logs/"+name, rc)
			rc.Close()
			if err != nil {
				return err
			}
		}
	}
	keep := []string{config.BaselineFile, config.SpeedFile}
	if !rep.ServiceHidden { // the person's own notes (#100)
		keep = append(keep, config.DiagnosticsFile)
	}
	for _, name := range keep {
		if err := addRegular(store.Dir, name, func(rd io.Reader) error { return add("data/"+name, rd) }); err != nil {
			return err
		}
	}

	f, err := zw.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Deflate, Modified: now})
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(man, "", "  ")
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return zw.Close()
}

// aiGuide fills in README-AI.md for this export.
func aiGuide(r *Report, host, profile, iana string, now time.Time) ([]byte, error) {
	text, err := aiDocs.ReadFile("aidocs/guide.md")
	if err != nil {
		return nil, err
	}
	t, err := template.New("guide").Option("missingkey=error").Parse(string(text))
	if err != nil {
		return nil, err
	}
	type layer struct{ Key, Name, Text string }
	var layers []layer
	for _, l := range LayerHelp {
		layers = append(layers, layer{l.Key, LayerNames[l.Key], human.CapFirst(l.Text)})
	}
	zone := r.TZ
	if zone == "" {
		zone, _ = now.Zone()
	}
	if iana != "" && iana != zone {
		zone = iana + " (" + zone + ")"
	}
	link := r.Method.Connection
	if link == "" {
		link = "not known"
	}
	limits := r.Method.LatencyLimits
	if limits == "" {
		limits = "not recorded in these logs"
	}
	targets := strings.Join(r.Targets, ", ")
	if targets == "" {
		targets = "not recorded in these logs"
	}
	var unread []string
	for _, u := range r.Unread {
		if u.Text == "" {
			u.Text = UnreadText(u)
		}
		unread = append(unread, u.Text)
	}
	data := map[string]any{
		"Period": strings.TrimSpace(r.Period), "Zone": zone, "Made": now.Format("2 Jan 2006 15:04 -0700"), "Version": about.Version,
		"Host": host, "Profile": profile, "ISP": r.Service.ISP, "Connection": r.Service.Connection, "Link": link, "Targets": targets,
		"Unread": unread, "Every": human.Secs(time.Duration(r.Method.PingEvery * float64(time.Second))),
		"Timeout": human.Secs(time.Duration(r.Method.PingTimeout * float64(time.Second))), "DropAfter": r.Method.DropText("round"),
		"Layers": layers, "PingNote": PingNote, "Limits": limits,
	}
	if data["Period"] == "" {
		data["Period"] = time.Unix(r.From, 0).Format("2 Jan 2006 15:04") + " to " + time.Unix(r.To, 0).Format("2 Jan 2006 15:04")
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
