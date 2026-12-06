package main

import (
	"os"
	"strings"
	"testing"
)

// The alpha's real files come back upgraded, without their secrets, and with
// only the changed lines rewritten.
func TestConfiguratorAlphaFiles(t *testing.T) {
	files := map[string]string{}
	for _, f := range []string{fileCore, fileEvents, fileReport, fileSecrets} {
		b, err := os.ReadFile("testdata/v0.1.0-alpha/" + f)
		if err != nil {
			t.Fatal(err)
		}
		files[f] = string(b)
	}
	s, err := confLoad(modePrograms, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Text[fileSecrets]; ok {
		t.Error("secrets.conf was loaded")
	}
	p := s.payload()
	for k := range p.Values {
		if isSecretKey(k) || k == plainPasswordKey {
			t.Errorf("the page was given %s", k)
		}
	}
	vals := mergeValues(p.Values, map[string]string{"KEEP_DAYS": "45"})
	out := s.output(vals)
	got := map[string]string{}
	for _, f := range out.Files {
		got[f.Name] = f.Text
	}
	for _, f := range []string{fileCore, fileEvents, fileReport} {
		text, ok := got[f]
		if !ok {
			t.Fatalf("%s missing from the output", f)
		}
		if fileFormat(text) != configVersion {
			t.Errorf("%s: format %d, want %d", f, fileFormat(text), configVersion)
		}
		v, _ := parseConfigText(text)
		for k := range v {
			if isSecretKey(k) || k == plainPasswordKey {
				t.Errorf("%s still holds %s", f, k)
			}
		}
	}
	if v, _ := parseConfigText(got[fileCore]); v["KEEP_DAYS"] != "45" {
		t.Errorf("KEEP_DAYS = %q in the output", v["KEEP_DAYS"])
	}
	if _, ok := got[fileSecrets]; ok {
		t.Error("secrets.conf in the output")
	}
	// Loading the output again changes nothing.
	again, err := confLoad(modePrograms, map[string]string{fileCore: got[fileCore], fileEvents: got[fileEvents], fileReport: got[fileReport]})
	if err != nil {
		t.Fatal(err)
	}
	if ch := again.changes(vals); len(ch) != 0 {
		t.Errorf("reloaded output still differs: %v", ch)
	}
}

// From nothing, every file comes from the defaults; a loaded file's
// untouched lines are kept exactly.
func TestConfiguratorFreshAndKeep(t *testing.T) {
	s, _ := confLoad(modePrograms, nil)
	out := s.output(s.payload().Values)
	if len(out.Files) != 4 {
		t.Fatalf("got %d files, want droptrace.conf, events.conf, report.conf and docker-compose.yml", len(out.Files))
	}
	if out.Files[0].Text != defaultConfigText(fileCore, nil) {
		t.Error("a fresh droptrace.conf isn't the default one")
	}
	text := "# mine\nTARGETS=\"1.1.1.1 One\"   \n\n# keep me\nPING_EVERY=\"2\"\n"
	s, err := confLoad(modePrograms, map[string]string{fileCore: text})
	if err != nil {
		t.Fatal(err)
	}
	vals := mergeValues(s.payload().Values, map[string]string{"PING_EVERY": "3"})
	out = s.output(vals)
	if len(out.Files) != 2 || out.Files[0].Name != fileCore {
		t.Fatalf("want droptrace.conf and the compose file only, got %+v", out.Files)
	}
	if !strings.Contains(out.Files[0].Text, "# mine\n") || !strings.Contains(out.Files[0].Text, "TARGETS=\"1.1.1.1 One\"   \n\n# keep me\nPING_EVERY=\"3\"") {
		t.Errorf("the loaded file wasn't kept:\n%s", out.Files[0].Text)
	}
	if _, err := confLoad(modePrograms, map[string]string{fileCore: "CONFIG_VERSION=\"99\"\n"}); err == nil {
		t.Error("a newer file was accepted")
	}
}

// The checks are the program's, with the password taken as set on the machine.
func TestConfiguratorCheck(t *testing.T) {
	s, _ := confLoad(modePrograms, nil)
	v := mergeValues(s.payload().Values, map[string]string{"WEB_PORT": "443", "WEB_USER": "paul", "PING_EVERY": "x"})
	errs := s.check(v)
	if errs["PING_EVERY"] == "" {
		t.Error("a bad PING_EVERY passed")
	}
	if len(errs) != 1 {
		t.Errorf("want only PING_EVERY, got %v", errs)
	}
	sc, _ := confLoad(modeScripts, nil)
	if e := sc.check(sc.payload().Values); len(e) != 0 {
		t.Errorf("the scripts' defaults have problems: %v", e)
	}
	e := sc.check(map[string]string{"TARGETS": "2606:4700:4700::1111", "PING_EVERY": "1", "PING_TIMEOUT": "2", "TRACE_PROTOCOL": "gre"})
	if e["TARGETS"] != "" || e["PING_TIMEOUT"] == "" || e["TRACE_PROTOCOL"] == "" {
		t.Errorf("scripts check: %v", e)
	}
	if e := sc.check(map[string]string{"TARGETS": "example.com"}); e["TARGETS"] == "" {
		t.Error("a host name passed as the scripts' target")
	}
	if out := sc.output(sc.payload().Values); len(out.Files) != 1 || out.Files[0].Text != defaultConfigText(fileScripts, nil) {
		t.Error("the scripts' fresh file isn't the default one")
	}
}

// The repo's docker-compose.yml is the Configurator's, with the defaults.
func TestComposeUpToDate(t *testing.T) {
	b, err := os.ReadFile("../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(b), "\r\n", "\n") != composeText(nil) {
		t.Error("docker-compose.yml is out of date: run  go run ./cmd/droptrace default-config compose --out docker-compose.yml")
	}
	c := composeText(map[string]string{"WEB_NO_LOGIN": "yes", "WEB_TLS": "off", "KEEP_DAYS": "7", "LOG_DIR": "/x", "WEB_TRUSTED_PROXY": "10.0.0.1", "TARGETS": "1.1.1.1 $dollar"})
	for _, want := range []string{`DT_WEB_NO_LOGIN: "yes"`, `DT_WEB_TLS: "off"`, `DT_WEB_PORT: "80"`, `DT_KEEP_DAYS: "7"`, `DT_WEB_TRUSTED_PROXY: "10.0.0.1"`, `DT_TARGETS: "1.1.1.1 $$dollar"`} {
		if !strings.Contains(c, want) {
			t.Errorf("compose file lacks %s", want)
		}
	}
	for _, bad := range []string{"DT_LOG_DIR", "DROPTRACE_PASSWORD:?", "DT_WEB_REDIRECT_PORT"} {
		if strings.Contains(c, bad) {
			t.Errorf("compose file has %s", bad)
		}
	}
}
