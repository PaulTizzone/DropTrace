package main

// Kinds of web page sign-in, for the system's log (logSignIn). On Windows
// each has its own event ID in the Application log, for a SIEM to pick out.
const (
	signInOK     = 10 // a right login (once per address an hour)
	signInFailed = 11 // a wrong login
	signInLocked = 12 // an address locked out after too many wrong logins
)
