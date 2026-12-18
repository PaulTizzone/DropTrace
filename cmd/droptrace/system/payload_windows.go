// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Handing the desktop app's changes to its elevated helper.
//
// The Settings page's changes (which may hold a webhook URL or web password
// someone just typed) can't go on the helper's command line: EDR and process
// auditing record command lines. UAC can't pass a pipe across the elevation
// either, and the helper may run as another user (an administrator's
// credentials typed into UAC) who can't read the person's temp folder. So the
// app writes them to a file of its own in C:\ProgramData\DropTrace\pending,
// a folder where Users may only add files (not list or open anyone else's),
// and passes "@<name>". The helper reads the file and deletes it straight away.

// sddlPending: SYSTEM and Administrators everything; Users may add files and
// pass through, but not list the folder; each file belongs to whoever made it
// (CREATOR OWNER), plus SYSTEM and Administrators.
// The settings helper (#80) may change it too, as it may every DropTrace
// folder, since saving its permissions again is part of a save.
var sddlPending = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;;0x1000a2;;;BU)(A;OICIIO;FA;;;CO)" + platform.SettingsACE()

// PendingMaxAge is how old a payload file may be. It's written just before
// the UAC prompt shows, so this is how long someone has to answer it
// (enough to fetch an administrator to type their password).
const PendingMaxAge = 5 * time.Minute

var pendingName = regexp.MustCompile(`^[0-9a-f]{32}\.json$`)

func PendingDir() string { return filepath.Join(config.DataDir(), "pending") }

// preparePending creates the pending folder (elevated), clearing old files.
func preparePending() error {
	dir := PendingDir()
	if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() || err == nil && isReparse(dir) {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := platform.SetFolderSDDL(dir, sddlPending); err != nil {
		return fmt.Errorf("setting permissions on %s: %v", dir, err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > PendingMaxAge {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return nil
}

// ElevatedPayload is the argument the app passes its elevated helper for b:
// "@<file>" when the pending folder can be written, otherwise the base64 on
// the command line, but never when b holds a secret (secret is true).
func ElevatedPayload(b []byte, secret bool) (arg string, cleanup func(), err error) {
	cleanup = func() {}
	name, err := writePending(b)
	if err == nil {
		path := filepath.Join(PendingDir(), name)
		return "@" + name, func() { os.Remove(path) }, nil
	}
	if secret {
		return "", cleanup, fmt.Errorf("couldn't hand the settings to the administrator prompt safely (%v), so nothing was saved. Repair DropTrace in Apps & features, or use `droptrace set --stdin` as an administrator", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), cleanup, nil
}

func writePending(b []byte) (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	name := hex.EncodeToString(id[:]) + ".json"
	f, err := os.OpenFile(filepath.Join(PendingDir(), name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(filepath.Join(PendingDir(), name))
		return "", err
	}
	return name, nil
}

// ReadPending is the helper's side of "@<name>": only a plain, recent file
// directly in the pending folder, read once and deleted.
func ReadPending(name string) ([]byte, error) {
	if !pendingName.MatchString(name) {
		return nil, errors.New("bad payload name")
	}
	dir := PendingDir()
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || isReparse(dir) {
		return nil, errors.New("the pending folder isn't a plain folder")
	}
	path := filepath.Join(dir, name)
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	defer os.Remove(path)
	if !fi.Mode().IsRegular() || isReparse(path) {
		return nil, errors.New("the payload isn't a plain file")
	}
	if age := time.Since(fi.ModTime()); age > PendingMaxAge || age < -time.Minute {
		return nil, errors.New("the payload is too old")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 16<<20))
}

// isReparse reports whether path is a reparse point (a link or junction),
// without following it.
func isReparse(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return true
	}
	attr, err := syscall.GetFileAttributes(p)
	if err != nil {
		return false
	}
	return attr&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
