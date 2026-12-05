//go:build linux

package main

import (
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The Linux service runs as its own user, "droptrace", not root. It gets only
// the two capabilities it needs: CAP_NET_RAW (raw ICMP sockets for pings and
// traceroutes, and binding to INTERFACE) and CAP_NET_BIND_SERVICE (the web
// page on ports 443 and 80). systemd gives them to the service; the other
// init systems run a copy of the program that carries them as file
// capabilities, executable only by root and the droptrace group.
//
// Who can read what:
//   - the logs (each profile's log folder): the service writes them; the
//     droptrace group reads them (the desktop app's users are added to it);
//     root reads everything. Folders 0750, files 0640.
//   - secrets.conf and the web page's key: owned by the droptrace user, 0600,
//     so the service reads them and nobody else but root can.
//   - the other config files stay root's, readable by everyone.

const (
	svcUser       = progName
	svcBinDir     = "/usr/local/lib/" + progName
	svcBinPath    = svcBinDir + "/" + progName + "-service"
	capNetBind    = 10
	capNetRaw     = 13
	vfsCapRev2    = 0x02000000
	vfsCapEffect  = 0x000001
	xattrCapsName = "security.capability"
)

// serviceIDs is the droptrace user's uid and gid, when it exists.
func serviceIDs() (uid, gid int, ok bool) {
	u, err := user.Lookup(svcUser)
	if err != nil {
		return 0, 0, false
	}
	uid, e1 := strconv.Atoi(u.Uid)
	gid, e2 := strconv.Atoi(u.Gid)
	return uid, gid, e1 == nil && e2 == nil
}

// ensureServiceUser makes the droptrace system user and group if they're
// missing: useradd on most distros, adduser on busybox (Alpine).
func ensureServiceUser() error {
	if _, _, ok := serviceIDs(); ok {
		return nil
	}
	nologin := "/usr/sbin/nologin"
	if !fileExists(nologin) {
		nologin = "/sbin/nologin"
	}
	if !fileExists(nologin) {
		nologin = "/bin/false"
	}
	var err error
	switch {
	case haveCmd("useradd"):
		err = runQuiet("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent",
			"--shell", nologin, "--comment", "DropTrace monitor", svcUser)
	case haveCmd("adduser") && haveCmd("addgroup"): // busybox
		runQuiet("addgroup", "-S", svcUser)
		err = runQuiet("adduser", "-S", "-D", "-H", "-h", "/nonexistent", "-s", nologin, "-G", svcUser, "-g", "DropTrace monitor", svcUser)
	default:
		return fmt.Errorf("neither useradd nor adduser is installed, so the %s user can't be made", svcUser)
	}
	if err != nil {
		return err
	}
	if _, _, ok := serviceIDs(); !ok {
		return fmt.Errorf("the %s user was made but can't be found", svcUser)
	}
	return nil
}

// protectSecretFile: secrets.conf and the web page's key are 0600, owned by
// the service's user when there is one (so the service can read them; root
// can anyway), otherwise by root.
func protectSecretFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	if os.Geteuid() == 0 && !userMode() {
		if uid, gid, ok := serviceIDs(); ok {
			return os.Lchown(path, uid, gid)
		}
	}
	return nil
}

// logModes are the log folders' and files' modes: the droptrace group reads
// them, unless LOGS_READABLE_BY is admins (then only the service and root).
func logModes(adminOnly bool) (dir, file os.FileMode) {
	if adminOnly {
		return 0o700, 0o600
	}
	return 0o750, 0o640
}

// restrictLogUmask makes the service create its files 0600 (folders 0700)
// when LOGS_READABLE_BY is admins, whatever mode the code asks for.
func restrictLogUmask(cfg *Config) {
	if cfg != nil && cfg.LogsAdminOnly {
		syscall.Umask(0o077)
	}
}

// logDirProblem is Windows only: on Linux the service's own user owns the
// log folder, and root never follows links in it.
func logDirProblem(*Config) string { return "" }

// activeLogsAdminOnly reads LOGS_READABLE_BY from the active profile.
func activeLogsAdminOnly() bool {
	cfg, _, _ := LoadConfig(defaultConfigPath())
	return cfg != nil && cfg.LogsAdminOnly
}

