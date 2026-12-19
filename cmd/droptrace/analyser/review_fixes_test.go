// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func TestRedactURLHidesSecrets(t *testing.T) {
	for in, want := range map[string]string{
		"https://discord.com/api/webhooks/123/abc":        "https://discord.com/…",
		"https://user:pass@ntfy.example.org/topic":        "https://ntfy.example.org/…",
		"https://gotify.example.org/message?token=SECRET": "https://gotify.example.org/…",
		"https://ntfy.sh": "https://ntfy.sh/…",
		"not a url":       "(set)",
	} {
		if got := config.RedactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", in, got, want)
		}
	}
	u := "https://user:pass@ntfy.example.org/secret-topic"
	err := &url.Error{Op: "Post", URL: "https://user:***@ntfy.example.org/secret-topic", Err: errors.New("connection refused")}
	if got := AlertErrText(err, config.AlertChannel{URL: u}); strings.Contains(got, "secret-topic") || strings.Contains(got, "pass") {
		t.Errorf("AlertErrText leaks the URL: %q", got)
	}
}

func TestEngineForgetsIdleHops(t *testing.T) {
	cfg, _ := config.BuildConfig(map[string]string{"EVENT_HOP_LOSS": "low | any hop | 1 lost"}, false)
	e := NewRulesEngine(cfg, RulesOut{Line: func(time.Time, string) {}, Shown: func(time.Time, config.Rule, Subject, string, logstore.IncStep) {}})
	t0 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	old := Subject{Key: "h2:100.64.0.1", Name: "hop 2", Kind: "hop", TTL: 2}
	e.Ping(t0, old, e.ProbeSample(old.Key, true, 5), false, false)
	if len(e.st) == 0 || len(e.prevRTT) == 0 {
		t.Fatal("no state was kept for the hop")
	}
	now := Subject{Key: "h2:100.64.0.9", Name: "hop 2", Kind: "hop", TTL: 2}
	t1 := t0.Add(25 * time.Hour)
	e.Ping(t1, now, e.ProbeSample(now.Key, true, 5), false, false)
	e.Tick(t1, false)
	for k, st := range e.st {
		if st.subj.Key == old.Key {
			t.Errorf("state %s kept for a hop not seen for 25 hours", k)
		}
	}
	if _, ok := e.prevRTT[old.Key]; ok {
		t.Error("the old hop's last RTT was kept")
	}
	if _, ok := e.prevRTT[now.Key]; !ok {
		t.Error("the current hop's last RTT was dropped")
	}
}

func TestCSVCellsCantBeFormulas(t *testing.T) {
	for in, want := range map[string]string{
		"=HYPERLINK(\"x\")": "'=HYPERLINK(\"x\")",
		"+cmd":              "'+cmd",
		"@SUM(A1)":          "'@SUM(A1)",
		"-1.5":              "-1.5",
		"Dropout":           "Dropout",
		"":                  "",
		"  =1+1":            "'  =1+1",
		"\n=1":              "'\n=1",
		"a b":               "a b",
	} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}
