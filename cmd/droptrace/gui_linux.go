//go:build linux && gui && cgo

package main

import (
	"runtime"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/window"
)

func init() {
	runtime.LockOSThread() // GTK must stay on the main thread
	platformCommands["tray"] = window.CmdTray
}
