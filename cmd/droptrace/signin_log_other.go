//go:build !windows

package main

// logSignIn writes a web page sign-in to the service's log (the journal, or
// the service manager's log), where a SIEM can collect it.
func logSignIn(kind int, text string) {
	if kind == signInOK {
		logInfo(text)
		return
	}
	logWarn(text)
}
