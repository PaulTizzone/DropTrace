// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Kinds of web page sign-in, for the system's log (logSignIn). On Windows
// each has its own event ID in the Application log, for a SIEM to pick out.
const (
	SignInOK     = 10 // a right login (once per address an hour)
	SignInFailed = 11 // a wrong login
	SignInLocked = 12 // an address locked out after too many wrong logins
)
