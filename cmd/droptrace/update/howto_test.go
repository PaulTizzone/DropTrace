// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"runtime"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The banner shows a release only when it's newer than this one, and never
// in a development build (#81).
func TestAvailable(t *testing.T) {
	oldV, oldL := about.Version, latest.Load()
	t.Cleanup(func() { about.Version = oldV; latest.Store(oldL) })

	latest.Store(nil)
	about.Version = "v0.5.1-beta"
	if Available() != nil {
		t.Error("nothing checked yet, but a release is available")
	}
	Remember(&ReleaseInfo{Version: "v0.5.1-beta"})
	if Available() != nil {
		t.Error("the same version is offered")
	}
	Remember(&ReleaseInfo{Version: "v0.6.0-beta"})
	if a := Available(); a == nil || a.Version != "v0.6.0-beta" {
		t.Errorf("newer release: %+v", a)
	}
	about.Version = "dev"
	if Available() != nil {
		t.Error("a development build offers an update")
	}
}

// Each install is told its own way to update.
func TestHowToUpdate(t *testing.T) {
	old := platform.Packaging
	t.Cleanup(func() { platform.Packaging = old })
	t.Setenv("FLATPAK_ID", "")

	platform.Packaging = "docker"
	if h := HowToUpdate(); h.Kind != "docker" || !strings.Contains(h.Text, "docker compose pull") {
		t.Errorf("docker: %+v", h)
	}
	platform.Packaging = ""
	want, cmd := "linux", "sudo droptrace update"
	if runtime.GOOS == "windows" {
		want, cmd = "windows", "  droptrace update"
	}
	if h := HowToUpdate(); h.Kind != want || !strings.Contains(h.Text, cmd) {
		t.Errorf("%s: %+v", want, h)
	}
	if runtime.GOOS == "linux" {
		t.Setenv("FLATPAK_ID", platform.AppID)
		if h := HowToUpdate(); h.Kind != "flatpak" || !strings.Contains(h.Text, "flatpak update "+platform.AppID) {
			t.Errorf("flatpak: %+v", h)
		}
	}
}
