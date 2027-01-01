// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// #147: the app and the service never both tell of the same security update.
func TestUpdatePopup(t *testing.T) {
	plain := &update.ReleaseInfo{Version: "v1.1.0"}
	fix := &update.ReleaseInfo{Version: "v1.1.0", Fixes: []update.SecurityFix{{Version: "v1.1.0", Text: "x"}}}
	on, off := &config.Config{UpdateCheck: true}, &config.Config{}
	up, stale, hidden := &engine.StatusSnapshot{}, &engine.StatusSnapshot{Stale: true}, &engine.StatusSnapshot{NoAccess: true}
	for i, c := range []struct {
		info  *update.ReleaseInfo
		s     *engine.StatusSnapshot
		cfg   *config.Config
		title string
		show  bool
	}{
		{plain, up, on, "DropTrace v1.1.0 is available", true},
		{fix, up, on, "Security update: DropTrace v1.1.0", false}, // the monitor's own alert is shown
		{fix, up, off, "Security update: DropTrace v1.1.0", true},
		{fix, stale, on, "Security update: DropTrace v1.1.0", true},
		{fix, hidden, on, "Security update: DropTrace v1.1.0", true},
		{fix, nil, nil, "Security update: DropTrace v1.1.0", true},
	} {
		if title, show := updatePopup(c.info, c.s, c.cfg); title != c.title || show != c.show {
			t.Errorf("case %d: %q %v", i, title, show)
		}
	}
}
