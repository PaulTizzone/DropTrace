// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"encoding/json"
	"testing"
)

// The release holds the Viewer's MSI and packages beside DropTrace's own
// (#112): the update takes DropTrace's MSI by its exact name, whatever order
// GitHub lists the files in.
func TestReleaseInfoPicksDropTracesMSI(t *testing.T) {
	names := []string{
		"DropTrace-Viewer-v0.8.0-beta-x64-setup.msi",
		"DropTrace-Viewer-v0.8.0-beta-arm64-setup.msi",
		"DropTrace-v0.8.0-beta-x64.msi",
		"DropTrace-v0.8.0-beta-arm64.msi",
		"DropTrace-Viewer-v0.8.0-beta-amd64.deb",
		"SHA256SUMS",
		"SHA256SUMS.sig",
	}
	for _, order := range [][]string{names, reversed(names)} {
		var r ghRelease
		r.Tag = "v0.8.0-beta"
		for _, n := range order {
			r.Assets = append(r.Assets, struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			}{n, "https://example.invalid/" + n})
		}
		for _, arch := range []string{"x64", "arm64"} {
			info := releaseInfo(r, arch)
			want := "DropTrace-v0.8.0-beta-" + arch + ".msi"
			if info.MSIName != want || info.MSI != "https://example.invalid/"+want {
				t.Errorf("%s: picked %q (%s), want %q", arch, info.MSIName, info.MSI, want)
			}
			if info.Sums == "" || info.SumsSig == "" || len(info.Assets) != len(names) {
				t.Errorf("%s: sums %q, sig %q, %d assets", arch, info.Sums, info.SumsSig, len(info.Assets))
			}
		}
	}

	// A release without this machine's MSI offers none.
	var r ghRelease
	json.Unmarshal([]byte(`{"tag_name":"v0.8.0","assets":[{"name":"DropTrace-Viewer-v0.8.0-x64-setup.msi","browser_download_url":"u"}]}`), &r)
	if info := releaseInfo(r, "x64"); info.MSI != "" {
		t.Errorf("took %q as DropTrace's MSI", info.MSIName)
	}
}

func reversed(s []string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[len(s)-1-i] = v
	}
	return out
}
