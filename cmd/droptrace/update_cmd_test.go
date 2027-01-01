// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || windows

package main

import (
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

func TestUpdatedText(t *testing.T) {
	old := about.Version
	t.Cleanup(func() { about.Version = old })
	about.Version = "v0.5.1-beta"
	if got := updatedText("v0.5.1-beta"); got != "Reinstalled DropTrace v0.5.1-beta." {
		t.Errorf("reinstall: %q", got)
	}
	if got := updatedText("v0.6.0-beta"); got != "Updated to DropTrace v0.6.0-beta." {
		t.Errorf("update: %q", got)
	}
}

// An older release's signed files put up as a newer one's are refused.
func TestDownloadedVersion(t *testing.T) {
	out := []byte("droptrace v0.12.0-beta cli linux/amd64\n")
	if err := isVersion(versionSaid(out), "v0.12.0-beta"); err != nil {
		t.Error(err)
	}
	if isVersion(versionSaid(out), "v0.13.0-beta") == nil {
		t.Error("v0.12.0-beta's program was taken for v0.13.0-beta's")
	}
	if isVersion(versionSaid(nil), "v0.13.0-beta") == nil {
		t.Error("a program that says nothing was taken")
	}
}
