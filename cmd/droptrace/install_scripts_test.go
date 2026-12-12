package main

import (
	"os"
	"strings"
	"testing"
)

// #69: the test releases before v0.4.0-beta were withdrawn, so their download
// pages answer 404. An installer that pins one of them fails at the download,
// on a machine where the user cannot do anything about it. The scripts are on
// hold for a rewrite (#20), so the ones published today come from the repo or
// the ZIP, not from a release.
func TestInstallScriptsDoNotFetchWithdrawnReleases(t *testing.T) {
	withdrawn := []string{"v0.1.0-alpha", "v0.2.0-alpha", "v0.3.0-alpha"}

	scripts := []string{
		"../../scripts/install-linux.sh",
		"../../scripts/install-macos.sh",
		"../../scripts/install-windows.ps1",
	}

	for _, path := range scripts {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(raw), "\r\n", "\n")
		for _, tag := range withdrawn {
			if strings.Contains(text, tag) {
				t.Errorf("%s still names %s: that release was withdrawn (#69), so the download answers 404", path, tag)
			}
		}
		if !strings.Contains(text, "releases/download") && !strings.Contains(text, "SCRIPTS_RELEASE") {
			continue
		}
		t.Errorf("%s downloads the engine from a release, and no published release ships it (#69, #20)", path)
	}
}
