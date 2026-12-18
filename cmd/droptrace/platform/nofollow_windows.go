// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"os"
	"syscall"
)

const (
	fileReadAttributes       = 0x80
	fileAppendData           = 0x4
	synchronize              = 0x100000
	fileFlagOpenReparsePoint = 0x00200000
	fileAttributeReparse     = 0x400
)

// OpenNoFollow opens path like os.OpenFile, but refuses a reparse point
// (a symbolic link or junction), a folder, and a file with more than one hard
// link (nofollow.go). FILE_FLAG_OPEN_REPARSE_POINT opens a link itself rather
// than what it points to, so it can be seen and refused before any write.
// O_TRUNC isn't needed by DropTrace and isn't supported.
func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	if flag&os.O_TRUNC != 0 {
		return nil, errors.New("OpenNoFollow: O_TRUNC isn't supported")
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access := uint32(fileReadAttributes | synchronize)
	switch flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR) {
	case os.O_RDONLY:
		access |= syscall.GENERIC_READ
	case os.O_WRONLY:
		access |= syscall.GENERIC_WRITE
	case os.O_RDWR:
		access |= syscall.GENERIC_READ | syscall.GENERIC_WRITE
	}
	if flag&os.O_APPEND != 0 { // as the os package does: writes go to the end
		access &^= syscall.GENERIC_WRITE
		access |= fileAppendData
	}
	create := uint32(syscall.OPEN_EXISTING)
	switch {
	case flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0:
		create = syscall.CREATE_NEW
	case flag&os.O_CREATE != 0:
		create = syscall.OPEN_ALWAYS
	}
	h, err := syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, create, syscall.FILE_ATTRIBUTE_NORMAL|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		syscall.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if info.FileAttributes&(fileAttributeReparse|syscall.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks > 1 {
		syscall.CloseHandle(h)
		return nil, &LinkError{path}
	}
	return os.NewFile(uintptr(h), path), nil
}

// CheckLogFolder refuses a logs folder that's a reparse point (a symbolic
// link or junction): the service's account can make one in the logs folder,
// and Windows doesn't make telling whose it is simple, so none is allowed.
// LOG_DIR set to the real folder works the same.
func CheckLogFolder(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil
	}
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && d.FileAttributes&fileAttributeReparse != 0 {
		return &LinkError{dir}
	}
	return nil
}
