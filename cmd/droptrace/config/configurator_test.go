package config

import (
	"os"
	"strings"
	"testing"
)

// Files with secrets in them come back without the secrets; secrets.conf
// isn't read at all.
func TestConfiguratorLeavesOutSecrets(t *testing.T) {
	files := map[string]string{}
	for _, f := range []string{FileCore, FileEvents, FileReport, FileSecrets} {
		files[f] = DefaultConfigText(f, nil)
	}
	files[FileCore] += "WEBHOOK_URL=\"https://ntfy.sh/my-topic\"\n" + PlainPasswordKey + "=\"hunter2\"\n"
	s, err := ConfLoad(ModePrograms, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Text[FileSecrets]; ok {
		t.Error("secrets.conf was loaded")
	}
	p := s.Payload()
	for k := range p.Values {
		if IsSecretKey(k) || k == PlainPasswordKey {
			t.Errorf("the page was given %s", k)
		}
	}
	vals := MergeValues(p.Values, map[string]string{"KEEP_DAYS": "45"})
	out := s.Output(vals)
	got := map[string]string{}
	for _, f := range out.Files {
		got[f.Name] = f.Text
	}
	for _, f := range []string{FileCore, FileEvents, FileReport} {
		text, ok := got[f]
		if !ok {
			t.Fatalf("%s missing from the output", f)
		}
		if FileFormat(text) != ConfigVersion {
			t.Errorf("%s: format %d, want %d", f, FileFormat(text), ConfigVersion)
		}
		v, _ := ParseConfigText(text)
		for k := range v {
			if IsSecretKey(k) || k == PlainPasswordKey {
				t.Errorf("%s still holds %s", f, k)
			}
		}
	}
	if v, _ := ParseConfigText(got[FileCore]); v["KEEP_DAYS"] != "45" {
		t.Errorf("KEEP_DAYS = %q in the output", v["KEEP_DAYS"])
	}
	if _, ok := got[FileSecrets]; ok {
		t.Error("secrets.conf in the output")
	}
	// Loading the output again changes nothing.
	again, err := ConfLoad(ModePrograms, map[string]string{FileCore: got[FileCore], FileEvents: got[FileEvents], FileReport: got[FileReport]})
	if err != nil {
		t.Fatal(err)
	}
	if ch := again.Changes(vals); len(ch) != 0 {
		t.Errorf("reloaded output still differs: %v", ch)
	}
}

// A file in another config format is refused, with what to do.
func TestConfiguratorRefusesOtherFormats(t *testing.T) {
	cur := DefaultConfigText(FileCore, nil)
	for _, c := range []struct{ text, want string }{
		{"KEEP_DAYS=\"30\"\n", "no CONFIG_VERSION line"},
		{strings.Replace(cur, `CONFIG_VERSION="1"`, `CONFIG_VERSION="2"`, 1), "config format 2"},
		{strings.Replace(cur, `CONFIG_VERSION="1"`, `CONFIG_VERSION="x"`, 1), "isn't a number"},
	} {
		if _, err := ConfLoad(ModePrograms, map[string]string{FileCore: c.text}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.text[:min(len(c.text), 20)], err, c.want)
		}
	}
}

// From nothing, every file comes from the defaults; a loaded file's
// untouched lines are kept exactly.
func TestConfiguratorFreshAndKeep(t *testing.T) {
	s, _ := ConfLoad(ModePrograms, nil)
	out := s.Output(s.Payload().Values)
	if len(out.Files) != 4 {
		t.Fatalf("got %d files, want droptrace.conf, events.conf, report.conf and docker-compose.yml", len(out.Files))
	}
	if out.Files[0].Text != DefaultConfigText(FileCore, nil) {
		t.Error("a fresh droptrace.conf isn't the default one")
	}
	text := "# mine\nCONFIG_VERSION=\"1\"\nTARGETS=\"1.1.1.1 One\"   \n\n# keep me\nPING_EVERY=\"2\"\n"
	s, err := ConfLoad(ModePrograms, map[string]string{FileCore: text})
	if err != nil {
		t.Fatal(err)
	}
	vals := MergeValues(s.Payload().Values, map[string]string{"PING_EVERY": "3"})
	out = s.Output(vals)
	if len(out.Files) != 2 || out.Files[0].Name != FileCore {
		t.Fatalf("want droptrace.conf and the compose file only, got %+v", out.Files)
	}
	if !strings.Contains(out.Files[0].Text, "# mine\n") || !strings.Contains(out.Files[0].Text, "TARGETS=\"1.1.1.1 One\"   \n\n# keep me\nPING_EVERY=\"3\"") {
		t.Errorf("the loaded file wasn't kept:\n%s", out.Files[0].Text)
	}
	if _, err := ConfLoad(ModePrograms, map[string]string{FileCore: "CONFIG_VERSION=\"99\"\n"}); err == nil {
		t.Error("a newer file was accepted")
	}
}

// The checks are the program's, with the password taken as set on the machine.
func TestConfiguratorCheck(t *testing.T) {
	s, _ := ConfLoad(ModePrograms, nil)
	v := MergeValues(s.Payload().Values, map[string]string{"WEB_PORT": "443", "WEB_USER": "paul", "PING_EVERY": "x"})
	errs := s.Check(v)
	if errs["PING_EVERY"] == "" {
		t.Error("a bad PING_EVERY passed")
	}
	if len(errs) != 1 {
		t.Errorf("want only PING_EVERY, got %v", errs)
	}
	sc, _ := ConfLoad(modeScripts, nil)
	if e := sc.Check(sc.Payload().Values); len(e) != 0 {
		t.Errorf("the scripts' defaults have problems: %v", e)
	}
	e := sc.Check(map[string]string{"TARGETS": "2606:4700:4700::1111", "PING_EVERY": "1", "PING_TIMEOUT": "2", "TRACE_PROTOCOL": "gre"})
	if e["TARGETS"] != "" || e["PING_TIMEOUT"] == "" || e["TRACE_PROTOCOL"] == "" {
		t.Errorf("scripts check: %v", e)
	}
	if e := sc.Check(map[string]string{"TARGETS": "example.com"}); e["TARGETS"] == "" {
		t.Error("a host name passed as the scripts' target")
	}
	if out := sc.Output(sc.Payload().Values); len(out.Files) != 1 || out.Files[0].Text != DefaultConfigText(FileScripts, nil) {
		t.Error("the scripts' fresh file isn't the default one")
	}
}

// The repo's docker-compose.yml is the Configurator's, with the defaults.
func TestComposeUpToDate(t *testing.T) {
	b, err := os.ReadFile("../../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(b), "\r\n", "\n") != ComposeText(nil) {
		t.Error("docker-compose.yml is out of date: run  go run ./cmd/droptrace default-config compose --out docker-compose.yml")
	}
	c := ComposeText(map[string]string{"WEB_NO_LOGIN": "yes", "WEB_TLS": "off", "KEEP_DAYS": "7", "LOG_DIR": "/x", "WEB_TRUSTED_PROXY": "10.0.0.1", "TARGETS": "1.1.1.1 $dollar"})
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
