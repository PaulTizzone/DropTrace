// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// What switching profiles automatically (#118, engine/autoswitch.go) needs
// done with rights the service doesn't have. On a system install the
// settings helper does it (websave_cmd.go); in user mode the app itself.

// AutoSwitchAvailable says whether it can work here, and if not, why.
func AutoSwitchAvailable() (bool, string) {
	switch {
	case platform.Docker():
		return false, "in Docker each container keeps to its own profile"
	case config.CfgExplicit:
		return false, "profiles aren't used with --config"
	case platform.UserMode():
		return true, ""
	case WebSaveDir() == "":
		return false, "switching automatically needs systemd or Windows"
	}
	if ok, why := WebSaveAvailable(); !ok {
		return false, why
	}
	return true, ""
}

// TurnAutoSwitch turns it on or off. The service holds results in the standard
// logs folder, which there may not be yet when LOG_DIR is somewhere else.
func TurnAutoSwitch(on bool) error {
	if on {
		if ok, why := AutoSwitchAvailable(); !ok {
			return errors.New(why)
		}
		if err := prepareLogRoot(); err != nil {
			return err
		}
	}
	return config.SetAutoSwitch(on)
}

// AutoProfileUse makes an existing profile the active one, for the monitor
// to restart on. warn says when the firewall is left behind: the helper
// can't change it.
func AutoProfileUse(name string) (warn string, err error) {
	if config.FindProfile(config.ConfigRoot(), name) != name {
		return "", fmt.Errorf("there's no profile called %s", name)
	}
	was, _, _ := config.LoadConfig(config.DefaultConfigPath())
	p, _, err := ProfileUseLater(name)
	if err != nil {
		return "", err
	}
	now, _, err := config.LoadConfig(config.ProfileConfigPath(p))
	if err != nil || platform.UserMode() {
		return "", err
	}
	return firewallLeft(was, now), nil
}

// firewallLeft says what's wrong when the firewall was opened for one
// profile's web page and another's is on other ports.
func firewallLeft(was, now *config.Config) string {
	if was == nil || now == nil || !(was.WebFirewall && was.WebPort > 0 || now.WebFirewall && now.WebPort > 0) {
		return ""
	}
	if was.WebFirewall == now.WebFirewall && was.WebPort == now.WebPort && was.WebRedirect == now.WebRedirect {
		return ""
	}
	return fmt.Sprintf("%s's web page settings differ from %s's, and the firewall wasn't changed with the switch: other computers may not reach the page, and a port opened for %s stays open. An administrator puts it right with: %s profile use %s",
		now.Profile, was.Profile, was.Profile, about.Name, now.Profile)
}

// AutoProfileNew makes an automatic profile from the active one and makes it
// the active one.
func AutoProfileNew(name string) error {
	path, err := config.CreateAutomatic(name, config.ActiveProfile())
	if err != nil {
		return err
	}
	if _, _, err := ProfileUseLater(name); err != nil {
		return errors.Join(err, removeProfile(filepath.Base(filepath.Dir(path))))
	}
	return nil
}

func removeProfile(name string) error { return DeleteProfile(name, false) }

// AutoProfileDrop deletes the settings of an automatic profile whose logs
// were added to another one.
func AutoProfileDrop(name string) error {
	switch p := config.FindProfile(config.ConfigRoot(), name); {
	case p != name:
		return nil // already gone
	case !config.IsAutomatic(name):
		return fmt.Errorf("%s isn't an automatic profile", name)
	case platform.DirExists(config.ProfileLogDir(name)):
		return fmt.Errorf("%s still has its logs", name)
	}
	return DeleteProfile(name, false)
}
