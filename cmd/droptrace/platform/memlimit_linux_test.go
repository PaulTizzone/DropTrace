// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGoMemoryLimit(t *testing.T) {
	dir := t.TempDir()
	v2, v1 := filepath.Join(dir, "memory.max"), filepath.Join(dir, "limit_in_bytes")
	for _, c := range []struct {
		v2, v1 string // "" for no file
		want   int64
	}{
		{"268435456\n", "", 107374180}, // 256 MB
		{"max\n", "", 0},
		{"", "268435456\n", 107374180},
		{"", "9223372036854771712\n", 0}, // v1's "no limit"
		{"0\n", "", 0},
		{"nonsense", "", 0},
		{"", "", 0},
	} {
		for f, s := range map[string]string{v2: c.v2, v1: c.v1} {
			os.Remove(f)
			if s != "" {
				if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if got := goMemoryLimit([]string{v2, v1}); got != c.want {
			t.Errorf("v2 %q, v1 %q: %d, want %d", c.v2, c.v1, got, c.want)
		}
	}
}
