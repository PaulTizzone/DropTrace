package main

// The DropTrace Viewer export: a ZIP with exactly what the Viewer needs to
// show the same dashboard somewhere else (docs/viewer.md):
//
//   manifest.json          what made it, the period, the time zone, and each
//                          file's size and SHA-256
//   config/droptrace.conf  the settings in use (no secrets, no LOG_DIR,
//   config/events.conf     no web page login)
//   config/report.conf     the service details for the ISP report
//   logs/                  every log and data file for each day, as stored
//                          (finished days stay .gz), plus baseline.json and
//                          speedtests.json
//
// The scripts write the same layout with only logs/ and the manifest.
// viewerExportFormat goes up whenever the layout or manifest changes in a way
// an older Viewer can't read; the Viewer reads every format up to its own.

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	viewerExportKind   = "droptrace-viewer-export"
	viewerExportFormat = 1
	viewerManifest     = "manifest.json"
)

// ViewerManifest is manifest.json.
type ViewerManifest struct {
	Kind      string       `json:"kind"`
	Format    int          `json:"format"`
	Version   string       `json:"version"` // the DropTrace that made it
	Edition   string       `json:"edition"` // app or scripts
	Made      int64        `json:"made"`
	From      int64        `json:"from"`
	To        int64        `json:"to"`
	Host      string       `json:"host"`
	Profile   string       `json:"profile,omitempty"`
	TimeZone  string       `json:"time_zone,omitempty"` // an IANA name, when this system has one
	ZoneName  string       `json:"zone_name,omitempty"` // e.g. AEDT, at the time of the export
	UTCOffset int          `json:"utc_offset"`          // seconds east of UTC, at the time of the export
	Files     []ViewerFile `json:"files"`
}

// ViewerFile is one file in the export, so it can be checked.
type ViewerFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// viewerExportExcluded are settings never put in a Viewer export: secrets,
// where the logs were, and the web page's login.
func viewerExportExcluded(k string) bool {
	return isSecretKey(k) || k == "LOG_DIR" || strings.HasPrefix(k, "WEB_")
}

// zoneIANA is this system's time zone as an IANA name, or "" when it can't
// be told (Windows, or a zone without a name).
func zoneIANA(cfg *Config) string {
	if cfg != nil && cfg.Timezone != "" {
		return cfg.Timezone
	}
	if tz := os.Getenv("TZ"); tz != "" && !strings.HasPrefix(tz, ":") {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if runtime.GOOS == "windows" {
		return ""
	}
	if p, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(p, "zoneinfo/"); ok {
			if _, err := time.LoadLocation(name); err == nil {
				return name
			}
		}
	}
	return ""
}

// writeViewerExport writes the Viewer export for the days from..to.
// hideService leaves report.conf's details out (the web page with no login).
func writeViewerExport(w io.Writer, cfg *Config, store *Store, from, to time.Time, hideService bool) error {
	now := time.Now()
	host, _ := os.Hostname()
	zone, off := now.Zone()
	man := ViewerManifest{Kind: viewerExportKind, Format: viewerExportFormat, Version: version, Edition: "app", Made: now.Unix(),
		From: from.Unix(), To: to.Unix(), Host: host, Profile: cfg.Profile, TimeZone: zoneIANA(cfg), ZoneName: zone, UTCOffset: off}
	o := cfg.Origin
	if o != nil {
		// Exported again from the Viewer: it's still the other computer's
		// logs, in its time zone, from the version that recorded them.
		man.Host, man.Edition, man.TimeZone = o.Host, o.Edition, ""
		if o.Version != "" {
			man.Version = o.Version
		}
		if man.Edition == "" {
			man.Edition = "app"
		}
		if n := time.Local.String(); n != "Local" && !strings.HasPrefix(n, "UTC") {
			if _, err := time.LoadLocation(n); err == nil {
				man.TimeZone = n
			}
		}
	}
	if man.To > man.Made {
		man.To = man.Made
	}
	zw := zip.NewWriter(w)
	add := func(name string, r io.Reader, compress bool) error {
		method := zip.Deflate
		if !compress {
			method = zip.Store // already gzipped
		}
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: now})
		if err != nil {
			return err
		}
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(f, h), r)
		if err != nil {
			return err
		}
		man.Files = append(man.Files, ViewerFile{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))})
		return nil
	}

	// The settings in use, written fresh in the current format. Logs whose
	// settings weren't known (the scripts) keep only their service details.
	files := []string{fileCore, fileEvents, fileReport}
	if o != nil && o.Partial {
		files = []string{fileReport}
	}
	for _, file := range files {
		vals := map[string]string{}
		for k, v := range cfg.Raw {
			if keyFile(k) != file || viewerExportExcluded(k) || (hideService && file == fileReport) {
				continue
			}
			vals[k] = v
		}
		if err := add("config/"+file, strings.NewReader(defaultConfigText(file, vals)), true); err != nil {
			return err
		}
	}

	// Every file for each day, exactly as stored.
	for _, day := range daysBetween(firstDay(store.dir, from), to.Add(-time.Second)) {
		for _, ext := range []string{".log", ".hits.log", ".details.log", ".events.log", ".jsonl"} {
			if ext == ".jsonl" && o != nil && o.Rebuilt[day] {
				continue // made by the Viewer from the .log, which is what was recorded
			}
			for _, name := range []string{filePrefix + day + ext, filePrefix + day + ext + ".gz"} {
				if err := addRegular(store.dir, name, func(r io.Reader) error { return add("logs/"+name, r, !strings.HasSuffix(name, ".gz")) }); err != nil {
					return err
				}
			}
		}
	}
	for _, name := range []string{baselineFile, speedFile} {
		if err := addRegular(store.dir, name, func(r io.Reader) error { return add("logs/"+name, r, true) }); err != nil {
			return err
		}
	}

	f, err := zw.CreateHeader(&zip.FileHeader{Name: viewerManifest, Method: zip.Deflate, Modified: now})
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(man, "", "  ")
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	readme := "This ZIP is a DropTrace Viewer export. Open it with the DropTrace Viewer\n" +
		"(droptrace-viewer) to see the same dashboard as the app: Overview, Details,\n" +
		"Logs and Export. Nothing in it needs installing.\n\n" +
		"manifest.json  what made it, the period, the time zone, and each file's SHA-256\n" +
		"config/        the settings in use (no passwords or webhook address)\n" +
		"logs/          the logs and data for each day, and the connection's baseline\n\n" +
		"More: https://github.com/PaulTizzone/droptrace/blob/main/docs/viewer.md\n"
	if f, err = zw.CreateHeader(&zip.FileHeader{Name: "README.txt", Method: zip.Deflate, Modified: now}); err == nil {
		_, err = io.WriteString(f, readme)
	}
	if err != nil {
		return err
	}
	return zw.Close()
}

// addRegular passes a regular file in dir to fn. A missing file is skipped;
// a link or anything else that isn't a plain file is never followed.
func addRegular(dir, name string, fn func(io.Reader) error) error {
	p := filepath.Join(dir, name)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil // can't be read (permissions): left out, like the other exports
	}
	defer f.Close()
	return fn(f)
}
