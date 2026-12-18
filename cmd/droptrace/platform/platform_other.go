// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !linux

package platform

import (
	"fmt"
	"os"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

func ServiceStateText() string { return "not installed" }

func LogError(text string) { fmt.Fprintln(os.Stderr, about.Name+": error: "+text) }
func LogInfo(text string)  { fmt.Fprintln(os.Stderr, about.Name+": "+text) }
func LogWarn(text string)  { fmt.Fprintln(os.Stderr, about.Name+": warning: "+text) }

func ClockStatus() (int, string) { return -1, "" }

func WiredOrWifi(string) string { return "" }

// ProtectSecretFile: secrets.conf is written mode 0600, so only its owner
// (root, for the service's files) can read it.
func ProtectSecretFile(path string) error { return os.Chmod(path, 0o600) }
