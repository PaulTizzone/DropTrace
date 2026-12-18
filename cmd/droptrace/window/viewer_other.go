// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package window

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

const ViewerInWindow = false

func ViewerWindow(*web.App, *analyser.ViewerSource) bool { return false }

func hasDisplay() bool { return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" }

// dialogTool is kdialog or zenity, whichever is installed (KDE first).
func dialogTool() string {
	if !hasDisplay() {
		return ""
	}
	for _, t := range []string{"kdialog", "zenity"} {
		if p, err := exec.LookPath(t); err == nil {
			return p
		}
	}
	return ""
}

func ViewerCanPick() bool { return dialogTool() != "" }

func PickViewerFile() (string, bool) {
	return pickFile("Open DropTrace logs", "DropTrace exports", "*.zip *.tar.gz *.tgz")
}

// PickImportFile is the Open box for the desktop app's Import… (#32): a
// Viewer export is a ZIP.
func PickImportFile() (string, bool) {
	return pickFile("Import a Viewer export", "Viewer exports", "*.zip")
}

func pickFile(title, kind, patterns string) (string, bool) {
	tool := dialogTool()
	if tool == "" {
		return "", false
	}
	home, _ := os.UserHomeDir()
	var cmd *exec.Cmd
	if strings.HasSuffix(tool, "kdialog") {
		cmd = exec.Command(tool, "--title", title, "--getopenfilename", home, kind+" ("+patterns+")") // #nosec G204 -- fixed arguments
	} else {
		cmd = exec.Command(tool, "--file-selection", "--title="+title, "--file-filter="+kind+" | "+patterns, "--file-filter=All files | *") // #nosec G204 -- fixed arguments
	}
	out, err := cmd.Output()
	file := strings.TrimRight(string(out), "\r\n")
	if err != nil || file == "" {
		return "", false
	}
	return file, true
}

// ViewerMessage shows an error in a dialog when there's no terminal to read
// it in (the AppImage started from the file manager).
func ViewerMessage(msg string) {
	if fi, err := os.Stderr.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		return
	}
	tool := dialogTool()
	switch {
	case strings.HasSuffix(tool, "kdialog"):
		exec.Command(tool, "--title", "DropTrace Viewer", "--error", msg).Run() // #nosec G204 -- fixed arguments
	case tool != "":
		exec.Command(tool, "--error", "--title=DropTrace Viewer", "--no-markup", "--text="+msg).Run() // #nosec G204 -- fixed arguments
	}
}

func OpenURL(u string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", u).Start() // #nosec G204 -- an argument vector, no shell
	}
	return exec.Command("xdg-open", u).Start() // #nosec G204 -- an argument vector, no shell
}
