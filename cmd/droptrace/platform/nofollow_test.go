// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !js

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenNoFollowRefusesLinks(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("keep"), 0o600)
	logs := filepath.Join(dir, "logs")
	os.Mkdir(logs, 0o750)
	var le *LinkError
	try := func(name string) {
		t.Helper()
		f, err := OpenNoFollow(filepath.Join(logs, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
		if err == nil {
			f.WriteString("planted\n")
			f.Close()
			t.Errorf("%s: opened", name)
		} else if !errors.As(err, &le) {
			t.Errorf("%s: %v, want a LinkError", name, err)
		}
	}
	os.Symlink(victim, filepath.Join(logs, "symlink.log"))
	try("symlink.log")
	os.Symlink(filepath.Join(dir, "nothing-yet"), filepath.Join(logs, "dangling.log"))
	try("dangling.log")
	if _, err := os.Stat(filepath.Join(dir, "nothing-yet")); err == nil {
		t.Error("a dangling link made its target")
	}
	if os.Link(victim, filepath.Join(logs, "hardlink.log")) == nil {
		try("hardlink.log")
	}
	if syscall.Mkfifo(filepath.Join(logs, "fifo.log"), 0o600) == nil {
		try("fifo.log") // must not hang
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("a link was followed: %q", b)
	}
	f, err := OpenNoFollow(filepath.Join(logs, "plain.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("one\n")
	f.Close()
	f, _ = OpenNoFollow(filepath.Join(logs, "plain.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	f.WriteString("two\n")
	f.Close()
	if b, _ := os.ReadFile(filepath.Join(logs, "plain.log")); string(b) != "one\ntwo\n" {
		t.Fatalf("plain file: %q", b)
	}
}

func TestWriteNewThenReplaceRefusesLinks(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("keep"), 0o600)
	p := filepath.Join(dir, "state.json")
	os.Symlink(victim, p+".tmp") // the temporary file planted as a link
	if err := WriteNewThenReplace(p, []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	os.Remove(p)
	os.Symlink(victim, p) // the file itself planted as a link: replaced, not followed
	if err := WriteNewThenReplace(p, []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("a link was followed: %q", b)
	}
	if fi, _ := os.Lstat(p); fi == nil || !fi.Mode().IsRegular() {
		t.Fatal("the link wasn't replaced by the file")
	}
}

func TestCheckLogFolder(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.Mkdir(real, 0o750)
	if err := CheckLogFolder(real); err != nil {
		t.Fatal(err)
	}
	if err := CheckLogFolder(filepath.Join(dir, "missing")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	os.Symlink(real, link)
	err := CheckLogFolder(link)
	if os.Geteuid() == 0 {
		if err != nil {
			t.Fatalf("root's own link refused: %v", err)
		}
		return
	}
	var le *LinkError
	if !errors.As(err, &le) {
		t.Fatalf("a link not owned by root: %v, want a LinkError", err)
	}
}
