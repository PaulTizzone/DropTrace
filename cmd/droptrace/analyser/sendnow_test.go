// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"errors"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The updater's own alert follows the rule's severity and each channel's,
// goes to digest channels too, and never shows a channel's address.
func TestSendNow(t *testing.T) {
	vals := map[string]string{
		"ALERT_1_TYPE": "discord", "ALERT_1_URL": "https://discord.com/api/webhooks/1/s3cret", "ALERT_1_SEVERITY": "high",
		"ALERT_2_TYPE": "json", "ALERT_2_URL": "https://example.com/hook", "ALERT_2_SEVERITY": "medium", "ALERT_2_SEND": "daily 08:00",
		"ALERT_3_TYPE": "json", "ALERT_3_URL": "https://example.com/critical", "ALERT_3_SEVERITY": "critical",
	}
	run := func(extra map[string]string, fail bool) (sent []string, said string) {
		v := map[string]string{}
		for k, x := range vals {
			v[k] = x
		}
		for k, x := range extra {
			v[k] = x
		}
		cfg, err := config.BuildConfig(v, false)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		sendNow(cfg, config.CondUpdateFailed, "The update failed", func(s string) { lines = append(lines, s) },
			func(a config.AlertChannel, _ string, al *alert) error {
				sent = append(sent, a.Type+" "+al.note.Sev+" "+al.note.Rule)
				if fail {
					return errors.New("posting to " + a.URL)
				}
				return nil
			}, 0)
		return sent, strings.Join(lines, "\n")
	}
	sent, said := run(nil, false)
	if strings.Join(sent, ",") != "discord high EVENT_UPDATE_FAILED,json high EVENT_UPDATE_FAILED" {
		t.Errorf("sent %v (%s)", sent, said)
	}
	if sent, said = run(nil, true); len(sent) != 6 || strings.Contains(said, "s3cret") {
		t.Errorf("failing: %d tries, said %q", len(sent), said)
	}
	if sent, _ = run(map[string]string{"EVENT_UPDATE_FAILED": "off | system | update failed"}, false); len(sent) != 0 {
		t.Errorf("the rule is off, and it sent %v", sent)
	}
	if sent, _ = run(map[string]string{"EVENT_UPDATE_FAILED": "high | system | update failed | alert=never"}, false); len(sent) != 0 {
		t.Errorf("alert=never, and it sent %v", sent)
	}
}
