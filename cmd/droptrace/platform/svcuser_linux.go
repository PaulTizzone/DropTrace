// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"os"
	"os/user"
	"strconv"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

// The service's user and groups, and the file capabilities its copy of the
// program carries (system/svcuser_linux.go says who can read what).
const (
	SvcUser       = about.Name
	LogGroup      = LogGroupName // people who may read the logs
	SvcBinDir     = "/usr/local/lib/" + about.Name
	SvcBinPath    = SvcBinDir + "/" + about.Name + "-service"
	CapNetBind    = 10
	CapNetRaw     = 13
	VfsCapRev2    = 0x02000000
	VfsCapEffect  = 0x000001
	XattrCapsName = "security.capability"
)

// ServiceIDs is the droptrace user's uid and gid, when it exists.
func ServiceIDs() (uid, gid int, ok bool) {
	u, err := user.Lookup(SvcUser)
	if err != nil {
		return 0, 0, false
	}
	uid, e1 := strconv.Atoi(u.Uid)
	gid, e2 := strconv.Atoi(u.Gid)
	return uid, gid, e1 == nil && e2 == nil
}

// ProtectSecretFile: secrets.conf and the web page's key are 0600, owned by
// the service's user when there is one (so the service can read them; root
// can anyway), otherwise by root.
func ProtectSecretFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	if os.Geteuid() == 0 && !UserMode() {
		if uid, gid, ok := ServiceIDs(); ok {
			return os.Lchown(path, uid, gid)
		}
	}
	return nil
}
