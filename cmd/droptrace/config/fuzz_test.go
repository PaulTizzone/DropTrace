package config

import (
	"strings"
	"testing"
)

// Fuzz tests for everything that reads text a person or another program
// wrote: the config files, settings typed into the Settings page or `set`,
// event rules and the web password's hash. `go test` runs the seeds below;
// `go test -run '^$' -fuzz '^FuzzName$' ./cmd/droptrace/config` searches for more
// (the scheduled workflow does, weekly).

// Reading any config file never panics, and its format number survives
// being set.
func FuzzConfigText(f *testing.F) {
	f.Add([]byte(DefaultConfigText("droptrace.conf", nil)))
	f.Add([]byte(DefaultConfigText("events.conf", nil)))
	f.Add([]byte("\xef\xbb\xbfTARGETS=\"1.1.1.1 Cloudflare\"\r\n# comment\r\nCONFIG_VERSION=\"1\""))
	f.Add([]byte("\xff\xfeT\x00A\x00R\x00G\x00E\x00T\x00S\x00=\x001\x00"))
	f.Add([]byte("export KEEP_DAYS='30' # a month\nWEB_PORT=\"\nCONFIG_VERSION=x"))
	f.Fuzz(func(t *testing.T, b []byte) {
		text := decodeText(b)
		ParseConfigText(text)
		FileFormat(text)
		out := WithFormat(text, ConfigVersion)
		if got := FileFormat(out); got != ConfigVersion {
			t.Fatalf("after withFormat the format is %d, want %d", got, ConfigVersion)
		}
	})
}

// Changing a setting in any file, then reading the file back, gives the value
// that was saved: the careful writer never loses or mangles it.
func FuzzUpdateConfigText(f *testing.F) {
	f.Add(DefaultConfigText("droptrace.conf", nil), "8.8.8.8 Google, 1.1.1.1 Cloudflare")
	f.Add("TARGETS=\"a\"\nTARGETS=\"b\"\n", "c")
	f.Add("  export targets='x' # note\r\n", "y \"z\"\nw")
	f.Add("", "")
	f.Fuzz(func(t *testing.T, text, v string) {
		if strings.Contains(v, dropKey) {
			return
		}
		out := updateConfigText(text, map[string]string{"TARGETS": v})
		vals, _ := ParseConfigText(out)
		if got, want := vals["TARGETS"], cleanValue(v); got != want {
			t.Fatalf("saved %q, read back %q (want %q)\nfile:\n%s", v, got, want, out)
		}
	})
}

// Event rules and other setting values never panic, whatever is typed.
func FuzzSettingValues(f *testing.F) {
	for _, s := range []string{
		"medium | any target | 4 lost in a row",
		"high | internet | loss over 10% for 5m | cooldown=5m",
		"low | target 1.1.1.1 | 3 replies over LATENCY_HIGH within 60s",
		"8.8.8.8 Google, 1.1.1.1, [2606:4700:4700::1111] Cloudflare",
		"10%", "500M", "2G", "1h30m", "| | |", "off",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		parseRule("EVENT_FUZZ", s)
		parseRules(map[string]string{"EVENT_FUZZ": s, "EVENT_DROPOUT": s})
		ParseTargets(s, false)
		ParseTargets(s, true)
		parseSizeOrPct(s)
		parseRuleDur(s)
		parseFinite(s)
	})
}

// A password hash pasted into secrets.conf never panics when read, and one
// that's accepted keeps its limits.
func FuzzPasswordHash(f *testing.F) {
	f.Add("pbkdf2-sha256$600000$c2FsdHNhbHRzYWx0c2FsdA$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U")
	f.Add("pbkdf2-sha256$-1$$")
	f.Add("pbkdf2-sha256$99999999999999999999$x$y")
	f.Add("$$$")
	f.Fuzz(func(t *testing.T, s string) {
		h, err := ParsePasswordHash(s)
		if err == nil && h == nil {
			t.Fatal("no error and no hash")
		}
	})
}