// fixServiceOwnership gives every profile's log folder to the service: the
// service's user owns them and DropTrace's files in them, the group reads
// (unless LOGS_READABLE_BY is admins). With admins, the profiles' config
// files become root:droptrace 0640 too, so only root and the service read
// them; with users they're root's and readable by everyone.
// Run as root after anything that writes there (install, cleanup, saving a
// baseline or speed test, a profile change, a foreground run), so a file root
// made never stops the service writing. Only DropTrace's own files are
// touched in a custom LOG_DIR.
func fixServiceOwnership() {
	if os.Geteuid() != 0 || userMode() || cfgExplicit {
		return
	}
	uid, gid, ok := serviceIDs()
	if !ok {
		return
	}
	// set gives p its owner and mode, never following a link. A failure is
	// reported (once, with a count), not ignored: it can leave a file the
	// service can't write, or one more readable than it should be.
	var failN int
	var firstFail error
	set := func(p string, uid, gid int, mode os.FileMode) {
		err := os.Lchown(p, uid, gid)
		if err == nil {
			err = os.Chmod(p, mode)
		}
		if err != nil {
			if failN == 0 {
				firstFail = err
			}
			failN++
		}
	}
	defer func() {
		if failN > 0 {
			logWarn(fmt.Sprintf("couldn't set the owner or permissions of %d of DropTrace's files: %v", failN, firstFail))
		}
	}()
	adminOnly := activeLogsAdminOnly()
	logDirMode, logFileMode := logModes(adminOnly)
	confGID, confMode := 0, os.FileMode(0o644)
	if adminOnly {
		confGID, confMode = gid, 0o640
	}
	if entries, err := os.ReadDir(profilesRoot(configRoot())); err == nil {
		for _, e := range entries {
			if !e.IsDir() || validProfileName(e.Name()) != nil {
				continue
			}
			for _, f := range []string{fileCore, fileEvents, fileReport} {
				p := filepath.Join(profilesRoot(configRoot()), e.Name(), f)
				if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
					set(p, 0, confGID, confMode)
				}
			}
		}
	}
	root := logRoot()
	dirs := append([]string{root}, allLogDirs(defaultConfigPath())...)
	for _, dir := range dirs {
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		set(dir, uid, gid, logDirMode)
		inRoot := false
		if rel, err := filepath.Rel(root, dir); err == nil && !strings.HasPrefix(rel, "..") {
			inRoot = true
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			name := e.Name()
			if e.Type()&fs.ModeSymlink != 0 {
				continue // never follow a link as root
			}
			if e.IsDir() {
				if dir == root && validProfileName(name) == nil {
					continue // a profile's folder: its own turn in the loop
				}
				continue
			}
			if !inRoot && !ownLogFile(name) {
				continue
			}
			mode := logFileMode
			if name == keyFileName {
				mode = 0o600
			}
			set(filepath.Join(dir, name), uid, gid, mode)
		}
	}
}

// addToServiceGroup lets a person read the logs (the desktop app's
// dashboard): the user who ran sudo, for desktop-install.
func addToServiceGroup(name string) error {
	if name == "" || name == "root" {
		return nil
	}
	if u, err := user.Lookup(name); err == nil {
		if gids, err := u.GroupIds(); err == nil {
			if g, err := user.LookupGroup(svcUser); err == nil {
				for _, id := range gids {
					if id == g.Gid {
						return nil
					}
				}
			}
		}
	}
	if haveCmd("usermod") {
		return runQuiet("usermod", "-a", "-G", svcUser, name)
	}
	if haveCmd("addgroup") {
		return runQuiet("addgroup", name, svcUser)
	}
	if haveCmd("gpasswd") {
		return runQuiet("gpasswd", "-a", name, svcUser)
	}
	return fmt.Errorf("can't add %s to the %s group (no usermod, addgroup or gpasswd)", name, svcUser)
}

// installServiceBinary is the copy of the program the non-systemd services
// run: root:droptrace 0750, with CAP_NET_RAW and CAP_NET_BIND_SERVICE as file
// capabilities, so it pings and serves the page while running as droptrace.
func installServiceBinary(src string, gid int) error {
	if err := os.MkdirAll(svcBinDir, 0o755); err != nil {
		return err
	}
	if err := copyFile(src, svcBinPath, 0o750); err != nil {
		return err
	}
	if err := os.Chown(svcBinPath, 0, gid); err != nil {
		return err
	}
	os.Chmod(svcBinPath, 0o750) // chown clears nothing here, but keep it exact
	return setFileCaps(svcBinPath, 1<<capNetRaw|1<<capNetBind)
}

// setFileCaps writes the file's permitted and effective capabilities, as
// setcap would (struct vfs_cap_data, revision 2), so libcap isn't needed.
func setFileCaps(path string, permitted uint64) error {
	b := make([]byte, 20)
	binary.LittleEndian.PutUint32(b[0:], vfsCapRev2|vfsCapEffect)
	binary.LittleEndian.PutUint32(b[4:], uint32(permitted)) // #nosec G115 -- capability bits 0-63, low word
	binary.LittleEndian.PutUint32(b[12:], uint32(permitted>>32))
	if err := syscall.Setxattr(path, xattrCapsName, b, 0); err != nil {
		return fmt.Errorf("setting capabilities on %s: %v (does the filesystem support extended attributes?)", path, err)
	}
	return nil
}

// runAsServiceUser is the command line prefix that starts a program as the
// droptrace user, for the SysV script: setpriv (util-linux) or su.
func runAsServiceUser() string {
	if p, err := exec.LookPath("setpriv"); err == nil {
		return p + " --reuid=" + svcUser + " --regid=" + svcUser + " --init-groups"
	}
	return ""
}
