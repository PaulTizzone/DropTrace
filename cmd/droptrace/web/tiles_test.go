// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"regexp"
	"testing"
)

// Every summary block on Overview and Details has an explanation behind its (i)
// (#168), and there are none for blocks that are gone.
func TestTilesExplained(t *testing.T) {
	b, err := webFiles.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	shown, about := map[string]bool{}, map[string]bool{}
	for _, m := range regexp.MustCompile(`\btile\("(\w+)", "`).FindAllSubmatch(b, -1) {
		shown[string(m[1])] = true
	}
	for _, m := range regexp.MustCompile(`(?m)^    (\w+): \["`).FindAllSubmatch(b, -1) {
		about[string(m[1])] = true
	}
	// Details shows them all, 6, 3 or 2 across: 18 leaves no short row.
	if len(shown) != 18 {
		t.Errorf("Details has %d blocks, want 18 so that every row is full", len(shown))
	}
	for k := range shown {
		if !about[k] {
			t.Errorf("the %q block has no explanation in aboutTile", k)
		}
	}
	for k := range about {
		if !shown[k] {
			t.Errorf("aboutTile explains %q, which no block shows", k)
		}
	}
}
