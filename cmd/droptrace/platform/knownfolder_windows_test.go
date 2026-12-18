// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"strings"
	"testing"
)

// In a normal session, Windows' own Roaming AppData is %APPDATA%.
func TestRoamingAppData(t *testing.T) {
	got, err := RoamingAppData()
	if err != nil {
		t.Fatal(err)
	}
	if want := os.Getenv("APPDATA"); want != "" && !strings.EqualFold(got, want) {
		t.Errorf("RoamingAppData = %q, %%APPDATA%% = %q", got, want)
	}
}
