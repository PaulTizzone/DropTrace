// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// docs/truenas.md gives the same settings twice, for the wizard (a table) and
// as YAML: both must be real settings, with values that are accepted, and agree.
func TestTrueNASGuideSettings(t *testing.T) {
	b, err := os.ReadFile("../../../docs/truenas.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	yaml := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^ +DT_([A-Z0-9_]+): "([^"]*)"`).FindAllStringSubmatch(text, -1) {
		yaml[m[1]] = m[2]
	}
	if len(yaml) < 7 {
		t.Fatalf("only %d settings found in the YAML", len(yaml))
	}
	t.Setenv("DT_LOG_DIR", t.TempDir())
	for k, v := range yaml {
		t.Setenv("DT_"+k, v)
	}
	c, err := BuildConfig(nil, true)
	if err != nil {
		t.Fatalf("the YAML's settings have problems: %v", err)
	}
	if c.KeepDays != 90 || c.MaxLogSize != 1024<<20 || c.DiskMinFree.Bytes != 1<<30 {
		t.Errorf("limits: %d days, %d bytes, %d free", c.KeepDays, c.MaxLogSize, c.DiskMinFree.Bytes)
	}
	for _, m := range regexp.MustCompile("DT_([A-Z0-9_]+)").FindAllStringSubmatch(text, -1) {
		if _, ok := yaml[m[1]]; !ok {
			t.Errorf("DT_%s is in the guide but not in its YAML", m[1])
		}
		if _, ok := c.Raw[m[1]]; !ok && m[1] != "WEB_PASSWORD" {
			t.Errorf("DT_%s isn't a setting", m[1])
		}
	}
	for _, m := range regexp.MustCompile("(?m)^\\| `DT_([A-Z0-9_]+)` \\| `([^`]*)` \\|").FindAllStringSubmatch(text, -1) {
		if yaml[m[1]] != m[2] {
			t.Errorf("DT_%s is %q in the wizard's table and %q in the YAML", m[1], m[2], yaml[m[1]])
		}
	}
}
