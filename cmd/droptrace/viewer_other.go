//go:build !windows

package main

// The Viewer outside Windows: the page opens in the person's browser, and the
// file is picked with KDE's or GNOME's own dialog when one is installed.

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

const viewerInWindow = false

func viewerWindow(*app, *viewerSource) bool { return false }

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

func viewerCanPick() bool { return dialogTool() != "" }

func pickViewerFile() (string, bool) {
	tool := dialogTool()
	if tool == "" {
		return "", false
	}
	home, _ := os.UserHomeDir()
	var cmd *exec.Cmd
	if strings.HasSuffix(tool, "kdialog") {
		cmd = exec.Command(tool, "--title", "Open DropTrace logs", "--getopenfilename", home, "DropTrace exports (*.zip *.tar.gz *.tgz)") // #nosec G204 -- fixed arguments
	} else {
		cmd = exec.Command(tool, "--file-selection", "--title=Open DropTrace logs", "--file-filter=DropTrace exports | *.zip *.tar.gz *.tgz", "--file-filter=All files | *") // #nosec G204 -- fixed arguments
	}
	out, err := cmd.Output()
	file := strings.TrimRight(string(out), "\r\n")
	if err != nil || file == "" {
		return "", false
	}
	return file, true
}

// viewerMessage shows an error in a dialog when there's no terminal to read
// it in (the AppImage started from the file manager).
func viewerMessage(msg string) {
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

func openURL(u string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", u).Start() // #nosec G204 -- an argument vector, no shell
	}
	return exec.Command("xdg-open", u).Start() // #nosec G204 -- an argument vector, no shell
}
