// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// set --stdin reads KEY=value lines, so secrets needn't be on a command line.
func TestSetArgsStdin(t *testing.T) {
	var warn bytes.Buffer
	in := "\ufeffWEB_PASSWORD=s3cret=with=equals\r\n# a comment\n\nALERT_1_URL=https://ntfy.sh/x\n"
	got, err := config.SetArgs([]string{"KEEP_DAYS=30", "--stdin"}, strings.NewReader(in), &warn)
	if err != nil {
		t.Fatal(err)
	}
	if got["KEEP_DAYS"] != "30" || got["WEB_PASSWORD"] != "s3cret=with=equals" || got["ALERT_1_URL"] != "https://ntfy.sh/x" {
		t.Fatalf("got %v", got)
	}
	if warn.Len() != 0 {
		t.Fatalf("secrets from stdin shouldn't warn: %q", warn.String())
	}
	if _, err := config.SetArgs([]string{"WEB_PASSWORD=x"}, strings.NewReader(""), &warn); err != nil || !strings.Contains(warn.String(), "--stdin") {
		t.Fatalf("a secret on the command line should warn: %v %q", err, warn.String())
	}
	_, err = config.SetArgs([]string{"--stdin"}, strings.NewReader("NOT_A_KEY=hunter2\n"), &warn)
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("an unknown key should fail without echoing its value: %v", err)
	}
	if _, err := config.SetArgs(nil, strings.NewReader(""), &warn); err == nil {
		t.Fatal("no changes should be an error")
	}
}

// Cleanup, compression and purge never follow a link in the log folder.
func TestLogLinksIgnored(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	target := filepath.Join(other, "precious.txt")
	os.WriteFile(target, []byte("keep me"), 0o644)
	link := filepath.Join(dir, "droptrace-2026-01-01.log")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("can't make links here:", err)
	}
	os.WriteFile(filepath.Join(dir, "droptrace-2026-01-02.log"), []byte("x\n"), 0o640)
	for _, d := range logstore.ListDays(dir) {
		for _, f := range d.Files {
			if f == link {
				t.Fatal("listDays listed a link")
			}
		}
	}
	if err := logstore.GzipFile(link); err == nil {
		t.Fatal("gzipFile compressed through a link")
	}
	if b, _ := os.ReadFile(target); string(b) != "keep me" {
		t.Fatal("the link's target changed")
	}
	// A planted .gz.tmp link isn't written through either.
	real := filepath.Join(dir, "droptrace-2026-01-02.log")
	os.Symlink(target, real+".gz.tmp")
	if err := logstore.GzipFile(real); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep me" {
		t.Fatal("compression wrote through a planted .gz.tmp link")
	}
}

// droptraceWXS is the MSI's source.
func droptraceWXS(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "packaging", "windows", "droptrace.wxs"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Every installer setting the MSI passes on is a known, non-secret setting, and
// every setting the MSI declares is passed on.
func TestMSIProperties(t *testing.T) {
	wxs := string(droptraceWXS(t))
	passed := map[string]bool{}
	for _, m := range regexp.MustCompile(`&quot;([A-Z0-9_]+)=\[([A-Z0-9_]+)\]&quot;`).FindAllStringSubmatch(wxs, -1) {
		if m[1] != m[2] {
			t.Errorf("the MSI passes %s on as %s", m[2], m[1])
		}
		passed[m[1]] = true
	}
	declared := map[string]bool{}
	for _, m := range regexp.MustCompile(`Property Id="([A-Z0-9_]+)"[^>]* Secure="yes"`).FindAllStringSubmatch(wxs, -1) {
		declared[m[1]] = true
	}
	own := map[string]bool{"CONFIG_FILE": true, "START_SERVICE": true, "INSTALLED_BY": true, "TRAY": true, "SERVICE_ACCOUNT": true, "PURGE": true}
	for k := range passed {
		if !declared[k] {
			t.Errorf("the MSI passes on %s, which isn't a property an administrator can set", k)
		}
		if !own[k] && (!config.IsKnownKey(k) || config.IsSecretKey(k)) {
			t.Errorf("the MSI passes on %s, which isn't a setting it may take", k)
		}
	}
	for k := range declared {
		if !passed[k] && !own[k] {
			t.Errorf("the MSI declares %s but never passes it on", k)
		}
	}
	for _, k := range []string{"WEB_NO_LOGIN", "WEB_SETTINGS", "LOGS_READABLE_BY", "DNS_SERVERS", "INSTALLED_BY", "UPDATE_AUTO", "UPDATE_WHEN", "UPDATE_SECURITY_NOW", "UPDATE_DELAY"} {
		if !passed[k] {
			t.Errorf("the MSI should take %s", k)
		}
	}
}

// The MSI's source must stay valid XML: WiX refuses a comment holding "--".
func TestMSISourceIsXML(t *testing.T) {
	var v struct{}
	if err := xml.Unmarshal(droptraceWXS(t), &v); err != nil {
		t.Fatal(err)
	}
}
