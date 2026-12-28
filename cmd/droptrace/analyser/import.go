// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// ImportedFile is the Viewer export's manifest, kept beside an imported
// profile's logs: where they came from, and each file's SHA-256 as it was
// exported.
const ImportedFile = config.ImportedFile

// Import is a Viewer export unpacked and checked, ready to become a profile
// (`droptrace import`; dev-docs/design/architecture.md, "Swapping").
type Import struct {
	Manifest ViewerManifest
	Days     []logstore.DayFile
	Cfg      *config.Config // its settings, as they'll be in the profile
	dir      string         // the temporary folder: config/, logs/, manifest.json
}

// OpenImport unpacks a Viewer export and checks it: every file must match
// the manifest (they're evidence), the logs must be in the current format
// and the settings must load. Anything else is refused.
func OpenImport(file string) (*Import, error) {
	fi, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	notExport := fmt.Errorf("%s isn't a Viewer export: only those can be imported (open it with `droptrace viewer` instead)", filepath.Base(file))
	if fi.IsDir() {
		return nil, notExport
	}
	cleanOldViewerTemps()
	dir, err := os.MkdirTemp("", viewerTempPrefix)
	if err != nil {
		return nil, err
	}
	im := &Import{dir: dir}
	ok := false
	defer func() {
		if !ok {
			im.Close()
		}
	}()
	u := &unpacker{dir: dir, sums: map[string]string{}, srcName: map[string]string{}}
	if err := u.fromZip(file); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, viewerManifest))
	if err != nil || json.Unmarshal(b, &im.Manifest) != nil || im.Manifest.Kind != viewerExportKind {
		return nil, notExport
	}
	man := &im.Manifest
	if man.Format != viewerExportFormat {
		return nil, fmt.Errorf("it was made by another DropTrace version (%s, Viewer export format %d), and this version imports format %d only", man.Version, man.Format, viewerExportFormat)
	}
	v := &ViewerSource{}
	v.checkManifest(man, u)
	v.checkPhotos(u)
	if len(v.Info.Problems) > 0 {
		return nil, fmt.Errorf("its files don't match its manifest, so it can't be imported as evidence (open it with `droptrace viewer` to see it):\n  %s", strings.Join(v.Info.Problems, "\n  "))
	}
	logDir := filepath.Join(dir, "logs")
	im.Days = logstore.ListDays(logDir)
	if len(im.Days) == 0 {
		return nil, errors.New("there are no DropTrace logs in it")
	}
	if err := checkLogFormats(logDir, im.Days, "DropTrace"); err != nil {
		return nil, err
	}
	set, err := config.ReadConfigSet(filepath.Join(dir, "config", config.FileCore))
	if err != nil {
		return nil, err
	}
	if !set.Exists(config.FileCore) {
		return nil, errors.New("its settings aren't in it (a Viewer export from the scripts): it can't become a profile")
	}
	if im.Cfg, err = config.BuildConfig(set.All, false); err != nil {
		return nil, fmt.Errorf("its settings have problems:\n%s", err)
	}
	ok = true
	return im, nil
}

// Close removes the temporary folder.
func (im *Import) Close() {
	if im != nil && im.dir != "" {
		os.RemoveAll(im.dir)
	}
}

// ProfileName is the profile an import makes by default: the computer it
// came from, as a valid profile name.
func (im *Import) ProfileName() string {
	var b strings.Builder
	for _, r := range im.Manifest.Host {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) > config.MaxProfileName {
		name = strings.TrimRight(name[:config.MaxProfileName], "-")
	}
	if name == "" || config.ValidProfileName(name) != nil {
		return "imported"
	}
	return name
}

// Zone is the export's time zone, when its profile should set TIMEZONE to
// show the times as they were recorded: the settings leave TIMEZONE empty,
// and the export's zone isn't this computer's (by name, or where this
// system's has none, by its offsets now and in six months).
func (im *Import) Zone() string {
	name := im.Manifest.TimeZone
	if name == "" || im.Cfg.Timezone != "" {
		return ""
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return ""
	}
	if here := logstore.ZoneIANA(nil); here != "" {
		if here == name {
			return ""
		}
		return name
	}
	now := time.Now()
	for _, t := range []time.Time{now, now.AddDate(0, 6, 0)} {
		_, a := t.In(loc).Zone()
		_, b := t.Zone()
		if a != b {
			return name
		}
	}
	return ""
}

// WriteConfig puts the export's settings files into a profile's folder
// (cfgPath is its droptrace.conf), as they are. A Viewer export never holds
// secrets, LOG_DIR or the web page's settings.
func (im *Import) WriteConfig(cfgPath string) error {
	for _, file := range []string{config.FileCore, config.FileEvents, config.FileReport} {
		b, err := os.ReadFile(filepath.Join(im.dir, "config", file))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(cfgPath), file), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// WriteLogs copies the export's logs into a new log folder, byte for byte
// (they're evidence), with the Diagnostics photos (#122) and its manifest as
// ImportedFile. It never replaces a file: logDir must be new or empty.
func (im *Import) WriteLogs(logDir string) error {
	if entries, err := os.ReadDir(logDir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s already has files in it: import into a profile with a new name (--name)", logDir)
	}
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		return err
	}
	src := filepath.Join(im.dir, "logs")
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	cp := func(from, to string) error {
		in, err := os.Open(from)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if err := cp(filepath.Join(src, e.Name()), filepath.Join(logDir, e.Name())); err != nil {
			return err
		}
	}
	photos, err := os.ReadDir(filepath.Join(src, config.DiagPhotosDir))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range photos {
		if !e.Type().IsRegular() || !logstore.OwnPhotoFile(e.Name()) {
			continue
		}
		if err := os.MkdirAll(filepath.Join(logDir, config.DiagPhotosDir), 0o750); err != nil {
			return err
		}
		if err := cp(filepath.Join(src, config.DiagPhotosDir, e.Name()), filepath.Join(logDir, config.DiagPhotosDir, e.Name())); err != nil {
			return err
		}
	}
	return cp(filepath.Join(im.dir, viewerManifest), filepath.Join(logDir, ImportedFile))
}

// Summary is one line about what's being imported: "12 days, 1 Nov 2026
// to 12 Nov 2026, recorded on office-pc by DropTrace v0.4.0-beta".
func (im *Import) Summary() string {
	m := im.Manifest
	from, to := time.Unix(m.From, 0), time.Unix(m.To, 0)
	if loc, err := time.LoadLocation(m.TimeZone); err == nil && m.TimeZone != "" {
		from, to = from.In(loc), to.In(loc)
	}
	host := m.Host
	if host == "" {
		host = "an unnamed computer"
	}
	days := fmt.Sprintf("%d days", len(im.Days))
	if len(im.Days) == 1 {
		days = "1 day"
	}
	return fmt.Sprintf("%s, %s to %s, recorded on %s by DropTrace %s", days, from.Format("2 Jan 2006"), to.Format("2 Jan 2006"), host, m.Version)
}
