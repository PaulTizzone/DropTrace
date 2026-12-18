// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseSizeOrPct(t *testing.T) {
	cases := map[string]SizeOrPct{
		"10%": {Pct: 10}, "0": {}, "": {}, "500M": {Bytes: 500 << 20}, "2G": {Bytes: 2 << 30},
		"1.5gb": {Bytes: 3 << 29}, "2GiB": {Bytes: 2 << 30}, "4096": {Bytes: 4096},
	}
	for in, want := range cases {
		got, err := parseSizeOrPct(in)
		if err != nil || got != want {
			t.Errorf("parseSizeOrPct(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"lots", "-5%", "G"} {
		if _, err := parseSizeOrPct(bad); err == nil {
			t.Errorf("parseSizeOrPct(%q) should fail", bad)
		}
	}
}

func TestConfigFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nt.conf")
	os.WriteFile(path, []byte(`# comment
CONFIG_VERSION="1"
TARGETS="1.1.1.1 Cloudflare, 8.8.8.8"
HOP_COUNT=5   # inline comment
TRACE_EVERY='600'
NOT_A_SETTING="x"
`), 0o644)
	t.Setenv("DT_KEEP_DAYS", "30")
	t.Setenv("DT_LOG_DIR", dir)
	c, warn, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(warn) != 1 || !strings.Contains(warn[0], "NOT_A_SETTING") {
		t.Errorf("warnings = %v", warn)
	}
	if len(c.Targets) != 2 || c.Targets[0].Label != "Cloudflare" || c.Targets[1].Label != "" {
		t.Errorf("targets = %+v", c.Targets)
	}
	if c.HopCount != 5 || c.TraceEvery != 10*time.Minute || c.KeepDays != 30 {
		t.Errorf("got hop %d trace %v keep %d", c.HopCount, c.TraceEvery, c.KeepDays)
	}
	if c.Sources["KEEP_DAYS"] != "environment (DT_KEEP_DAYS)" || c.Sources["TRACE_EVERY"] != "config file" || c.Sources["PING_EVERY"] != "default" {
		t.Errorf("sources wrong: %v", c.Sources)
	}
}

func TestConfigErrors(t *testing.T) {
	t.Setenv("DT_TARGETS", "google.com")
	t.Setenv("DT_DISK_MIN_FREE", "150%")
	t.Setenv("DT_EVENT_MY_RULE", "high | router | sometimes")
	_, _, err := LoadConfig("")
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"TARGETS", "DISK_MIN_FREE", "EVENT_MY_RULE"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestDefaultConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nt.conf")
	t.Setenv("DT_LOG_DIR", dir) // the default C:\ path can't be created away from Windows
	text := DefaultConfigText(FileCore, map[string]string{"KEEP_DAYS": "30"})
	text = updateConfigText(text, map[string]string{"HOP_COUNT": "4"})
	os.WriteFile(path, []byte(text), 0o644)
	c, warn, err := LoadConfig(path)
	if err != nil || len(warn) > 0 {
		t.Fatalf("default config doesn't load cleanly: %v %v", err, warn)
	}
	if c.KeepDays != 30 || c.HopCount != 4 {
		t.Errorf("overrides lost: keep %d hops %d", c.KeepDays, c.HopCount)
	}
	if runtime.GOOS == "windows" {
		if !strings.Contains(text, "\r\n") || strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
			t.Error("on Windows the default config should use Windows line endings throughout")
		}
	} else if strings.Contains(text, "\r") {
		t.Error("away from Windows the default config should use Unix line endings")
	}
}

