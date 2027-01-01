// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

func atVersion(t *testing.T, v string) {
	t.Helper()
	old := about.Version
	about.Version = v
	t.Cleanup(func() { about.Version = old; known.file = nil })
	known.file = nil
}

func releaseJSON(t *testing.T, version string, fixes ...SecurityFix) []byte {
	t.Helper()
	b, err := json.Marshal(ReleaseFile{Format: 1, Version: version, Date: "2027-01-01", Security: fixes, Formats: Formats()})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFixesSince(t *testing.T) {
	f := &ReleaseFile{Version: "v0.13.0-beta", Security: []SecurityFix{
		{Version: "v0.10.0-beta", Text: "ten"},
		{Version: "v0.12.0-beta", Text: "twelve", Platforms: []string{"Windows"}},
		{Version: "v0.11.0-beta", Text: "eleven"},
		{Version: "v0.14.0-beta", Text: "not in this release"},
	}}
	for _, c := range []struct {
		running   string
		platforms []string
		want      []string
	}{
		{"v0.9.0-beta", []string{"windows"}, []string{"v0.12.0-beta", "v0.11.0-beta", "v0.10.0-beta"}}, // releases skipped
		{"v0.11.0-beta", []string{"windows"}, []string{"v0.12.0-beta"}},
		{"v0.11.0-beta", []string{"linux"}, nil}, // for another platform
		{"v0.10.0-beta", []string{"linux", "docker"}, []string{"v0.11.0-beta"}},
		{"v0.12.0-alpha", []string{"windows"}, []string{"v0.12.0-beta"}}, // a pre-release of the fixed version
		{"v0.12.0", []string{"windows"}, nil},
		{"v0.13.0-beta", []string{"windows"}, nil},
		{"v0.20.0", []string{"windows"}, nil}, // newer than the newest release
		{"dev", []string{"windows"}, nil},
	} {
		var got []string
		for _, s := range f.FixesSince(c.running, c.platforms) {
			got = append(got, s.Version)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s on %v: got %v, want %v", c.running, c.platforms, got, c.want)
		}
	}
	if (*ReleaseFile)(nil).FixesSince("v0.1.0", nil) != nil {
		t.Error("no file has fixes")
	}
}

// LoadFixes: a release with a good release.json says what it fixes; one
// whose file is missing, damaged, wrongly signed or another release's is an
// ordinary update that couldn't be checked.
func TestLoadFixes(t *testing.T) {
	atVersion(t, "v9.9.8")
	good := releaseJSON(t, "v9.9.9", SecurityFix{Version: "v9.9.9", Text: "The page showed too much."})
	served := func(b []byte) map[string][]byte { return map[string][]byte{ReleaseFileName: b} }

	info := fakeRelease(t, served(good), served(good))
	LoadFixes(info)
	if info.FixesUnknown != nil || len(info.Fixes) != 1 || info.SecurityText() != "The page showed too much." {
		t.Fatalf("good: %v, %+v", info.FixesUnknown, info.Fixes)
	}
	if s := info.SecurityAlert(); !strings.HasPrefix(s, "DropTrace v9.9.9 is available (running v9.9.8) and fixes a security issue: The page showed too much.") || !strings.HasSuffix(s, "/releases/tag/v9.9.9") {
		t.Errorf("alert: %q", s)
	}
	// It's kept: the next check downloads nothing.
	again := &ReleaseInfo{Version: "v9.9.9"}
	if LoadFixes(again); again.FixesUnknown != nil || len(again.Fixes) != 1 {
		t.Errorf("second check: %v, %+v", again.FixesUnknown, again.Fixes)
	}

	changed := []byte(strings.Replace(string(good), "too much", "too little", 1))
	other := releaseJSON(t, "v9.9.7", SecurityFix{Version: "v9.9.7", Text: "x"})
	later := []byte(strings.Replace(string(good), `"format":1`, `"format":2`, 1))
	for name, make := range map[string]func() *ReleaseInfo{
		"missing":           func() *ReleaseInfo { return fakeRelease(t, nil, nil) },
		"damaged":           func() *ReleaseInfo { return fakeRelease(t, served(changed), served(good)) },
		"not in SHA256SUMS": func() *ReleaseInfo { return fakeRelease(t, served(good), nil) },
		"another release's": func() *ReleaseInfo { return fakeRelease(t, served(other), served(other)) },
		"not JSON":          func() *ReleaseInfo { return fakeRelease(t, served([]byte("<html>")), served([]byte("<html>"))) },
		"another format":    func() *ReleaseInfo { return fakeRelease(t, served(later), served(later)) },
		"oversized": func() *ReleaseInfo {
			b := []byte(strings.Repeat(" ", maxReleaseJSON) + string(good))
			return fakeRelease(t, served(b), served(b))
		},
		"no signature": func() *ReleaseInfo { i := fakeRelease(t, served(good), served(good)); i.SumsSig = ""; return i },
		"not https": func() *ReleaseInfo {
			i := fakeRelease(t, served(good), served(good))
			i.Sums = strings.Replace(i.Sums, "https:", "http:", 1)
			return i
		},
		"signed by other key": func() *ReleaseInfo {
			i := fakeRelease(t, served(good), served(good))
			ReleaseKeyPEM = readSigTestdata(t, "other-key.pem")
			return i
		},
	} {
		known.file = nil
		info := make()
		LoadFixes(info)
		if info.FixesUnknown == nil || info.Fixes != nil || info.File != nil {
			t.Errorf("%s: %v, %+v", name, info.FixesUnknown, info.Fixes)
		}
		if s := AvailableText(info); strings.Contains(s, "no security") || !strings.Contains(s, "couldn't be checked") {
			t.Errorf("%s: %q", name, s)
		}
	}

	// Not newer: nothing to ask for.
	atVersion(t, "v9.9.9")
	info = fakeRelease(t, nil, nil)
	if LoadFixes(info); info.FixesUnknown != nil || info.Fixes != nil {
		t.Errorf("not newer: %+v", info)
	}
}

// Fields a later release adds are ignored, and text can't break a line.
func TestParseReleaseFile(t *testing.T) {
	f, err := ParseReleaseFile([]byte(`{"format":1,"version":"v1.2.3","later":{"a":[1]},"security":[{"version":"v1.2.3","score":9,"text":"one\ntwo\u001b[31m  three"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Security[0].Text; got != "one two [31m three" {
		t.Errorf("text %q", got)
	}
	for _, bad := range []string{
		``, `null`, `[]`, `{}`,
		`{"format":1}`,
		`{"format":1,"version":"latest"}`,
		`{"format":1,"version":"v1.2.3","security":[{"text":"no version"}]}`,
		`{"format":1,"version":"v1.2.3","security":"yes"}`,
		`{"format":1,"version":"v1.2.3\nv9"}`,
	} {
		if _, err := ParseReleaseFile([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestSecurityTextManyFixes(t *testing.T) {
	r := &ReleaseInfo{Version: "v0.5.0", Fixes: []SecurityFix{{Version: "v0.5.0", Text: "a."}, {Version: "v0.4.0", Text: "b."}, {Version: "v0.3.0"}, {Version: "v0.2.0", Text: "d"}, {Version: "v0.1.0", Text: "e"}}}
	if got, want := r.SecurityText(), "a; v0.4.0: b; v0.3.0: see its release notes; and 2 more."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// One alert for each release that fixes something: not again for the same
// one, nor for a later release without a fix of its own.
func TestNeedsAlert(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	fix := func(v string, fixes ...string) *ReleaseInfo {
		r := &ReleaseInfo{Version: v}
		for _, f := range fixes {
			r.Fixes = append(r.Fixes, SecurityFix{Version: f})
		}
		return r
	}
	var s AlertState
	for i, c := range []struct {
		r    *ReleaseInfo
		want bool
	}{
		{nil, false}, {fix("v0.2.0"), false},
		{fix("v0.3.0", "v0.3.0"), true}, {fix("v0.3.0", "v0.3.0"), false},
		{fix("v0.4.0", "v0.3.0"), false},
		{fix("v0.5.0", "v0.5.0", "v0.3.0"), true}, {fix("v0.5.0", "v0.5.0", "v0.3.0"), false},
	} {
		if got := s.NeedsAlert(c.r, now); got != c.want {
			t.Errorf("step %d: got %v, want %v", i, got, c.want)
		}
	}
}

// release.json comes from outside, and is read before anything else about it
// is known: whatever it holds, reading it doesn't fail, and what's kept fits
// a log line.
func FuzzParseReleaseFile(f *testing.F) {
	f.Add([]byte(`{"format":1,"version":"v1.2.3","date":"2027-01-01","security":[{"version":"v1.2.3","platforms":["linux"],"text":"x"}],"formats":{"config":{"writes":1,"reads_from":1}}}`))
	f.Add([]byte(`{"format":1,"version":"v1.2.3-beta","security":[{"version":"v1.0.0","text":"a\nb"}]}`))
	f.Add([]byte(`{"format":9}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := ParseReleaseFile(b)
		if err != nil {
			return
		}
		info := &ReleaseInfo{Version: r.Version, Fixes: r.FixesSince("v0.0.1", ReleasePlatforms)}
		if s := info.SecurityText(); strings.ContainsAny(s, "\n\r\x1b\x00") || len([]rune(s)) > 2000 {
			t.Fatalf("text %q", s)
		}
	})
}
