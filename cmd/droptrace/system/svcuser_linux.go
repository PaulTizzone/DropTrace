// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package system

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The Linux service runs as its own user, "droptrace", not root. It gets only
// the two capabilities it needs: CAP_NET_RAW (raw ICMP sockets for pings and
// traceroutes, and binding to INTERFACE) and CAP_NET_BIND_SERVICE (the web
// page on ports 443 and 80). systemd gives them to the service; the other
// init systems run a copy of the program that carries them as file
// capabilities, executable only by root and the droptrace group (which only
// the service's user is in).
//
// Who can read what:
//   - the logs (each profile's log folder): the service writes them; the
//     droptrace-logs group reads them (the desktop app's users are added to
//     it); root reads everything. Folders 2750 (setgid: what the service
//     makes there takes the group), files 0640. People are never
//     put in the droptrace group itself: that would let them run the copy
//     with the capabilities.
//   - secrets.conf and the web page's key: owned by the droptrace user, 0600,
//     so the service reads them and nobody else but root can.
//   - the other config files stay root's, readable by everyone.

// EnsureServiceUser makes the droptrace system user and group if they're
// missing: useradd on most distros, adduser on busybox (Alpine).
func EnsureServiceUser() error {
	if _, _, ok := platform.ServiceIDs(); ok {
		return ensureLogGroup()
	}
	nologin := "/usr/sbin/nologin"
	if !human.FileExists(nologin) {
		nologin = "/sbin/nologin"
	}
	if !human.FileExists(nologin) {
		nologin = "/bin/false"
	}
	var err error
	switch {
	case platform.HaveCmd("useradd"):
		err = platform.RunQuiet("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent",
			"--shell", nologin, "--comment", "DropTrace monitor", platform.SvcUser)
	case platform.HaveCmd("adduser") && platform.HaveCmd("addgroup"): // busybox
		platform.RunQuiet("addgroup", "-S", platform.SvcUser)
		err = platform.RunQuiet("adduser", "-S", "-D", "-H", "-h", "/nonexistent", "-s", nologin, "-G", platform.SvcUser, "-g", "DropTrace monitor", platform.SvcUser)
	default:
		return fmt.Errorf("neither useradd nor adduser is installed, so the %s user can't be made", platform.SvcUser)
	}
	if err != nil {
		return err
	}
	if _, _, ok := platform.ServiceIDs(); !ok {
		return fmt.Errorf("the %s user was made but can't be found", platform.SvcUser)
	}
	return ensureLogGroup()
}

// ensureLogGroup makes the droptrace-logs group if it's missing.
func ensureLogGroup() error {
	if _, ok := LogGroupID(); ok {
		return nil
	}
	var err error
	switch {
	case platform.HaveCmd("groupadd"):
		err = platform.RunQuiet("groupadd", "--system", platform.LogGroup)
	case platform.HaveCmd("addgroup"): // busybox
		err = platform.RunQuiet("addgroup", "-S", platform.LogGroup)
	default:
		return fmt.Errorf("neither groupadd nor addgroup is installed, so the %s group can't be made", platform.LogGroup)
	}
	if err != nil {
		return err
	}
	if _, ok := LogGroupID(); !ok {
		return fmt.Errorf("the %s group was made but can't be found", platform.LogGroup)
	}
	return nil
}

// LogGroupID is the droptrace-logs group's gid, when it exists.
func LogGroupID() (int, bool) {
	g, err := user.LookupGroup(platform.LogGroup)
	if err != nil {
		return 0, false
	}
	gid, err := strconv.Atoi(g.Gid)
	return gid, err == nil
}

// logModes are the log folders' and files' modes: the droptrace-logs group reads
// them, unless LOGS_READABLE_BY is admins (then only the service and root).
// The folders are setgid, so a file the service makes later (each day's logs,
// the status files, a new profile's folder) takes the folder's group,
// droptrace-logs, not the service's own (#40).
func logModes(adminOnly bool) (dir, file os.FileMode) {
	if adminOnly {
		return 0o700, 0o600
	}
	return os.ModeSetgid | 0o750, 0o640
}

