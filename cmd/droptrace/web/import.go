// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// Importing a Viewer export into a new profile: `droptrace import` and the
// desktop apps' Import… (#32; dev-docs/design/architecture.md, "Swapping
// between editions and machines").

// ErrProfileExists ends the error for a profile name that's taken.
var ErrProfileExists = errors.New("pick another name")

// Imported is what an import made.
type Imported struct {
	Name    string // the new profile
	Summary string // what came in: days, period, computer, version
	Zone    string // TIMEZONE set to show the times as recorded, or ""
}

// ImportNameProblem says why name can't be a new profile, or nil.
func ImportNameProblem(name string) error {
	if err := config.ValidProfileName(name); err != nil {
		return err
	}
	if p := config.FindProfile(config.ConfigRoot(), name); p != "" || strings.EqualFold(name, config.DefaultProfile) {
		if p == "" {
			p = config.DefaultProfile
		}
		return fmt.Errorf("there's already a profile called %s: %w", p, ErrProfileExists)
	}
	return nil
}

// ImportExport makes the profile name (empty: named after the computer the
// export came from) from a Viewer export: its settings, and its logs byte
// for byte, each checked against the export's manifest. The caller has the
// rights to make profiles.
func ImportExport(file, name string) (Imported, error) {
	im, err := analyser.OpenImport(file)
	if err != nil {
		return Imported{}, fmt.Errorf("can't import %s: %w", filepath.Base(file), err)
	}
	defer im.Close()
	if name == "" {
		name = im.ProfileName()
	}
	if err := ImportNameProblem(name); err != nil {
		return Imported{}, err
	}
	zone := im.Zone()
	_, err = system.ProfileImport(name, func(cfgPath, logDir string) error {
		if err := im.WriteConfig(cfgPath); err != nil {
			return err
		}
		if zone != "" {
			if err := config.SaveConfigSet(cfgPath, map[string]string{"TIMEZONE": zone}, false); err != nil {
				return err
			}
		}
		if err := im.WriteLogs(logDir); err != nil {
			return err
		}
		store, err := logstore.NewStore(logDir)
		if err != nil {
			return err
		}
		store.System(time.Now(), "NOTE imported "+filepath.Base(file)+", a Viewer export: "+im.Summary()+" (its manifest is "+analyser.ImportedFile+")")
		store.Close()
		return nil
	})
	if err != nil {
		return Imported{}, fmt.Errorf("can't import %s: %w", filepath.Base(file), err)
	}
	return Imported{Name: name, Summary: im.Summary(), Zone: zone}, nil
}

// ImportPick is the desktop apps' Import… once a file is picked: it opens
// the export as this user, so a file that isn't one is refused before any
// administrator prompt, and remembers it for the "import" profile action,
// which imports only the file picked here, never a path from the page.
func (a *App) ImportPick(file string) map[string]any {
	im, err := analyser.OpenImport(file)
	if err != nil {
		return map[string]any{"error": "Can't import " + filepath.Base(file) + ": " + err.Error()}
	}
	defer im.Close()
	a.Mu.Lock()
	a.importFile = file
	a.Mu.Unlock()
	return map[string]any{"file": filepath.Base(file), "name": im.ProfileName(), "summary": im.Summary(), "zone": im.Zone()}
}
