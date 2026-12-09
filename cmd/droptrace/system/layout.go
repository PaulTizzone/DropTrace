package system

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// UpgradeAllConfigs upgrades every profile's config files, or just cfgPath
// when it's outside the profiles (--config).
func UpgradeAllConfigs(cfgPath string) ([]string, error) {
	paths := []string{cfgPath}
	if !config.CfgExplicit && config.ProfileOf(cfgPath) != "" {
		paths = nil
		for _, p := range config.ListProfiles() {
			paths = append(paths, config.ProfileConfigPath(p))
		}
	}
	var notes []string
	var firstErr error
	for _, p := range paths {
		n, err := config.UpgradeConfigSet(p)
		notes = append(notes, n...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return notes, firstErr
}

// ---- the install's layout ----

// readLayout is the install's layout number: 0 before layouts were numbered
// (ALPHA-v0.1.0).
func readLayout() int {
	b, err := os.ReadFile(filepath.Join(config.SystemConfigRoot(), config.LayoutFileName))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// UpgradeLayout brings the install's service account, groups and folder
// permissions up to date (install, the MSI, desktop-install; as root or an
// administrator). Each step is safe to run again, so a failed upgrade is
// finished by the next one.
func UpgradeLayout() []string {
	from := readLayout()
	if from > config.LayoutVersion {
		return []string{fmt.Sprintf("warning: this install was set up by a newer DropTrace (layout %d; this version knows up to %d). Install that version again.", from, config.LayoutVersion)}
	}
	var notes []string
	for n := from; n < config.LayoutVersion; n++ {
		notes = append(notes, layoutStep(n)...)
	}
	if from < config.LayoutVersion {
		root := config.SystemConfigRoot()
		if err := os.MkdirAll(root, 0o755); err == nil {
			os.WriteFile(filepath.Join(root, config.LayoutFileName), []byte(strconv.Itoa(config.LayoutVersion)+"\n"), 0o644)
		}
	}
	return notes
}

// UpgradeAtStart upgrades the config files when the monitor starts, where
// it may write them (a foreground run as root; Docker's /config is read-only). Elsewhere install and
// the MSI have done it, and old files are readable anyway, so not being
// allowed to write is no problem; a file from a newer version is said once.
func UpgradeAtStart(cfgPath string) {
	notes, err := config.UpgradeConfigSet(cfgPath)
	for _, n := range notes {
		platform.LogInfo(n)
	}
	if err != nil && strings.Contains(err.Error(), "newer DropTrace") {
		platform.LogWarn(err.Error())
	}
}
