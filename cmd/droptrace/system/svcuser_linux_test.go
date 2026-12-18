// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package system

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The log folders are setgid, so a file the service makes later takes the
// folder's group (droptrace-logs), not its own (#40). Tried with another group
// this user is in, standing in for droptrace-logs.
func TestLogFolderGroupIsInherited(t *testing.T) {
	if dir, _ := logModes(false); dir&os.ModeSetgid == 0 || dir.Perm() != 0o750 {
		t.Errorf("log folder mode %v", dir)
	}
	if dir, _ := logModes(true); dir != 0o700 {
		t.Errorf("admins log folder mode %v", dir)
	}
	groups, _ := os.Getgroups()
	other := -1
	for _, g := range groups {
		if g != os.Getegid() {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skip("this user is in no other group to try it with")
	}
	dir := t.TempDir()
	mode, _ := logModes(false)
	if err := setOwnerMode(dir, os.Getuid(), other, mode); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(dir)
	if fi.Mode()&os.ModeSetgid == 0 || fi.Mode().Perm() != 0o750 {
		t.Fatalf("folder mode %v", fi.Mode())
	}
	f := filepath.Join(dir, ".status.json")
	os.WriteFile(f, []byte("{}"), 0o640)
	sub := filepath.Join(dir, "work")
	os.Mkdir(sub, 0o750)
	for _, p := range []string{f, sub} {
		fi, _ := os.Stat(p)
		if gid := int(fi.Sys().(*syscall.Stat_t).Gid); gid != other {
			t.Errorf("%s has group %d, not the folder's %d", filepath.Base(p), gid, other)
		}
	}
	// A file is never made setgid.
	if err := setOwnerMode(f, os.Getuid(), other, mode); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(f); fi.Mode()&os.ModeSetgid != 0 {
		t.Errorf("file mode %v", fi.Mode())
	}
}

// Root's walk of the log folders never follows a link (#80): the service's
// user owns them and could swap a folder for a link to root's files at any
// moment, so folders are reached with openat and O_NOFOLLOW, and files from
// the folder's handle.
func TestLogWalkFollowsNoLinks(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir() // stands for one of root's folders
	secret := filepath.Join(target, "droptrace.conf")
	os.WriteFile(secret, []byte("x"), 0o600)
	os.Symlink(target, filepath.Join(root, "evil"))
	os.MkdirAll(filepath.Join(root, "real", "deeper"), 0o700)
	log := filepath.Join(root, "real", "droptrace-2026-12-12.raw.log")
	os.WriteFile(log, nil, 0o600)
	os.Symlink(secret, filepath.Join(root, "real", "droptrace-2026-12-13.raw.log"))

	if fd, err := openBelow(root, "evil"); err == nil {
		syscall.Close(fd)
		t.Error("openBelow went through a link")
	}
	if fd, err := openBelow(root, filepath.Join("evil", "x")); err == nil {
		syscall.Close(fd)
		t.Error("openBelow went through a link part-way")
	}
	if _, err := openBelow(root, ".."); err == nil {
		t.Error("openBelow went up")
	}
	fd, err := openBelow(root, "real")
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	var fails []error
	fixLogFolder(fd, filepath.Join(root, "real"), false, os.Getuid(), os.Getgid(), os.Getgid(), 0o750, 0o640, func(err error) {
		if err != nil {
			fails = append(fails, err)
		}
	})
	if len(fails) > 0 {
		t.Fatal(fails)
	}
	if fi, _ := os.Stat(log); fi.Mode().Perm() != 0o640 {
		t.Errorf("the log file is %v, want 0640", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(secret); fi.Mode().Perm() != 0o600 {
		t.Errorf("a file behind a link was changed to %v", fi.Mode().Perm())
	}
}
