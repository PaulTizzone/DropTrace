// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && gui && cgo

package main

import "github.com/PaulTizzone/droptrace/cmd/droptrace/window"

func init() {
	platformCommands["tray"] = window.CmdTray
}
