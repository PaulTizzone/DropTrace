// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// CheckLayout keeps the install's layout number (<config root>/layout: its
// service account, groups and folder permissions) for the installers, as
// root or an administrator. A new install writes it; an install laid out by
// another version is refused, since before v1.0 there are no upgrade steps
// (dev-docs/design/releases.md).
func CheckLayout() error { return checkLayoutAt(config.SystemConfigRoot()) }

func checkLayoutAt(root string) error {
	path := filepath.Join(root, config.LayoutFileName)
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(strconv.Itoa(config.LayoutVersion)+"\n"), 0o644)
	}
	if err != nil {
		return err
	}
	got := strings.TrimSpace(string(b))
	if n, err := strconv.Atoi(got); err != nil || n != config.LayoutVersion {
		return fmt.Errorf("this install was set up by another DropTrace version (%s says layout %q, and this version uses layout %d): install the version that set it up", path, got, config.LayoutVersion)
	}
	return nil
}
