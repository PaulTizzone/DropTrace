// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// LogSignIn writes a web page sign-in to the service's log (the journal, or
// the service manager's log), where a SIEM can collect it.
func LogSignIn(kind int, text string) {
	if kind == SignInOK {
		LogInfo(text)
		return
	}
	LogWarn(text)
}