// Notepad can save with a BOM, CRLF line endings, or as UTF-16 ("Unicode").
func TestConfigFileEncodings(t *testing.T) {
	dir := t.TempDir()
	body := "# comment\r\nCONFIG_VERSION=\"1\"\r\nHOP_COUNT=\"6\"\r\nTARGETS=\"1.1.1.1 Cloudflare\"\r\n"
	utf16le := []byte{0xFF, 0xFE}
	for _, r := range body {
		utf16le = append(utf16le, byte(r), byte(r>>8))
	}
	for name, data := range map[string][]byte{
		"bom":   append([]byte{0xEF, 0xBB, 0xBF}, body...),
		"crlf":  []byte(body),
		"utf16": utf16le,
	} {
		path := filepath.Join(dir, name+".conf")
		os.WriteFile(path, data, 0o644)
		t.Setenv("DT_LOG_DIR", dir)
		c, warn, err := LoadConfig(path)
		if err != nil || len(warn) > 0 {
			t.Errorf("%s: %v %v", name, err, warn)
			continue
		}
		if c.HopCount != 6 || len(c.Targets) != 1 || c.Targets[0].Label != "Cloudflare" {
			t.Errorf("%s: read hop %d targets %+v", name, c.HopCount, c.Targets)
		}
	}
}

// One config file works in every program edition: settings another edition
// uses (the web page, the GUI's update check) load without a warning, and
// LOG_DIR left empty means this system's standard place. The scripts' keys
// (TARGET, TRACE_PROTOCOL) get a note, not an error.
func TestSharedConfigLoadsEverywhere(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dt.conf")
	os.WriteFile(path, []byte("CONFIG_VERSION=\"1\"\nWEB_PORT=\"8080\"\nMETRICS=\"on\"\nTRACE_PROTOCOL=\"icmp\"\nUPDATE_CHECK=\"on\"\nHOP_COUNT=\"2\"\nLOG_DIR=\"\"\nTARGET=\"1.1.1.1\"\n"), 0o644)
	c, warn, err := LoadConfig(path)
	if err != nil || c.HopCount != 2 || c.WebPort != 8080 || !c.Metrics {
		t.Fatalf("err %v hops %d port %d", err, c.HopCount, c.WebPort)
	}
	if c.LogDir != DefaultLogDir() {
		t.Errorf("empty LOG_DIR = %q, want %q", c.LogDir, DefaultLogDir())
	}
	if len(warn) != 2 || !strings.Contains(strings.Join(warn, " "), "TARGETS") || !strings.Contains(strings.Join(warn, " "), "ICMP") {
		t.Errorf("warnings = %v", warn)
	}
}

// The Settings page changes only the lines it needs to, keeping comments,
// order, unknown keys and line endings.
func TestUpdateConfigTextKeepsEverythingElse(t *testing.T) {
	in := "# My notes\r\n# about this box\r\nHOP_COUNT=\"3\"   # was 5\r\nCUSTOM_THING=\"keep\"\r\n\r\n  export KEEP_DAYS=90\r\nHOP_COUNT=\"9\"\r\n"
	out := updateConfigText(in, map[string]string{"HOP_COUNT": "4", "KEEP_DAYS": "30", "TRACE_EVERY": "300", "PING_EVERY": "1"})
	want := "# My notes\r\n# about this box\r\nHOP_COUNT=\"4\"\r\nCUSTOM_THING=\"keep\"\r\n\r\n  export KEEP_DAYS=\"30\"\r\n" +
		"# HOP_COUNT=\"9\"   # (replaced by the line above)\r\n"
	if out != want {
		t.Errorf("got:\n%q\nwant:\n%q", out, want)
	}
	vals, _, _ := readConfigFile(writeTemp(t, out))
	if vals["HOP_COUNT"] != "4" || vals["KEEP_DAYS"] != "30" {
		t.Errorf("re-read: %v", vals)
	}
	// LF files stay LF.
	if out := updateConfigText("A=1\nHOP_COUNT=\"1\"\n", map[string]string{"HOP_COUNT": "2"}); out != "A=1\nHOP_COUNT=\"2\"\n" {
		t.Errorf("LF file: %q", out)
	}
}

func writeTemp(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), "c.conf")
	os.WriteFile(p, []byte(s), 0o644)
	return p
}