// RestrictLogUmask makes the service create its files 0600 (folders 0700)
// when LOGS_READABLE_BY is admins, whatever mode the code asks for.
func RestrictLogUmask(cfg *config.Config) {
	if cfg != nil && cfg.LogsAdminOnly {
		syscall.Umask(0o077)
	}
}

// LogDirProblem is Windows only: on Linux the service's own user owns the
// log folder, and root never follows links in it.
func LogDirProblem(*config.Config) string { return "" }

// ActiveLogsAdminOnly reads LOGS_READABLE_BY from the active profile.
func ActiveLogsAdminOnly() bool {
	cfg, _, _ := config.LoadConfig(config.DefaultConfigPath())
	return cfg != nil && cfg.LogsAdminOnly
}

// FixServiceOwnership gives every profile's log folder to the service: the
// service's user owns them and DropTrace's files in them, the group reads
// (unless LOGS_READABLE_BY is admins). With admins, the profiles' config
// files become root:droptrace 0640 too, so only root and the service read
// them; with users they're root's and readable by everyone.
// It also makes the requests folder (requests_linux.go).
// Run as root after anything that writes there (install, cleanup, saving a
// baseline or speed test, a profile change, a foreground run), so a file root
// made never stops the service writing. Only DropTrace's own files are
// touched in a custom LOG_DIR.
func FixServiceOwnership() {
	if os.Geteuid() != 0 || platform.UserMode() || platform.Docker() || config.CfgExplicit {
		return
	}
	uid, gid, ok := platform.ServiceIDs()
	if !ok {
		return
	}
	// A failure is reported (once, with a count), not ignored: it can leave
	// a file the service can't write, or one more readable than it should be.
	var failN int
	var firstFail error
	fail := func(err error) {
		if err != nil {
			if failN == 0 {
				firstFail = err
			}
			failN++
		}
	}
	defer func() {
		if failN > 0 {
			platform.LogWarn(fmt.Sprintf("couldn't set the owner or permissions of %d of DropTrace's files: %v", failN, firstFail))
		}
	}()
	adminOnly := ActiveLogsAdminOnly()
	logDirMode, logFileMode := logModes(adminOnly)
	logGID := gid // before droptrace-logs exists (an install being upgraded)
	if g, ok := LogGroupID(); ok {
		logGID = g
	}
	// set gives p its owner and mode, never following a link.
	set := func(p string, uid, gid int, mode os.FileMode) {
		if err := setOwnerMode(p, uid, gid, mode); err != nil {
			fail(err)
		}
	}
	fail(prepareRequests(uid, logGID, gid, adminOnly))
	fail(prepareWebSave(uid, gid))
	confGID, confMode := 0, os.FileMode(0o644)
	if adminOnly {
		confGID, confMode = gid, 0o640
	}
	if entries, err := os.ReadDir(config.ProfilesRoot(config.ConfigRoot())); err == nil {
		for _, e := range entries {
			if !e.IsDir() || config.ValidProfileName(e.Name()) != nil {
				continue
			}
			for _, f := range []string{config.FileCore, config.FileEvents, config.FileReport} {
				p := filepath.Join(config.ProfilesRoot(config.ConfigRoot()), e.Name(), f)
				if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
					set(p, 0, confGID, confMode)
				}
			}
		}
	}
	// The log folders: the service's user owns them, so it could swap any
	// folder in them for a link at any moment. Everything below the logs
	// folder is reached through open folder handles (openat, never
	// following a link), not by path, so root can't be led anywhere else.
	root := config.LogRoot()
	rootFD, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err == nil {
		fixLogFolder(rootFD, root, true, uid, gid, logGID, logDirMode, logFileMode, fail)
		syscall.Close(rootFD)
	}
	for _, dir := range config.AllLogDirs(config.DefaultConfigPath()) {
		var fd int
		var err error
		rel, rerr := filepath.Rel(root, dir)
		inRoot := rerr == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
		if inRoot {
			fd, err = openBelow(root, rel)
		} else {
			// A LOG_DIR outside the logs folder: one an administrator set,
			// in folders the service doesn't own; only its last part could
			// be the service's, and that isn't followed.
			fd, err = syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		}
		if err != nil {
			continue // not there yet, or a link: never followed as root
		}
		fixLogFolder(fd, dir, inRoot, uid, gid, logGID, logDirMode, logFileMode, fail)
		syscall.Close(fd)
	}
}

