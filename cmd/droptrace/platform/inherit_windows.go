// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	procSetKernelObjectSecurity   = modAdvapi32.NewProc("SetKernelObjectSecurity")
	procGetFinalPathNameByHandleW = ModKernel32.NewProc("GetFinalPathNameByHandleW")
	errNotInherited               = errors.New("only OI and CI inheritance is supported")
)

const (
	readControl                 = 0x20000
	writeDAC                    = 0x40000
	fileFlagBackupSemantics     = 0x02000000
	unprotectedDACLSecurityInfo = 0x20000000
	inheritAccess               = readControl | writeDAC | fileReadAttributes
	inheritOpenFlags            = fileFlagBackupSemantics | fileFlagOpenReparsePoint
	fileShareAll                = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
)

// InheritBelow makes every file and folder under dir take its permissions
// from dir alone, as sddl (dir's own, as given to SetFolderSDDL) passes them
// down, with nothing of their own (#108). SetNamedSecurityInfoW is meant to
// do this when it changes a folder, but run from the desktop session it
// leaves what's already there as it was: a log folder switched to
// LOGS_READABLE_BY=admins kept its files readable by every user.
//
// Nothing is followed (the service's account can make a junction in its log
// folder): each file and folder is opened by itself, without following a
// reparse point, and changed through that handle; a reparse point, a file
// with more than one name, and anything whose real path isn't under dir (a
// folder swapped for a link part-way) are left alone. It goes on past one it
// can't change, and returns the first error.
func InheritBelow(dir, sddl string) error {
	fileSD, dirSD, err := inheritedSDDLs(sddl)
	if err != nil {
		return err
	}
	root, isDir, err := openInherit(dir, "")
	if err != nil {
		return err
	}
	if root.h == 0 {
		return &LinkError{dir} // a reparse point
	}
	syscall.CloseHandle(root.h)
	if !isDir {
		return &LinkError{dir}
	}
	var first error
	note := func(err error) {
		if first == nil && err != nil && !errors.Is(err, fs.ErrNotExist) {
			first = err
		}
	}
	var walk func(d string)
	walk = func(d string) {
		entries, err := os.ReadDir(d)
		if err != nil {
			note(err)
			return
		}
		for _, e := range entries {
			p := filepath.Join(d, e.Name())
			o, isDir, err := openInherit(p, root.final)
			if err != nil {
				note(err)
				continue
			}
			if o.h == 0 {
				continue // left alone
			}
			sd := fileSD
			if isDir {
				sd = dirSD
			}
			note(setKernelDACL(o.h, p, sd))
			syscall.CloseHandle(o.h)
			if isDir {
				walk(p)
			}
		}
	}
	walk(dir)
	return first
}

type inheritHandle struct {
	h     syscall.Handle
	final string // its real path
}

// openInherit opens path to change its permissions. Under root (a real
// path), anything to be left alone comes back with no handle; with no root,
// path is the folder itself.
func openInherit(path, root string) (inheritHandle, bool, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return inheritHandle{}, false, err
	}
	h, err := syscall.CreateFile(p, inheritAccess, fileShareAll, nil, syscall.OPEN_EXISTING, inheritOpenFlags, 0)
	if err != nil {
		return inheritHandle{}, false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		syscall.CloseHandle(h)
		return inheritHandle{}, false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	isDir := info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0
	final, err := finalPath(h)
	if err != nil {
		syscall.CloseHandle(h)
		return inheritHandle{}, false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	leave := info.FileAttributes&fileAttributeReparse != 0 || (!isDir && info.NumberOfLinks > 1)
	if root != "" && !strings.HasPrefix(strings.ToLower(final), strings.ToLower(root)+`\`) {
		leave = true
	}
	if leave {
		syscall.CloseHandle(h)
		return inheritHandle{}, isDir, nil
	}
	return inheritHandle{h, final}, isDir, nil
}

// finalPath is an open file's real path, links resolved.
func finalPath(h syscall.Handle) (string, error) {
	buf := make([]uint16, 1024)
	for {
		n, _, err := procGetFinalPathNameByHandleW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		if n == 0 {
			return "", err
		}
		if int(n) < len(buf) {
			return syscall.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}

// setKernelDACL gives an open file or folder the DACL in sddl, exactly as it
// is (its entries marked inherited), and no protection from inheriting.
func setKernelDACL(h syscall.Handle, path, sddl string) error {
	var sd uintptr
	r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(uintptr(unsafe.Pointer(U16(sddl))), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return err
	}
	defer procLocalFree.Call(sd)
	if r, _, err := procSetKernelObjectSecurity.Call(uintptr(h), daclSecurityInfo|unprotectedDACLSecurityInfo, sd); r == 0 {
		return &os.PathError{Op: "set the permissions of", Path: path, Err: err}
	}
	return nil
}

// inheritedSDDLs is what a folder's permissions (an SDDL with a DACL of
// allow and deny entries) pass down to a file and to a folder in it: each
// entry marked inherited (ID), a file getting those with OI and a folder
// those with CI (kept inheritable) or OI alone (for its files only).
func inheritedSDDLs(sddl string) (file, dir string, err error) {
	i := strings.Index(sddl, "D:")
	if i < 0 {
		return "", "", fmt.Errorf("no DACL in %q", sddl)
	}
	aces := sddl[i+2:]
	if j := strings.IndexByte(aces, '('); j >= 0 {
		aces = aces[j:]
	} else {
		aces = ""
	}
	file, dir = "D:AI", "D:AI"
	for aces != "" {
		end := strings.IndexByte(aces, ')')
		if aces[0] != '(' || end < 0 {
			return "", "", fmt.Errorf("can't read the DACL in %q", sddl)
		}
		f := strings.Split(aces[1:end], ";")
		aces = aces[end+1:]
		if len(f) != 6 {
			return "", "", fmt.Errorf("can't read the DACL in %q", sddl)
		}
		oi, ci := strings.Contains(f[1], "OI"), strings.Contains(f[1], "CI")
		if strings.ReplaceAll(strings.ReplaceAll(f[1], "OI", ""), "CI", "") != "" {
			return "", "", fmt.Errorf("%q: %w", sddl, errNotInherited)
		}
		ace := func(flags string) string {
			return "(" + f[0] + ";" + flags + ";" + strings.Join(f[2:], ";") + ")"
		}
		if oi {
			file += ace("ID")
		}
		switch {
		case oi && ci:
			dir += ace("OICIID")
		case ci:
			dir += ace("CIID")
		case oi:
			dir += ace("OIIOID")
		}
	}
	return file, dir, nil
}
