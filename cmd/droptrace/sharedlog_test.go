package main

import (
	"os"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The scripts' config is written from the programs' settings: same keys,
// defaults and syntax (TARGETS ships with one target; TRACE_PROTOCOL is the
// scripts' own; PING_TIMEOUT stays within PING_EVERY).
func TestScriptsConfigMatchesPrograms(t *testing.T) {
	b, err := os.ReadFile("../../scripts/droptrace-scripts.conf")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(b), "\r\n", "\n") != strings.ReplaceAll(config.DefaultConfigText(config.FileScripts, nil), "\r\n", "\n") {
		t.Error("scripts/droptrace-scripts.conf is out of date: run  go run ./cmd/droptrace default-config scripts --out scripts/droptrace-scripts.conf  then scripts/tools/build-scripts.sh")
	}
	for _, d := range config.ScriptsSettingDefs() {
		if d.Key == "TRACE_PROTOCOL" {
			continue
		}
		if !config.HasDefault(d.Key) {
			t.Errorf("%s isn't a setting of the programs", d.Key)
			continue
		}
		for _, main := range config.SettingDefs {
			if main.Key == d.Key && main.Default != d.Default && d.Key != "TARGETS" && d.Key != "PING_TIMEOUT" {
				t.Errorf("%s: the scripts' default %q differs from the programs' %q", d.Key, d.Default, main.Default)
			}
		}
		if d.Key == "TARGETS" {
			if _, err := config.ParseTargets(d.Default, false); err != nil {
				t.Errorf("the scripts' TARGETS default isn't valid in droptrace.conf: %v", err)
			}
		}
	}
}

// The scripts write the earlier log format (2) until they're rewritten to
// write the raw log (docs/log-format.md) in #20; this test comes back then,
// checking they write the same lines as the engine.
func TestScriptsWriteTheSameLines(t *testing.T) {
	t.Skip("the scripts are on hold until #20: they still write log format 2")
}
