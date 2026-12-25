// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package system

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// ProtectSecrets gives every profile's secrets.conf, and the web page's key,
// to the service's user (0600), for an install that had them as root's.
func ProtectSecrets() {
	paths := []string{}
	for _, p := range config.ListProfiles() {
		paths = append(paths, config.ConfigPaths(config.ProfileConfigPath(p))[config.FileSecrets])
	}
	if config.CfgExplicit {
		paths = []string{config.ConfigPaths(config.DefaultConfigPath())[config.FileSecrets]}
	}
	paths = append(paths, filepath.Join(config.ConfigRoot(), config.KeyFileName))
	for _, p := range paths {
		if human.FileExists(p) {
			if err := platform.ProtectSecretFile(p); err != nil {
				platform.LogWarn("couldn't make " + p + " readable by the service and root only: " + err.Error())
			}
		}
	}
}

// ServiceControl starts, stops or restarts the installed service.
func ServiceControl(action string) error {
	var err error
	switch platform.DetectInit() {
	case "systemd":
		err = platform.RunQuiet("systemctl", action, about.Name)
	case "openrc":
		err = platform.RunQuiet("rc-service", about.Name, action)
	case "runit":
		a := map[string]string{"start": "up", "stop": "down", "restart": "restart"}[action]
		err = platform.RunQuiet("sv", a, about.Name)
	case "sysv":
		err = platform.RunQuiet(platform.SysvScript, action)
	default:
		err = fmt.Errorf("there's no service to %s here; use \"%s run\"", action, about.Name)
	}
	return err
}

// ---- profiles (config/profile.go) ----

func ProfileAdmin() bool { return platform.UserMode() || os.Geteuid() == 0 }

func AdminHint() string { return "Run it with sudo." }

// prepareProfile makes a profile's log folder before the service uses it.
func prepareProfile(cfg *config.Config) error {
	if _, err := EnsureSelfSigned(cfg); err != nil {
		platform.LogWarn("making the web page's certificate failed: " + err.Error())
	}
	if err := os.MkdirAll(cfg.LogDir, 0o750); err != nil {
		return err
	}
	if _, err := SyncFirewall(cfg); err != nil {
		platform.LogWarn(err.Error())
	}
	// The service starts on this profile next: give it its files first.
	ProtectSecrets()
	FixServiceOwnership()
	return nil
}

// prepareLogRoot makes the standard logs folder, the service's own.
func prepareLogRoot() error {
	if platform.DirExists(config.LogRoot()) {
		return nil
	}
	if err := os.MkdirAll(config.LogRoot(), 0o750); err != nil {
		return err
	}
	FixServiceOwnership()
	return nil
}

func profileServiceRunning() bool {
	return !platform.UserMode() && platform.ServiceStateText() == "running"
}

func profileServiceStop() error  { return ServiceControl("stop") }
func profileServiceStart() error { return ServiceControl("start") }

// SafeServicePath is a path that can go into a unit file or shell script
// without quoting: an absolute path of letters, numbers and / . _ - only.
func SafeServicePath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-", c)) {
			return false
		}
	}
	return true
}