// openBelow opens the folder rel below root one part at a time, each with
// openat and O_NOFOLLOW, so no part of the way can be a link.
func openBelow(root, rel string) (int, error) {
	fd, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		if part == "" || part == "." || part == ".." {
			syscall.Close(fd)
			return -1, syscall.EINVAL
		}
		next, err := syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		syscall.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

// fixLogFolder gives the open folder dirFD, and DropTrace's files in it, to
// the service (every file, inRoot: the logs folder's own), and its folder of
// Diagnostics photos with them. Files are opened from the folder's handle
// without following links; other sub-folders are left for their own turn.
func fixLogFolder(dirFD int, name string, inRoot bool, uid, gid, logGID int, dirMode, fileMode os.FileMode, fail func(error)) {
	own := func(n string) bool { return inRoot || logstore.OwnLogFile(n) }
	fixFolderFiles(dirFD, name, own, uid, gid, logGID, dirMode, fileMode, fail)
	photos, err := syscall.Openat(dirFD, config.DiagPhotosDir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return // none, or a link: never followed as root
	}
	defer syscall.Close(photos)
	fixFolderFiles(photos, filepath.Join(name, config.DiagPhotosDir), logstore.OwnPhotoFile, uid, gid, logGID, dirMode, fileMode, fail)
}

// fixFolderFiles gives the open folder dirFD to the service, and the files
// straight in it that are DropTrace's own.
func fixFolderFiles(dirFD int, name string, own func(string) bool, uid, gid, logGID int, dirMode, fileMode os.FileMode, fail func(error)) {
	fail(fdOwnerMode(dirFD, name, uid, logGID, dirMode))
	dup, err := syscall.Dup(dirFD)
	if err != nil {
		fail(err)
		return
	}
	d := os.NewFile(uintptr(dup), name)
	entries, _ := d.ReadDir(-1)
	d.Close()
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() || !own(n) {
			continue // links, folders and other people's files
		}
		mode, g := fileMode, logGID
		if n == config.KeyFileName {
			mode, g = 0o600, gid
		}
		fd, err := syscall.Openat(dirFD, n, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err == syscall.ELOOP || err == syscall.ENOENT {
			continue
		}
		if err != nil {
			fail(&os.PathError{Op: "open", Path: filepath.Join(name, n), Err: err})
			continue
		}
		fail(fdOwnerMode(fd, filepath.Join(name, n), uid, g, mode))
		syscall.Close(fd)
	}
}

// fdOwnerMode sets an open file's or folder's owner and mode (with setgid,
// for a folder, when mode has it). Anything but a file or folder is left.
func fdOwnerMode(fd int, p string, uid, gid int, mode os.FileMode) error {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return &os.PathError{Op: "stat", Path: p, Err: err}
	}
	if t := st.Mode & syscall.S_IFMT; t != syscall.S_IFREG && t != syscall.S_IFDIR {
		return nil
	}
	// Only what differs is changed: the web page's settings helper (#80)
	// can't set a setgid bit at all (RestrictSUIDSGID), and a log folder it
	// makes inside the logs folder inherits it anyway.
	if int(st.Uid) != uid || int(st.Gid) != gid {
		if err := syscall.Fchown(fd, uid, gid); err != nil {
			return &os.PathError{Op: "chown", Path: p, Err: err}
		}
		if err := syscall.Fstat(fd, &st); err != nil { // a chown can clear setgid
			return &os.PathError{Op: "stat", Path: p, Err: err}
		}
	}
	bits := uint32(mode.Perm())
	if mode&os.ModeSetgid != 0 && st.Mode&syscall.S_IFMT == syscall.S_IFDIR {
		bits |= syscall.S_ISGID
	}
	if st.Mode&(0o777|syscall.S_ISGID|syscall.S_ISUID|syscall.S_ISVTX) == bits {
		return nil
	}
	if err := syscall.Fchmod(fd, bits); err != nil {
		return &os.PathError{Op: "chmod", Path: p, Err: err}
	}
	return nil
}

