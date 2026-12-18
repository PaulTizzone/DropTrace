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
