// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

func TestPDFIsValid(t *testing.T) {
	t.Setenv("DT_LOG_DIR", t.TempDir())
	cfg, _, _ := config.LoadConfig("")
	cfg.Service.ISP = "Test (with brackets) and a \\ backslash → arrow"
	now := time.Now()
	writeDropout(t, cfg, now)
	store := &logstore.Store{Dir: cfg.LogDir}
	rep := BuildReport(cfg, store, now.Add(-time.Hour), now.Add(time.Minute), nil)
	if rep.Totals.Dropouts != 1 {
		t.Fatalf("dropouts = %d", rep.Totals.Dropouts)
	}
	b := RenderPDF(rep)
	if !bytes.HasPrefix(b, []byte("%PDF-1.7")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("not a PDF")
	}
	for _, want := range []string{`Test \(with brackets\)`, `a \\ backslash`, `->`} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("text wasn't escaped properly: no %s", want)
		}
	}
	var zb bytes.Buffer
	if err := WriteZip(&zb, cfg, store, rep); err != nil || zb.Len() < 100 {
		t.Errorf("zip failed: %v", err)
	}
	var cb bytes.Buffer
	if err := WriteCSV(&cb, "incidents", rep, cfg, store); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(cb.Bytes(), []byte("Router to ISP")) {
		t.Errorf("incidents.csv:\n%s", cb.String())
	}
}

func TestWebhookFormatDetection(t *testing.T) {
	cases := map[string]string{
		"https://discord.com/api/webhooks/1/abc":        "discord",
		"https://hooks.slack.com/services/x":            "slack",
		"https://ntfy.sh/my-topic":                      "ntfy",
		"http://gotify.lan/message?token=abc":           "gotify",
		"http://homeassistant.local:8123/api/webhook/x": "json",
	}
	for u, want := range cases {
		if got := DetectWebhookFormat(u); got != want {
			t.Errorf("%s: got %s want %s", u, got, want)
		}
	}
}

// Webhooks follow WEBHOOK_SEVERITY and alert=, skip side effects, and an
// event whose end is queued before it went out becomes one "over" alert.
func TestWebhookAlerts(t *testing.T) {
	n := &Notifier{url: "http://127.0.0.1:1/never", format: "json", min: config.SevHigh, wake: make(chan struct{}, 1)}
	n.Alert(Note{Key: "d1", Rule: "EVENT_DROPOUT", Sev: "high", Title: "Dropout"})
	n.Alert(Note{Key: "d1", Rule: "EVENT_DROPOUT", Sev: "high", Title: "Dropout", End: true, Detail: "down for 30s"})
	n.Alert(Note{Key: "x", Sev: "medium", Title: "Consecutive loss"})        // below WEBHOOK_SEVERITY
	n.Alert(Note{Key: "y", Sev: "low", Title: "Mine", Alert: "always"})      // forced on
	n.Alert(Note{Key: "z", Sev: "critical", Title: "Quiet", Alert: "never"}) // forced off
	n.Alert(Note{Key: "w", Sev: "high", Title: "DNS outage", Side: true})    // during a dropout
	if len(n.queue) != 2 || !n.queue[0].note.End || n.queue[0].title != "✅ Dropout over" || n.queue[1].note.Title != "Mine" {
		for _, a := range n.queue {
			t.Logf("%+v", a.note)
		}
		t.Error("wrong queue")
	}
}

// Incidents a DropTrace speed test set off are noted, and not counted when
// the test alone made them (#75).
func TestMarkSpeedTests(t *testing.T) {
	sp := &logstore.SpeedResult{At: 1000, Secs: 25, Mode: "quick"}
	ev := []logstore.Rec{
		{Type: "speedtest", Start: 1000, Speed: sp},
		{Type: "incident", ID: "a", Start: 1005, End: 1032, Steps: []logstore.IncStep{{T: 1005}, {T: 1012}, {T: 1032, End: true}}},
		{Type: "incident", ID: "b", Start: 1010, End: 1400, Steps: []logstore.IncStep{{T: 1010}, {T: 1300}}},
		{Type: "incident", ID: "c", Start: 1020, End: 1050, Steps: []logstore.IncStep{{T: 1020}}},
		{Type: "dropout", Start: 1040, End: 1045},
		{Type: "incident", ID: "d", Start: 2000, End: 2100, Steps: []logstore.IncStep{{T: 2000}}},
	}
	markSpeedTests(ev)
	want := map[string][2]bool{"a": {true, true}, "b": {true, false}, "c": {true, false}, "d": {false, false}}
	for _, e := range ev {
		if w, ok := want[e.ID]; ok && [2]bool{e.During != "", e.NotCounted} != w {
			t.Errorf("incident %s: during %q, not counted %v; want %v", e.ID, e.During, e.NotCounted, w)
		}
	}
	if d := DuringText(ev[1]); !strings.Contains(d, "a DropTrace speed test") || !strings.Contains(d, "not counted") {
		t.Errorf("note: %s", d)
	}
}
