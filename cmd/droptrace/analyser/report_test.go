package analyser

import (
	"bytes"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

func TestPDFIsValid(t *testing.T) {
	t.Setenv("DT_LOG_DIR", t.TempDir())
	cfg, _, _ := config.LoadConfig("")
	store, _ := logstore.NewStore(cfg.LogDir)
	now := time.Now()
	store.Data(now, logstore.Rec{K: "m", U: now.Unix() / 60 * 60, I: &logstore.Stat{Sent: 60, Recv: 59, Avg: 12}})
	store.Data(now, logstore.Rec{K: "e", U: now.Unix(), Type: "dropout", ID: "x", Start: now.Unix() - 30, End: now.Unix(), Dur: 30,
		Layer: "line", Verdict: "Test (with brackets) and a \\ backslash → arrow", Hops: []netprobe.Hop{{TTL: 1, IP: "192.168.1.1"}, {TTL: 2}}})
	store.Close()
	rep := BuildReport(cfg, store, now.Add(-time.Hour), now.Add(time.Minute), nil)
	if rep.Totals.Dropouts != 1 {
		t.Fatalf("dropouts = %d", rep.Totals.Dropouts)
	}
	b := RenderPDF(rep)
	if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("not a PDF")
	}
	for _, want := range []string{`Test \(with brackets\)`, `a \\ backslash`, `->`} { // the verdict wraps in its column
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("text wasn't escaped properly: no %s", want)
		}
	}
	var zb bytes.Buffer
	if err := WriteZip(&zb, cfg, store, rep); err != nil || zb.Len() < 100 {
		t.Errorf("zip failed: %v", err)
	}
	// A dropout with no incident record (older data) still shows as one.
	var cb bytes.Buffer
	if err := WriteCSV(&cb, "incidents", rep, store); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(cb.Bytes(), []byte("high,Dropout")) || !bytes.Contains(cb.Bytes(), []byte("Router to ISP")) {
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
