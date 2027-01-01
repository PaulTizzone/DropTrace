// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Saving from the web page (#80, dev-docs/design/web-page.md). The service
// checks a save with WebSaveCheck before asking the root helper, and the
// helper checks it again against the files as they are: neither trusts the
// page, and the helper doesn't trust the service.

// webFixed can't be changed from the web page at all: saving from the page
// itself, the files the service reads as its certificate, and what the
// firewall rule follows (the helper doesn't touch the firewall: on Windows
// its restricted token can't). A password hash is only ever made from a
// typed password (WEB_PASSWORD).
var webFixed = map[string]string{ // #nosec G101 -- messages naming the settings, not credentials
	"WEB_SETTINGS":        "saving from the web page is turned on or off only on the computer itself",
	"WEB_CERT":            "the certificate's files can be changed only on the computer itself",
	"WEB_KEY":             "the certificate's files can be changed only on the computer itself",
	"WEB_PASSWORD_HASH":   "type the new password instead: a hash can't be pasted in from the web page",
	"WEB_TLS":             "HTTPS is turned on or off only on the computer itself",
	"WEB_PORT":            "the web page's port (and the firewall rule for it) is changed only on the computer itself",
	"WEB_REDIRECT_PORT":   "the web page's ports (and the firewall rule for them) are changed only on the computer itself",
	"WEB_FIREWALL":        "the firewall rule is changed only on the computer itself",
	"UPDATE_AUTO":         autoUpdateWeb,
	"UPDATE_WHEN":         autoUpdateWeb,
	"UPDATE_SECURITY_NOW": autoUpdateWeb,
	"UPDATE_DELAY":        autoUpdateWeb,
	"WEB_TOTP_SECRET":     "two-step sign-in is set up with its own steps (Two-step sign-in), never as a setting",
	"WEB_RECOVERY_CODES":  "recovery codes are made with Two-step sign-in's own steps, never as a setting",
}

const autoUpdateWeb = "automatic updates are set up only on the computer itself: the web page never decides what's installed"

// WebFixed are the settings the web page can't change, and why, for the
// page to show them read-only.
func WebFixed() map[string]string {
	out := map[string]string{}
	for k, v := range webFixed {
		out[k] = v
	}
	return out
}

// WebSaveCheck says which of changes the web page may not save, and why
// (nothing when all of them may be saved). cur is the profile's current
// values, as ReadConfigSet's Merged gives them.
func WebSaveCheck(changes, cur map[string]string) map[string]string {
	bad := map[string]string{}
	for k, v := range changes {
		v = strings.TrimSpace(v)
		if k == ClearRemovedKey {
			continue // takes out removed settings' lines only
		}
		if k != PlainPasswordKey && !IsKnownKey(k) {
			bad[k] = "not a setting"
			continue
		}
		if why, ok := webFixed[k]; ok {
			if v != strings.TrimSpace(cur[k]) {
				bad[k] = why
			}
			continue
		}
		switch k {
		case "WEB_NO_LOGIN":
			if !strings.EqualFold(v, "no") {
				bad[k] = "the login can be turned off only on the computer itself"
			}
		case PlainPasswordKey:
			if v == "" {
				bad[k] = "the password can be removed only on the computer itself"
			}
		case "LOG_DIR":
			if err := WebLogDirOK(v); err != nil {
				bad[k] = err.Error()
			}
		}
	}
	alertSecretFence(changes, cur, bad)
	return bad
}

// WebLogDirOK says whether the web page may set LOG_DIR to dir: empty (the
// standard place), or one folder directly inside the standard logs folder,
// named as a profile may be (dir/name, written out in full), that isn't a
// link. Anything else could have root make, and hand the service, a folder
// elsewhere on the system. (The service's user owns the logs folder, so
// root reaches it only through open handles: system.FixServiceOwnership.)
func WebLogDirOK(dir string) error {
	if dir == "" {
		return nil
	}
	root := LogRoot()
	outside := fmt.Errorf("from the web page, the logs can go only in a folder directly inside %s, named with letters, numbers, - and _ (or leave it empty for the standard place)", root)
	if filepath.Dir(dir) != root || dir != filepath.Join(root, filepath.Base(dir)) || ValidProfileName(filepath.Base(dir)) != nil {
		return outside
	}
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("can't check %s: %v", dir, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is a link or not a folder", dir)
	}
	return nil
}
