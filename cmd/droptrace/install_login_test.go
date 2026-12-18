// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// fakeTerminal is a pipe holding what the person types (not a terminal, so
// echo is left alone).
func fakeTerminal(t *testing.T, typed string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() { io.WriteString(w, typed); w.Close() }()
	t.Cleanup(func() { r.Close() })
	return r
}

// The install's login questions (#28).
func TestAskWebLogin(t *testing.T) {
	cases := []struct {
		name, current, typed, user, pw string
		ok                             bool
	}{
		{"skip with Enter", "", "\n", "", "", false},
		{"set", "", "paul\nsecret1\nsecret1\n", "paul", "secret1", true},
		{"mismatch then match", "", "paul\nsecret1\nsecret2\nsecret3\nsecret3\n", "paul", "secret3", true},
		{"bad user name then good", "", "a:b\npaul\nsecret4\nsecret4\n", "paul", "secret4", true},
		{"empty password then good", "", "paul\n\n\nsecret5\nsecret5\n", "paul", "secret5", true},
		{"keep current user", "admin", "\nsecret6\nsecret6\n", "admin", "secret6", true},
		{"skip with current user", "admin", "-\n", "", "", false},
		{"three bad user names", "", "a:b\nc:d\ne:f\npaul\n", "", "", false},
		{"three mismatches", "", "p\naaaa\nbbbb\naaaa\nbbbb\naaaa\nbbbb\naaaa\naaaa\n", "", "", false},
		{"no input", "", "", "", "", false},
		{"input ends early", "", "paul\nsecret7\n", "", "", false},
	}
	for _, c := range cases {
		var out bytes.Buffer
		user, pw, ok := askWebLogin(fakeTerminal(t, c.typed), &out, c.current)
		if user != c.user || pw != c.pw || ok != c.ok {
			t.Errorf("%s: got %q %q %v, want %q %q %v", c.name, user, pw, ok, c.user, c.pw, c.ok)
		}
		if ok && strings.Contains(out.String(), pw) {
			t.Errorf("%s: the password was shown: %q", c.name, out.String())
		}
	}
}

func TestAskWebLoginAtInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileCore)
	t.Setenv("DT_LOG_DIR", dir)
	os.WriteFile(path, []byte(config.DefaultConfigText(config.FileCore, nil)), 0o644)
	asked := 0
	typed := ""
	old := installTerminal
	t.Cleanup(func() { installTerminal = old })
	installTerminal = func() (*os.File, io.Writer, func(), bool) {
		asked++
		if typed == "" {
			return nil, nil, nil, false // no terminal (RMM, cloud-init)
		}
		return fakeTerminal(t, typed), io.Discard, func() {}, true
	}

	// The page off: nothing to ask.
	o := map[string]string{}
	askWebLoginAtInstall(path, o)
	if asked != 0 || len(o) != 0 {
		t.Fatalf("page off: asked %d, settings %v", asked, o)
	}
	// No terminal: nothing changes, and the install's last lines say how.
	o = map[string]string{"WEB_PORT": "443"}
	askWebLoginAtInstall(path, o)
	if asked != 1 || len(o) != 1 {
		t.Fatalf("no terminal: asked %d, settings %v", asked, o)
	}
	// No login on purpose: nothing to ask.
	o = map[string]string{"WEB_PORT": "443", "WEB_NO_LOGIN": "yes"}
	askWebLoginAtInstall(path, o)
	if asked != 1 {
		t.Fatal("WEB_NO_LOGIN=yes shouldn't ask")
	}
	// At a terminal: the answers join the install's settings and save hashed.
	typed = "paul\npw\npw\n"
	o = map[string]string{"WEB_PORT": "443"}
	askWebLoginAtInstall(path, o)
	if o["WEB_USER"] != "paul" || o[config.PlainPasswordKey] != "pw" {
		t.Fatalf("at a terminal: settings %v", o)
	}
	if err := config.SaveConfigSet(path, o, true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	s, _ := os.ReadFile(filepath.Join(dir, config.FileSecrets))
	if strings.Contains(string(b)+string(s), "=pw") || !strings.Contains(string(s), config.HashScheme) {
		t.Fatal("the password should be saved only as its hash in secrets.conf")
	}
	// A reinstall or update with the login set: not asked again.
	n := asked
	askWebLoginAtInstall(path, map[string]string{"WEB_PORT": "443"})
	if asked != n {
		t.Fatal("a login already set shouldn't be asked for again")
	}
}
