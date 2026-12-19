// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

const TrayExeName = "droptrace-gui.exe"

func ProgramDir() string {
	pf := os.Getenv("ProgramW6432") // the real Program Files, even from a 32-bit parent
	if pf == "" {
		pf = os.Getenv("ProgramFiles")
	}
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "DropTrace")
}

func NeedAdmin(what string) bool {
	if IsElevated() {
		return true
	}
	fmt.Fprintf(os.Stderr, "%s: %s needs administrator rights. Open PowerShell or Command Prompt with \"Run as administrator\" and try again.\n", about.Name, what)
	return false
}

var procLocalFree = ModKernel32.NewProc("LocalFree")

func SetFolderSDDL(dir, sddl string) error {
	var sd uintptr
	r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(uintptr(unsafe.Pointer(U16(sddl))), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return err
	}
	defer procLocalFree.Call(sd)
	var present, defaulted int32
	var dacl uintptr
	if r, _, err := procGetSecurityDescriptorDacl.Call(sd, uintptr(unsafe.Pointer(&present)), uintptr(unsafe.Pointer(&dacl)), uintptr(unsafe.Pointer(&defaulted))); r == 0 {
		return err
	}
	// SE_FILE_OBJECT, DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION,
	// plus OWNER_SECURITY_INFORMATION when the SDDL names an owner.
	info, owner := uintptr(0x4|0x80000000), uintptr(0)
	if strings.HasPrefix(sddl, "O:") {
		if r, _, err := procGetSecurityDescriptorOwner.Call(sd, uintptr(unsafe.Pointer(&owner)), uintptr(unsafe.Pointer(&defaulted))); r == 0 {
			return err
		}
		info |= 0x1
	}
	if r, _, _ := procSetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(U16(dir))), 1, info, owner, 0, dacl, 0); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func HiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...) // #nosec G204 -- callers pass system tools by full path, no shell
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd
}

// ---- registry: only for things Windows itself needs ----
// (The event log source, the service, PATH and the Apps & features entry.
// Settings never go in the registry.)

const (
	HkeyLocalMachine = 0x80000002
)

func RegSet(path, name string, typ uint32, value any) error {
	var key syscall.Handle
	if r, _, _ := procRegCreateKeyExW.Call(HkeyLocalMachine, uintptr(unsafe.Pointer(U16(path))), 0, 0, 0,
		0x20006|0x0100, 0, uintptr(unsafe.Pointer(&key)), 0); r != 0 { // KEY_WRITE | KEY_WOW64_64KEY
		return syscall.Errno(r)
	}
	defer syscall.RegCloseKey(key)
	var data []byte
	switch v := value.(type) {
	case string:
		u := Utf16z(v)
		data = unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
	case uint32:
		data = []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} // #nosec G115 -- a DWORD split into its bytes
	}
	if r, _, _ := procRegSetValueExW.Call(uintptr(key), uintptr(unsafe.Pointer(U16(name))), 0, uintptr(typ), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func RegGetString(path, name string) (string, error) {
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(HkeyLocalMachine, U16(path), 0, syscall.KEY_READ|0x0100, &key); err != nil {
		return "", err
	}
	defer syscall.RegCloseKey(key)
	var typ, n uint32
	if err := syscall.RegQueryValueEx(key, U16(name), nil, &typ, nil, &n); err != nil {
		return "", err
	}
	buf := make([]uint16, n/2+1)
	if err := syscall.RegQueryValueEx(key, U16(name), nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buf), nil
}

func RegDeleteTree(path string) {
	procRegDeleteTreeW.Call(HkeyLocalMachine, uintptr(unsafe.Pointer(U16(path))))
	var key syscall.Handle
	// RegDeleteTree leaves the key itself; remove it through its parent.
	parent, leaf := filepath.Split(path)
	if syscall.RegOpenKeyEx(HkeyLocalMachine, U16(strings.TrimRight(parent, `\`)), 0, 0x20006|0x0100, &key) == nil {
		procRegDeleteTreeW.Call(uintptr(key), uintptr(unsafe.Pointer(U16(leaf))))
		syscall.RegCloseKey(key)
	}
}

func CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst + ".new")
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return ReplaceFile(dst+".new", dst)
}

// ---- installing an update ----

// sddlSecretFile is secrets.conf: SYSTEM and Administrators, and the service
// (by its service SID) may read it. Not Users, unlike the other config files.
func sddlSecretFile() string {
	return "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;" + ServiceSID(SvcName) + ")(A;;FA;;;" + ServiceSID(SettingsSvcName) + ")"
}

// ProtectSecretFile sets secrets.conf's permissions. Run elevated (or as the
// service); in user mode (no service) the person's own folder is private anyway.
func ProtectSecretFile(path string) error {
	if UserMode() {
		return nil
	}
	return SetFolderSDDL(path, sddlSecretFile())
}

// systemDir is Windows' System32 folder, asked of Windows itself rather than
// read from %SystemRoot%, which the environment could change.
// sysTool is a Windows tool in System32, by its full path, so a copy planted
// in a folder on PATH is never run in its place.
func SysTool(name string) string { return filepath.Join(systemDir(), name) }

func systemDir() string {
	buf := make([]uint16, 300)
	if n, _, _ := ModKernel32.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 && int(n) < len(buf) {
		return syscall.UTF16ToString(buf[:n])
	}
	return `C:\Windows\System32`
}

// WriteSecretFile creates path (which mustn't exist) with the secrets' own
// permissions already on it, so it's never readable by Users, not even for
// the moment between writing and locking it down.
func WriteSecretFile(path string, data []byte) error {
	if UserMode() {
		return os.WriteFile(path, data, 0o600)
	}
	h, err := createWithSDDL(path, sddlSecretFile())
	if err != nil {
		// An owner this process may not set: the same permissions without
		// it, then protectSecretFile sets the owner.
		h, err = createWithSDDL(path, sddlSecretFile()[strings.Index(sddlSecretFile(), "D:"):])
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return ProtectSecretFile(path)
}

// createWithSDDL creates a new file with the given permissions.
func createWithSDDL(path, sddl string) (syscall.Handle, error) {
	var sd uintptr
	r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(uintptr(unsafe.Pointer(U16(sddl))), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return syscall.InvalidHandle, err
	}
	defer procLocalFree.Call(sd)
	sa := syscall.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	return syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, &sa, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL, 0)
}
