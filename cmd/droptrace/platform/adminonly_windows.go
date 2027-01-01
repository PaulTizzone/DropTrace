// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	procGetNamedSecurityInfoW = modAdvapi32.NewProc("GetNamedSecurityInfoW")
	procGetSecurityInfo       = modAdvapi32.NewProc("GetSecurityInfo")
)

// MadeByAdmin says whether an open file's owner is SYSTEM or the
// Administrators group: whoever makes a file as anyone else owns it, and
// giving it to either needs a right only administrators have.
func MadeByAdmin(f *os.File) bool {
	var owner, sd uintptr
	r, _, _ := procGetSecurityInfo.Call(f.Fd(), seFileObject, ownerSecurityInfo,
		uintptr(unsafe.Pointer(&owner)), 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 || sd == 0 {
		return false
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	if owner == 0 {
		return false
	}
	o, err := (*syscall.SID)(WinPtr(owner)).String()
	return err == nil && adminSIDs[o]
}

const (
	seFileObject          = 1
	ownerSecurityInfo     = 0x1
	daclSecurityInfo      = 0x4
	aceAllowed            = 0x0
	aceAllowedObject      = 0x5
	aceAllowedCallback    = 0x9
	aceAllowedCallbackObj = 0xB
	aceInheritOnly        = 0x8

	rightAddFile     = 0x2 // a file's FILE_WRITE_DATA, a folder's FILE_ADD_FILE
	rightAppend      = 0x4 // FILE_APPEND_DATA, or FILE_ADD_SUBDIRECTORY
	rightDeleteChild = 0x40
	rightDelete      = 0x10000
	rightWriteDAC    = 0x40000
	rightWriteOwner  = 0x80000
	rightGenericAll  = 0x10000000
	rightGenericWrt  = 0x40000000

	// Rights that let someone change what runs: change the program, or its
	// own folder (a file added beside it, such as a DLL, is loaded first);
	// any folder further up only by replacing or renaming what's in it.
	fileChange   = rightAddFile | rightAppend | rightDelete | rightWriteDAC | rightWriteOwner | rightGenericAll | rightGenericWrt
	folderChange = rightAddFile | rightDeleteChild | rightDelete | rightWriteDAC | rightWriteOwner | rightGenericAll | rightGenericWrt
	aboveChange  = rightDeleteChild | rightDelete | rightWriteDAC | rightWriteOwner | rightGenericAll
)

// adminSIDs are the accounts that may own or change the program: SYSTEM,
// the Administrators group and TrustedInstaller.
var adminSIDs = map[string]bool{
	"S-1-5-18":     true,
	"S-1-5-32-544": true,
	"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464": true,
}

// CheckAdminOnly checks that only administrators can change the program at
// path: the file it leads to (links followed) and every folder above it are
// owned by SYSTEM, Administrators or TrustedInstaller, and their permissions
// let nobody else change them (the folders' as fileChange, folderChange and
// aboveChange say). It returns that real path.
func CheckAdminOnly(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if real, err = filepath.Abs(real); err != nil {
		return "", err
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", &NotAdminOnlyError{real, "isn't a program file"}
	}
	mask := uint32(fileChange)
	for p := real; ; p = filepath.Dir(p) {
		if err := checkAdminACL(p, mask); err != nil {
			return "", err
		}
		if filepath.Dir(p) == p {
			return real, nil
		}
		if mask == fileChange {
			mask = folderChange
		} else {
			mask = aboveChange
		}
	}
}

// checkAdminACL checks one file or folder's owner and permissions.
func checkAdminACL(path string, mask uint32) error {
	var owner, dacl, sd uintptr
	r, _, _ := procGetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(U16(path))), seFileObject, ownerSecurityInfo|daclSecurityInfo,
		uintptr(unsafe.Pointer(&owner)), 0, uintptr(unsafe.Pointer(&dacl)), 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return &os.PathError{Op: "read the permissions of", Path: path, Err: syscall.Errno(r)}
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	if owner == 0 {
		return &NotAdminOnlyError{path, "has no owner"}
	}
	if o, err := (*syscall.SID)(WinPtr(owner)).String(); err != nil || !adminSIDs[o] {
		return &NotAdminOnlyError{path, "is owned by " + accountName((*syscall.SID)(WinPtr(owner))) + ", not an administrator"}
	}
	if dacl == 0 {
		return &NotAdminOnlyError{path, "has no permissions set, so anyone can change it"}
	}
	// The ACL: an 8-byte header (its size at 2, the number of entries at 4),
	// then each entry: type, flags, size, then for an allowed entry its rights
	// and the account's SID.
	head := unsafe.Slice((*byte)(WinPtr(dacl)), 8)
	acl := unsafe.Slice((*byte)(WinPtr(dacl)), binary.LittleEndian.Uint16(head[2:]))
	off := 8
	for i := 0; i < int(binary.LittleEndian.Uint16(head[4:])); i++ {
		if off+8 > len(acl) {
			return &NotAdminOnlyError{path, "has permissions DropTrace can't read"}
		}
		typ, flags, size := acl[off], acl[off+1], int(binary.LittleEndian.Uint16(acl[off+2:]))
		if size < 8 || off+size > len(acl) {
			return &NotAdminOnlyError{path, "has permissions DropTrace can't read"}
		}
		rights := binary.LittleEndian.Uint32(acl[off+4:])
		if flags&aceInheritOnly == 0 && rights&mask != 0 {
			switch typ {
			case aceAllowed, aceAllowedCallback:
				sid := (*syscall.SID)(unsafe.Pointer(&acl[off+8]))
				if s, err := sid.String(); err != nil || !adminSIDs[s] {
					return &NotAdminOnlyError{path, "can be changed by " + accountName(sid)}
				}
			case aceAllowedObject, aceAllowedCallbackObj:
				return &NotAdminOnlyError{path, "has permissions DropTrace can't check"}
			}
		}
		off += size
	}
	return nil
}

// accountName is an account's name, DOMAIN\name, or its SID.
func accountName(sid *syscall.SID) string {
	if a, d, _, err := sid.LookupAccount(""); err == nil {
		if d != "" {
			return d + `\` + a
		}
		return a
	}
	s, _ := sid.String()
	return s
}
