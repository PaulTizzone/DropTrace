//go:build windows

package main

import "testing"

// An MSI upgrade is given the service's account as it is, so the update
// doesn't move it back to the default.
func TestMSIServiceAccount(t *testing.T) {
	for in, want := range map[string]string{
		`NT SERVICE\droptrace`:      "Service",
		`NT AUTHORITY\LocalService`: "LocalService",
		`LocalSystem`:               "LocalSystem",
		``:                          "Service",
	} {
		if got := msiServiceAccount(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}
