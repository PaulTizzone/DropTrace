// SPDX-License-Identifier: GPL-3.0-or-later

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

func TestMSIVersion(t *testing.T) {
	for name, want := range map[string]string{
		"DropTrace-v0.5.1-beta-x64.msi":   "v0.5.1-beta",
		"DropTrace-v1.0.0-arm64.msi":      "v1.0.0",
		"DropTrace-v0.5.1-beta.1-x64.msi": "v0.5.1-beta.1",
		"DropTrace-v0.5.1-beta-x86.msi":   "",
		"Other-v0.5.1-beta-x64.msi":       "",
		"DropTrace-v0.5.1 beta-x64.msi":   "",
		"DropTrace-v0.5.1-be-ta-x64.msi":  "",
	} {
		if got := msiVersion(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
