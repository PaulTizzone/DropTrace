// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows

package system

import (
	"errors"
	"os"
)

// No settings helper here (#80): the web page can't save.

func WebSaveDir() string { return "" }
func WebSaveAvailable() (bool, string) {
	return false, "saving from the web page isn't possible on this system"
}
func checkWebSaveFile(*os.File) error   { return errors.New("not on this system") }
func webSaveAnswerOwner(*os.File) error { return errors.New("not on this system") }
func startWebSaveHelper() error         { return nil }
func RemoveWebSave()                    {}
