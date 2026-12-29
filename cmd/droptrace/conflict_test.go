// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// No file holds a merge conflict's markers. Go files wouldn't build, but a
// browser drops the rules beside them in a stylesheet without a word (#150),
// and the docs would just show them.
func TestNoConflictMarkers(t *testing.T) {
	marker := regexp.MustCompile(`(?m)^(<<<<<<<|>>>>>>>) `)
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == ".git" || n == "dist" || n == "configurator-saved" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if loc := marker.FindIndex(b); loc != nil {
			t.Errorf("%s has a merge conflict's markers", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
