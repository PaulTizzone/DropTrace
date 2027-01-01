// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// DeleteProfile removes a profile's config folder and, with logs, its log
// folder. "default" and the active profile can't be deleted.
func DeleteProfile(name string, logs bool) error {
	p := config.FindProfile(config.ConfigRoot(), name)
	switch {
	case p == "":
		return fmt.Errorf("there's no profile called %s", name)
	case p == config.DefaultProfile:
		return errors.New(`"default" can't be deleted`)
	case p == config.ActiveProfile():
		return fmt.Errorf("%s is the active profile: switch to another one first", p)
	}
	if logs {
		if cfg, _, _ := config.LoadConfig(config.ProfileConfigPath(p)); cfg != nil && cfg.LogDir != config.ProfileLogDir(p) {
			logstore.RemoveOwnLogFiles(cfg.LogDir) // a LOG_DIR of its own: only our files
		}
		if err := os.RemoveAll(config.ProfileLogDir(p)); err != nil {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(config.ProfilesRoot(config.ConfigRoot()), p))
}

// ProfileNew makes a profile and readies its log folder.
func ProfileNew(name, from string) (string, error) {
	path, err := config.CreateProfile(name, from)
	if err != nil {
		return "", err
	}
	if cfg, _, err := config.LoadConfig(path); err == nil {
		if err := prepareProfile(cfg); err != nil {
			platform.LogWarn(err.Error())
		}
	}
	return path, nil
}

// ProfileImport makes a profile from an import (`droptrace import`): it's
// made with the standard settings, fill writes its settings and logs (given
// its droptrace.conf and its log folder), then its folders are readied as
// for any new profile. If fill fails, nothing is left behind.
func ProfileImport(name string, fill func(cfgPath, logDir string) error) (string, error) {
	logDir := config.ProfileLogDir(name)
	if entries, err := os.ReadDir(logDir); err == nil && len(entries) > 0 {
		return "", fmt.Errorf("there's already a log folder %s (from a profile deleted without its logs?): pick another name", logDir)
	}
	path, err := config.CreateProfile(name, "")
	if err != nil {
		return "", err
	}
	if cfg, _, err := config.LoadConfig(path); err == nil {
		logDir = cfg.LogDir
	}
	_, statErr := os.Stat(logDir)
	auto := config.AutoUpdateValues(path) // this install's: never what the export says
	err = fill(path, logDir)
	if err == nil {
		err = config.SaveConfigSet(path, auto, false)
	}
	if err != nil {
		os.RemoveAll(filepath.Dir(path))
		if os.IsNotExist(statErr) {
			os.RemoveAll(logDir)
		}
		return "", err
	}
	if cfg, _, err := config.LoadConfig(path); err == nil {
		if err := prepareProfile(cfg); err != nil {
			platform.LogWarn(err.Error())
		}
	}
	return path, nil
}

// ProfileUse makes a profile the active one and restarts the service, if
// it's running, so it monitors that profile. It refuses a profile whose
// settings have problems, as the service couldn't start with them.
func ProfileUse(name string) (string, bool, error) {
	p, old, err := ProfileUseLater(name)
	if err != nil {
		return "", false, err
	}
	if p == old || !profileServiceRunning() {
		return p, false, nil
	}
	if err := profileServiceStop(); err == nil {
		err = profileServiceStart()
		if err != nil {
			return p, false, fmt.Errorf("switched to %s, but the service didn't start again: %v", p, err)
		}
	} else {
		return p, false, fmt.Errorf("switched to %s, but the service didn't restart: %v", p, err)
	}
	return p, true, nil
}

// ProfileUseLater makes a profile the active one without restarting the
// service (the web page's helper restarts it once it has answered, #80). It
// returns the profile's name and the one active before.
func ProfileUseLater(name string) (string, string, error) {
	p := config.FindProfile(config.ConfigRoot(), name)
	if p == "" {
		return "", "", fmt.Errorf("there's no profile called %s", name)
	}
	path := config.ProfileConfigPath(p)
	if p == config.DefaultProfile && !human.FileExists(path) {
		if err := config.SaveConfigSet(path, nil, true); err != nil {
			return "", "", err
		}
	}
	cfg, _, err := config.LoadConfig(path)
	if err != nil {
		return "", "", fmt.Errorf("%s's settings have problems, so it can't be monitored:\n%s", p, human.Indent(err.Error()))
	}
	if err := prepareProfile(cfg); err != nil {
		platform.LogWarn(err.Error())
	}
	old := config.ActiveProfile()
	if err := config.SetActiveProfile(p); err != nil {
		return "", "", err
	}
	platform.LogInfo("Active profile: " + p + " (was " + old + ")")
	return p, old, nil
}

// ProfileRename renames a profile, stopping the service around it when it's
// the active one (its log files are open).
func ProfileRename(oldName, newName string) error {
	src := config.FindProfile(config.ConfigRoot(), oldName)
	running := src != "" && src == config.ActiveProfile() && profileServiceRunning()
	if running {
		if err := profileServiceStop(); err != nil {
			return fmt.Errorf("the service didn't stop, so nothing was renamed: %v", err)
		}
	}
	err := config.RenameProfile(oldName, newName)
	if running {
		if e := profileServiceStart(); e != nil && err == nil {
			err = fmt.Errorf("renamed, but the service didn't start again: %v", e)
		}
	}
	return err
}
