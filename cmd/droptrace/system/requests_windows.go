// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"fmt"
	"os"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The requests folder, C:\ProgramData\DropTrace\requests: where the desktop
// app asks the service to run a speed test (engine/speedservice.go).
//
//	SYSTEM and Administrators: everything
//	the service (its own SID): list the folder, read and delete the requests;
//	       it can't write anything there
//	Users: add files, but not list the folder or open anyone else's
//	       (unless LOGS_READABLE_BY is admins: then nobody but administrators)
//	each file: whoever made it (CREATOR OWNER), SYSTEM and Administrators
//
// The service deletes any request through its right to delete the folder's
// files, whatever the file's own permissions say.
func requestsSDDL(adminOnly bool) string {
	svc := platform.ServiceSID(platform.SvcName)
	s := "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1300e9;;;" + svc + ")(A;OICIIO;FA;;;CO)" + platform.SettingsACE()
	if !adminOnly {
		s += "(A;;0x1000a2;;;BU)"
	}
	return s
}

// prepareRequests makes the requests folder (elevated), clearing old files.
func prepareRequests(adminOnly bool) error {
	dir := config.RequestsDir()
	if fi, err := os.Lstat(dir); err == nil && (!fi.IsDir() || isReparse(dir)) {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := platform.SetFolderSDDL(dir, requestsSDDL(adminOnly)); err != nil {
		return fmt.Errorf("setting permissions on %s: %v", dir, err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > time.Minute {
			os.Remove(dir + `\` + e.Name())
		}
	}
	return nil
}
