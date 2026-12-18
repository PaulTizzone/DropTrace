// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every Go file states its licence on its first line, so a file copied on its
// own still carries it (dev-docs/design/overview.md, Licence).
func TestGoFilesHaveSPDXLine(t *testing.T) {
	const line = "// SPDX-License-Identifier: GPL-3.0-or-later\n"
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(lf(b), line) {
			t.Errorf("%s doesn't start with %q", path, strings.TrimSpace(line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// LICENSE is the GPLv3 text unchanged, so GitHub and the Scorecard recognise
// it; the copyright and the WebView2 permission are in NOTICE.
func TestLicenceFiles(t *testing.T) {
	lic, err := os.ReadFile("../../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(lf(lic), "                    GNU GENERAL PUBLIC LICENSE\n                       Version 3, 29 June 2007\n") {
		t.Error("LICENSE isn't the GPLv3 text")
	}
	notice, err := os.ReadFile("../../NOTICE")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Copyright (C) 2026 Paul Tizzone", "either version 3 of the License, or (at your option) any later\nversion", "WebView2Loader.dll"} {
		if !strings.Contains(lf(notice), want) {
			t.Errorf("NOTICE doesn't say %q", want)
		}
	}
}

// lf gives a file's text with Unix line endings: Windows checkouts have CRLF.
func lf(b []byte) string {
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}
