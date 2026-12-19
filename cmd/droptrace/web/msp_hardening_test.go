// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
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

// Every installer setting the MSI passes on is a known, non-secret setting, and
// every non-secret setting the MSI declares is passed on.
func TestMSIProperties(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "droptrace.wxs"))
	if err != nil {
		t.Skip(err)
	}
	wxs := string(b)
	for _, key := range []string{"WEB_PASSWORD", "WEB_PASSWORD_HASH", "ALERT_1_URL"} {
		if strings.Contains(wxs, "["+key+"]") || strings.Contains(wxs, `Property Id="`+key+`"`) {
			t.Errorf("the MSI must not take the secret %s", key)
		}
	}
	for _, key := range []string{"WEB_NO_LOGIN", "WEB_SETTINGS", "LOGS_READABLE_BY", "DNS_SERVERS"} {
		if !strings.Contains(wxs, key+"=["+key+"]") || !strings.Contains(wxs, `Property Id="`+key+`"`) {
			t.Errorf("the MSI should take %s", key)
		}
	}
}

// The MSI's source must stay valid XML: WiX refuses a comment holding "--".
func TestMSISourceIsXML(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "droptrace.wxs"))
	if err != nil {
		t.Skip(err)
	}
	var v struct{}
	if err := xml.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
}
