// SPDX-License-Identifier: GPL-3.0-or-later

package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// A new install writes its layout number; an install laid out by another
// version is refused, and its layout file left alone.
func TestCheckLayout(t *testing.T) {
	root := filepath.Join(t.TempDir(), "droptrace")
	path := filepath.Join(root, config.LayoutFileName)
	if err := checkLayoutAt(root); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.TrimSpace(string(b)) != "1" {
		t.Fatalf("layout file: %q", b)
	}
	if err := checkLayoutAt(root); err != nil {
		t.Errorf("the same layout again: %v", err)
	}
	for _, other := range []string{"2\n", "0\n", "x\n"} {
		os.WriteFile(path, []byte(other), 0o644)
		if err := checkLayoutAt(root); err == nil || !strings.Contains(err.Error(), "another DropTrace version") {
			t.Errorf("layout %q: %v", other, err)
		}
		if b, _ := os.ReadFile(path); string(b) != other {
			t.Errorf("layout %q was changed to %q", other, b)
		}
	}
}
