// SPDX-License-Identifier: GPL-3.0-or-later

package backend

import (
	"context"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// updateChecks is the monitor's own update check, with UPDATE_CHECK on: as
// the desktop app does it, 20 seconds after the start, then every six hours,
// until ctx ends. It asks GitHub for the latest release and, for a newer one,
// which security issues it fixes: for EVENT_SECURITY_UPDATE (#147) and the
// web page's banner (#81). It installs nothing. It runs whether or not the
// web page is on, so a server with only the command line is told too.
func updateChecks(ctx context.Context, mon *engine.Monitor) {
	if about.Version == "dev" || about.Version == "" {
		return
	}
	wait := time.NewTimer(updateFirst)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		}
		info, err := update.Check(false)
		if ctx.Err() != nil {
			return
		}
		mon.UpdateChecked(time.Now(), engine.UpdateCheckResult(false, engine.UpdateFromService, info, err))
		if err == nil {
			mon.SecurityUpdate(time.Now(), info)
		}
		wait.Reset(updateEvery)
	}
}

var updateFirst, updateEvery = 20 * time.Second, 6 * time.Hour