func TestSettingsChangesAndApply(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nt.conf")
	t.Setenv("DT_LOG_DIR", dir)
	os.WriteFile(path, []byte(updateConfigText(DefaultConfigText(FileCore, nil), map[string]string{"LOG_DIR": dir})), 0o644)
	file, _, _ := FileValues(path)
	vals := map[string]string{}
	for k, v := range file {
		vals[k] = v
	}
	vals["HOP_COUNT"] = "5"
	vals["TARGETS"] = "1.1.1.1 Cloudflare"
	ch := SettingsChanges(file, vals, false)
	if len(ch) != 2 || ch["HOP_COUNT"] != "5" {
		t.Fatalf("changes = %v", ch)
	}
	if err := ApplySettings(path, ch); err != nil {
		t.Fatal(err)
	}
	c, _, err := LoadConfig(path)
	if err != nil || c.HopCount != 5 || len(c.Targets) != 1 {
		t.Fatalf("after apply: %v %+v", err, c)
	}
	// Bad values are refused and the file is left alone.
	before, _ := os.ReadFile(path)
	if err := ApplySettings(path, map[string]string{"HOP_COUNT": "99"}); err == nil {
		t.Error("an invalid HOP_COUNT was saved")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("a refused change still touched the file")
	}
	if e := ErrorsByKey(fmt.Errorf("HOP_COUNT: too big\nTARGETS: bad")); e["HOP_COUNT"] != "too big" || e["TARGETS"] != "bad" {
		t.Errorf("errorsByKey = %v", e)
	}
}

func TestPathsAndEnv(t *testing.T) {
	for p, want := range map[string]bool{`C:\x`: true, `d:/logs`: true, `\\nas\share`: true, `logs`: false, `C:`: false} {
		if isAbsPath(p) != want {
			t.Errorf("isAbsPath(%q) = %v", p, !want)
		}
	}
	t.Setenv("DT_TEST_DIR", `C:\Data`)
	if got := expandEnv(`%DT_TEST_DIR%\logs\%NOPE%`); got != `C:\Data\logs\%NOPE%` {
		t.Errorf("expandEnv = %q", got)
	}
}

// The example config at the top of the repo must match what the program
// writes (with Unix line endings; Git may check it out with either).
func TestExampleConfigUpToDate(t *testing.T) {
	for _, f := range ConfigFileNames {
		b, err := os.ReadFile("../../../" + f)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.ReplaceAll(DefaultConfigText(f, nil), "\r\n", "\n")
		if strings.ReplaceAll(string(b), "\r\n", "\n") != want {
			arg := strings.TrimSuffix(f, ".conf") + " "
			if f == FileCore {
				arg = ""
			}
			t.Errorf("%s is out of date: run  go run ./cmd/droptrace default-config %s--out %s", f, arg, f)
		}
	}
}

// LAN_ADDRESSES (#91) take only devices on your side: private or link-local
// IPv4 addresses, each once, at most MaxLanAddrs.
func TestParseLanAddrs(t *testing.T) {
	ts, err := ParseLanAddrs("192.168.1.2 modem, 10.0.0.138, 169.254.1.1 (modem)")
	if err != nil || len(ts) != 3 || ts[0].Name() != "192.168.1.2 (modem)" || ts[2].Label != "modem" {
		t.Errorf("%+v (%v)", ts, err)
	}
	if ts, err := ParseLanAddrs(""); err != nil || ts != nil {
		t.Errorf("empty: %+v (%v)", ts, err)
	}
	for in, want := range map[string]string{
		"8.8.8.8":                  "isn't a private address",
		"100.64.0.1":               "isn't a private address", // the shared range is the ISP's
		"fd00::1":                  "IPv6",
		"modem.lan":                "not an IP address",
		"10.0.0.1, 10.0.0.1 again": "listed twice",
		"10.0.0.1, 10.0.0.2, 10.0.0.3, 10.0.0.4, 10.0.0.5, 10.0.0.6": "at most 5",
	} {
		if _, err := ParseLanAddrs(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v should mention %q", in, err, want)
		}
	}
}
