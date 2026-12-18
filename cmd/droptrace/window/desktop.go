// SPDX-License-Identifier: GPL-3.0-or-later

package window

import "github.com/PaulTizzone/droptrace/cmd/droptrace/web"

// The Viewer's page reaches this desktop's file dialogs and window through
// web.Desktop.
func init() {
	web.Desktop.CanPick = ViewerCanPick
	web.Desktop.PickFile = PickViewerFile
	web.Desktop.InWindow = func() bool { return ViewerInWindow }
	web.Desktop.OpenURL = OpenURL
}
