// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The web page's settings helper on Linux (#80): systemd only. The path
// unit droptrace-settings.path starts droptrace-settings.service (root,
// confined by systemd to DropTrace's own folders) when a request arrives.
//
//	/var/lib/droptrace              root's, 0755
//	web-settings                    root's, 0755 (the service can't swap its folders)
//	web-settings/in                 the service's user, 0700: it adds requests
//	web-settings/out                root, group droptrace, 0750: the helper's answers

const webSaveRoot = "/var/lib/droptrace/web-settings"

// WebSaveDir is the requests' folder, or "" where the web page can't save
// (no systemd, Docker, user mode).
func WebSaveDir() string {
	if platform.Docker() || platform.UserMode() || platform.DetectInit() != "systemd" {
		return ""
	}
	return webSaveRoot
}

// WebSaveAvailable says whether the helper is installed, so the web page
// can save; otherwise why not.
func WebSaveAvailable() (bool, string) {
	switch {
	case platform.Docker():
		return false, "in Docker the settings come from docker-compose.yml"
	case WebSaveDir() == "":
		return false, "saving from the web page needs systemd"
	case !human.FileExists(platform.SettingsPathUnit):
		return false, "the settings helper isn't installed: reinstall DropTrace (install.sh, or droptrace update --reinstall)"
	}
	return true, ""
}

// checkWebSaveFile is the helper's check of an open request: a plain file,
// the service's account's, with no other name (a hard link to someone
// else's file would be someone else's, but check anyway).
func checkWebSaveFile(f *os.File) error {
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	uid, _, ok := platform.ServiceIDs()
	switch {
	case st.Mode&syscall.S_IFMT != syscall.S_IFREG:
		return errors.New("not a plain file")
	case !ok || int(st.Uid) != uid:
		return errors.New("not made by the service")
	case st.Nlink != 1:
		return errors.New("has another name")
	}
	return nil
}

// webSaveAnswerOwner lets the service read an answer: root's, group
// droptrace, 0640.
func webSaveAnswerOwner(f *os.File) error {
	_, gid, ok := platform.ServiceIDs()
	if !ok {
		return errors.New("no service account")
	}
	if err := syscall.Fchown(int(f.Fd()), 0, gid); err != nil {
		return err
	}
	return syscall.Fchmod(int(f.Fd()), 0o640)
}

// startWebSaveHelper: on Linux the path unit starts it.
func startWebSaveHelper() error { return nil }

// prepareWebSave makes the folders (root, with FixServiceOwnership).
func prepareWebSave(uid, gid int) error {
	if WebSaveDir() == "" {
		return nil
	}
	for _, d := range []string{filepath.Dir(webSaveRoot), webSaveRoot} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s isn't a folder", d)
		} else if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
			return fmt.Errorf("%s isn't root's", d)
		}
	}
	for _, d := range []struct {
		name     string
		uid, gid int
		mode     uint32
	}{{"in", uid, gid, 0o700}, {"out", 0, gid, 0o750}} {
		p := filepath.Join(webSaveRoot, d.name)
		if fi, err := os.Lstat(p); err == nil && !fi.IsDir() {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
		if err := os.Mkdir(p, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			return &os.PathError{Op: "open", Path: p, Err: err}
		}
		err = syscall.Fchown(fd, d.uid, d.gid)
		if err == nil {
			err = syscall.Fchmod(fd, d.mode)
		}
		syscall.Close(fd)
		if err != nil {
			return &os.PathError{Op: "chown", Path: p, Err: err}
		}
	}
	return nil
}

// RemoveWebSave deletes the folders (uninstall).
func RemoveWebSave() {
	os.RemoveAll(webSaveRoot)
}
