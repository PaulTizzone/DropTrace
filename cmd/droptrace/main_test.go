package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The scripts have their own config, scripts/droptrace-scripts.conf: both engines
// carry it word for word as their default, and read every key in it.
func TestScriptsConfig(t *testing.T) {
	raw, err := os.ReadFile("../../scripts/droptrace-scripts.conf")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	block := func(path, open, close string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.ReplaceAll(string(b), "\r\n", "\n")
		i := strings.Index(s, open)
		if i < 0 {
			t.Fatalf("%s: no default config block", path)
		}
		s = s[i+len(open):]
		j := strings.Index(s, close)
		if j < 0 {
			t.Fatalf("%s: no default config block", path)
		}
		return s[:j]
	}
	// bash: a heredoc.
	if got := block("../../scripts/engine/droptrace.sh", "  cat <<'EOF'\n", "\nEOF\n") + "\n"; got != want {
		t.Error("droptrace.sh: the default config differs from droptrace-scripts.conf: run scripts/tools/build-scripts.sh")
	}
	// PowerShell: a list of '...' lines, with ' doubled.
	var lines []string
	for _, l := range strings.Split(block("../../scripts/engine/DropTrace.ps1", "    @(\n", "\n    ) -join"), "\n") {
		l = strings.TrimSpace(l)
		if len(l) < 2 || l[0] != '\'' || l[len(l)-1] != '\'' {
			t.Fatalf("DropTrace.ps1: config line isn't quoted: %q", l)
		}
		lines = append(lines, strings.ReplaceAll(l[1:len(l)-1], "''", "'"))
	}
	if got := strings.Join(lines, "\n") + "\n"; got != want {
		t.Error("DropTrace.ps1: the default config differs from droptrace-scripts.conf: run scripts/tools/build-scripts.sh")
	}
	// Every key in the file is one both engines read.
	sh, _ := os.ReadFile("../../scripts/engine/droptrace.sh")
	ps, _ := os.ReadFile("../../scripts/engine/DropTrace.ps1")
	m := regexp.MustCompile(`(?m)^SETTING_KEYS="([A-Z_ ]+)"`).FindSubmatch(sh)
	if m == nil {
		t.Fatal("SETTING_KEYS not found in droptrace.sh")
	}
	keys := regexp.MustCompile(`(?m)^([A-Z_]+)=`).FindAllStringSubmatch(want, -1)
	if len(keys) == 0 {
		t.Fatal("no settings in droptrace-scripts.conf")
	}
	for _, k := range keys {
		if k[1] == config.VersionKey {
			continue // the file's format, read by the engines' upgrade_config / Update-ConfigFormat
		}
		if !strings.Contains(" "+string(m[1])+" ", " "+k[1]+" ") {
			t.Errorf("droptrace.sh doesn't read %s", k[1])
		}
		if !regexp.MustCompile(`(?m)^    ` + k[1] + ` +=`).Match(ps) {
			t.Errorf("DropTrace.ps1 doesn't read %s", k[1])
		}
	}
}

// Through pkexec, only the desktop app's admin commands run, and only on a
// profile's config in the system config folder.
func TestPkexecAllowed(t *testing.T) {
	good := config.ProfileConfigPath("default")
	for _, c := range []struct {
		cfg  string
		args []string
		ok   bool
	}{
		{good, []string{"apply-config", "e30"}, true},
		{good, []string{"service-control", "restart"}, true},
		{good, []string{"cleanup"}, true},
		{good, []string{"profile", "use", "Work"}, true},
		{good, []string{"profile", "list"}, false},
		{good, []string{"profile", "network", "add", "Work"}, true},
		{good, []string{"profile", "network", "forget", "Work"}, false},
		{good, []string{"profile", "network"}, false},
		{good, []string{"export", "txt", "--out", "/etc/cron.d/x"}, false},
		{good, []string{"set", "LOG_DIR=/etc"}, false},
		{good, []string{"update", "--yes"}, true},
		{good, []string{"update"}, false},
		{good, []string{"update", "--yes", "--reinstall"}, false},
		{good, []string{"update", "--check"}, false},
		{good, []string{"logs-access"}, true},
		{good, []string{"logs-access", "someone"}, false},
		{good, nil, false},
		{"/tmp/evil/droptrace.conf", []string{"apply-config", "e30"}, false},
		{filepath.Join(filepath.Dir(good), "events.conf"), []string{"apply-config", "e30"}, false},
	} {
		if err := pkexecAllowed(c.cfg, c.args); (err == nil) != c.ok {
			t.Errorf("%s %v: got %v, want ok=%v", c.cfg, c.args, err, c.ok)
		}
	}
}

// The tray build's options alone open the tray: the autostart entry runs
// `droptrace-gui --background`.
func TestWithDefaultCommand(t *testing.T) {
	was := about.DefaultCommand
	defer func() { about.DefaultCommand = was }()
	about.DefaultCommand = "tray"
	for in, want := range map[string]string{
		"":                "tray",
		"--background":    "tray --background",
		"--settings":      "tray --settings",
		"--open":          "tray --open",
		"tray --settings": "tray --settings",
		"status":          "status",
		"--version":       "--version",
		"--help":          "--help",
	} {
		if got := strings.Join(withDefaultCommand(strings.Fields(in)), " "); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	about.DefaultCommand = ""
	if got := withDefaultCommand([]string{"--background"}); len(got) != 1 || got[0] != "--background" {
		t.Errorf("the CLI build changed its arguments: %v", got)
	}
}