// setOwnerMode sets a file's or folder's owner and mode (with setgid, for a
// folder, when mode has it) through a handle opened without following links: the service's user can change these
// folders, so between finding a file and setting it, it could be swapped for
// a link to something of root's. A link is left alone.
func setOwnerMode(p string, uid, gid int, mode os.FileMode) error {
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err == syscall.ELOOP {
		return nil // a link: never followed as root
	}
	if err != nil {
		return &os.PathError{Op: "open", Path: p, Err: err}
	}
	defer syscall.Close(fd)
	return fdOwnerMode(fd, p, uid, gid, mode)
}

// AddToLogGroup lets a person read the logs (the desktop app's dashboard):
// the user who ran sudo, for desktop-install.
func AddToLogGroup(name string) error {
	if name == "" || name == "root" {
		return nil
	}
	if u, err := user.Lookup(name); err == nil {
		if gids, err := u.GroupIds(); err == nil {
			if g, err := user.LookupGroup(platform.LogGroup); err == nil {
				for _, id := range gids {
					if id == g.Gid {
						return nil
					}
				}
			}
		}
	}
	if platform.HaveCmd("usermod") {
		return platform.RunQuiet("usermod", "-a", "-G", platform.LogGroup, name)
	}
	if platform.HaveCmd("addgroup") {
		return platform.RunQuiet("addgroup", name, platform.LogGroup)
	}
	if platform.HaveCmd("gpasswd") {
		return platform.RunQuiet("gpasswd", "-a", name, platform.LogGroup)
	}
	return fmt.Errorf("can't add %s to the %s group (no usermod, addgroup or gpasswd)", name, platform.LogGroup)
}

// InstallServiceBinary is the copy of the program the non-systemd services
// run: root:droptrace 0750, with CAP_NET_RAW and CAP_NET_BIND_SERVICE as file
// capabilities, so it pings and serves the page while running as droptrace.
func InstallServiceBinary(src string, gid int) error {
	if err := os.MkdirAll(platform.SvcBinDir, 0o755); err != nil {
		return err
	}
	if err := platform.CopyFile(src, platform.SvcBinPath, 0o750); err != nil {
		return err
	}
	if err := os.Chown(platform.SvcBinPath, 0, gid); err != nil {
		return err
	}
	os.Chmod(platform.SvcBinPath, 0o750) // chown clears nothing here, but keep it exact
	return setFileCaps(platform.SvcBinPath, 1<<platform.CapNetRaw|1<<platform.CapNetBind)
}

// setFileCaps writes the file's permitted and effective capabilities, as
// setcap would (struct vfs_cap_data, revision 2), so libcap isn't needed.
func setFileCaps(path string, permitted uint64) error {
	b := make([]byte, 20)
	binary.LittleEndian.PutUint32(b[0:], platform.VfsCapRev2|platform.VfsCapEffect)
	binary.LittleEndian.PutUint32(b[4:], uint32(permitted)) // #nosec G115 -- capability bits 0-63, low word
	binary.LittleEndian.PutUint32(b[12:], uint32(permitted>>32))
	if err := syscall.Setxattr(path, platform.XattrCapsName, b, 0); err != nil {
		return fmt.Errorf("setting capabilities on %s: %v (does the filesystem support extended attributes?)", path, err)
	}
	return nil
}

// RunAsServiceUser is the command line prefix that starts a program as the
// droptrace user, for the SysV script: setpriv (util-linux) or su.
func RunAsServiceUser() string {
	if p, err := exec.LookPath("setpriv"); err == nil {
		return p + " --reuid=" + platform.SvcUser + " --regid=" + platform.SvcUser + " --init-groups"
	}
	return ""
}
