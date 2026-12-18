// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

var procSDToString = modAdvapi32.NewProc("ConvertSecurityDescriptorToStringSecurityDescriptorW")

// daclSDDL is a file or folder's permissions, as SDDL.
func daclSDDL(t *testing.T, path string) string {
	t.Helper()
	var dacl, sd uintptr
	if r, _, _ := procGetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(U16(path))), seFileObject, daclSecurityInfo,
		0, 0, uintptr(unsafe.Pointer(&dacl)), 0, uintptr(unsafe.Pointer(&sd))); r != 0 {
		t.Fatalf("%s: %v", path, syscall.Errno(r))
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	var s *uint16
	if r, _, err := procSDToString.Call(sd, 1, daclSecurityInfo, uintptr(unsafe.Pointer(&s)), 0); r == 0 {
		t.Fatalf("%s: %v", path, err)
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(s)))
	return syscall.UTF16ToString(unsafe.Slice(s, 4096))
}

func TestInheritedSDDLs(t *testing.T) {
	file, dir, err := inheritedSDDLs("O:BAD:P(A;OICI;FA;;;SY)(A;CI;0x1200a9;;;BU)(A;OI;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	if want := "D:AI(A;ID;FA;;;SY)(A;ID;FA;;;BA)"; file != want {
		t.Errorf("file: %s, want %s", file, want)
	}
	if want := "D:AI(A;OICIID;FA;;;SY)(A;CIID;0x1200a9;;;BU)(A;OIIOID;FA;;;BA)"; dir != want {
		t.Errorf("folder: %s, want %s", dir, want)
	}
	if _, _, err := inheritedSDDLs("D:P(A;OICINP;FA;;;SY)"); err == nil {
		t.Error("NP taken")
	}
}

// #108: what's in a folder gets its permissions from the folder again, even
// when Windows left its old ones (from the desktop session it does); links
// aren't followed and what they lead to is left as it was.
func TestInheritBelow(t *testing.T) {
	const admins = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;OW)"
	const stale = "D:AI(A;ID;FA;;;SY)(A;ID;FA;;;BA)(A;ID;FA;;;OW)(A;ID;0x1200a9;;;BU)"
	staleDir := "D:AI(A;OICIID;FA;;;SY)(A;OICIID;FA;;;BA)(A;OICIID;FA;;;OW)(A;OICIID;0x1200a9;;;BU)"
	dir, outside := t.TempDir(), t.TempDir()
	if err := SetFolderSDDL(dir, admins); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "default")
	os.Mkdir(sub, 0o755)
	mine := []string{filepath.Join(dir, "a.log"), filepath.Join(sub, "b.log")}
	for _, f := range mine {
		os.WriteFile(f, []byte("x"), 0o644)
	}
	// Outside: a file reached through a hard link, and a folder through a
	// junction, both readable by Users, which must stay so.
	far := filepath.Join(outside, "far.txt")
	os.WriteFile(far, []byte("x"), 0o644)
	if err := os.Link(far, filepath.Join(dir, "hard.log")); err != nil {
		t.Fatal(err)
	}
	farDir := filepath.Join(outside, "elsewhere")
	os.Mkdir(farDir, 0o755)
	farFile := filepath.Join(farDir, "c.log")
	os.WriteFile(farFile, []byte("x"), 0o644)
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, "junction"), farDir).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
	set := func(path, sddl string) {
		h, err := syscall.CreateFile(U16(path), inheritAccess, fileShareAll, nil, syscall.OPEN_EXISTING, inheritOpenFlags, 0)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer syscall.CloseHandle(h)
		if err := setKernelDACL(h, path, sddl); err != nil {
			t.Fatal(err)
		}
	}
	// As Windows left them: still readable by Users.
	set(sub, staleDir)
	for _, f := range append(mine, far, farFile) {
		set(f, stale)
	}
	for _, f := range append(mine, sub) {
		if s := daclSDDL(t, f); !strings.Contains(s, ";BU)") {
			t.Fatalf("%s before: %s", f, s)
		}
	}

	if err := InheritBelow(dir, admins); err != nil {
		t.Fatal(err)
	}
	for _, f := range append(mine, sub) {
		if s := daclSDDL(t, f); strings.Contains(s, ";BU)") || !strings.Contains(s, "ID;") {
			t.Errorf("%s after: %s", f, s)
		}
	}
	for _, f := range []string{far, farFile} {
		if s := daclSDDL(t, f); !strings.Contains(s, ";BU)") {
			t.Errorf("%s (outside, through a link) was changed: %s", f, s)
		}
	}
	if err := InheritBelow(filepath.Join(dir, "junction"), admins); err == nil {
		t.Error("a junction taken as the folder")
	}
}
