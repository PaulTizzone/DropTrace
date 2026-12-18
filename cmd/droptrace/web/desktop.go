// SPDX-License-Identifier: GPL-3.0-or-later

package web

// Desktop is how the Viewer's page asks this computer's desktop for things.
// The window package fills it in at start (every build links it): it has the
// file dialogs and the window. Anything left nil isn't available.
var Desktop struct {
	CanPick  func() bool           // a file can be picked here
	PickFile func() (string, bool) // the Open box
	InWindow func() bool           // the Viewer is in its own window, not a browser
	OpenURL  func(string) error    // opens a link in the browser
}

func desktopCanPick() bool { return Desktop.CanPick != nil && Desktop.CanPick() }

func desktopInWindow() bool { return Desktop.InWindow != nil && Desktop.InWindow() }

func desktopPickFile() (string, bool) {
	if Desktop.PickFile == nil {
		return "", false
	}
	return Desktop.PickFile()
}
