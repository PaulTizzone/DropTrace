// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// SendTestAlert sends one test alert; the Settings page uses it too.
func SendTestAlert(url, format string) error {
	n := &Notifier{url: url, format: format}
	n.host, _ = os.Hostname()
	if n.format == "" || n.format == "auto" {
		n.format = DetectWebhookFormat(n.url)
	}
	return n.SendTest()
}

// Alerts come from the rules engine: every event that's shown (not a repeat
// inside its rule's cooldown), and the end of one that was, becomes a Note.
// Webhooks send the notes at WEBHOOK_SEVERITY or worse; the desktop apps
// show the ones at NOTIFY_SEVERITY or worse (they read them from the status).
// A rule's alert=always or alert=never overrides both.
//
// Webhooks are outgoing requests, so they work behind CGNAT. During a
// dropout one can't be delivered, so alerts wait in a queue and are retried;
// when an event ends before its alert went out, the two become one "over"
// alert.

// Note is one alert-worthy event, or its end.
type Note struct {
	Seq    int64  `json:"seq"`
	T      int64  `json:"t"`
	Key    string `json:"key"` // the same for an event and its end
	Rule   string `json:"rule"`
	Sev    string `json:"sev"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	End    bool   `json:"end,omitempty"`
	Alert  string `json:"alert,omitempty"` // the rule's alert= option
	Side   bool   `json:"side,omitempty"`  // a side effect of a dropout: shown, never alerted
}

// Alerts says whether this note alerts at a minimum severity.
func (n Note) Alerts(min config.Severity) bool {
	switch {
	case n.Side || n.Alert == "never":
		return false
	case n.Alert == "always":
		return true
	}
	s, err := config.ParseSeverity(n.Sev)
	return err == nil && min != config.SevOff && s >= min
}

// Heading is the note's title for a notification or webhook.
func (n Note) Heading() string {
	if n.End {
		return "✅ " + n.Title + " over"
	}
	icon := map[string]string{"critical": "🔴", "high": "🟠", "medium": "🟡"}[n.Sev]
	if icon == "" {
		icon = "ℹ️"
	}
	return icon + " " + n.Title
}

func (n Note) Body() string {
	when := time.Unix(n.T, 0).Format("2006-01-02 15:04:05")
	if n.Detail == "" {
		return when + " (" + n.Sev + ")."
	}
	return when + " (" + n.Sev + "). " + human.CapFirst(strings.TrimSuffix(n.Detail, ".")) + "."
}

type alert struct {
	note    Note
	title   string
	body    string
	urgent  bool
	created time.Time
	tries   int
	next    time.Time
}

type Notifier struct {
	url, format string
	min         config.Severity
	host        string
	mu          sync.Mutex
	queue       []*alert
	wake        chan struct{}
	done        chan struct{} // closed by Close: the worker stops
	sent        int
	failed      int
	lastErr     string
	lastOK      time.Time
	logLine     func(t time.Time, text string) // the events log: each alert sent or failed
}

func NewNotifier(cfg *config.Config) *Notifier {
	n := &Notifier{url: cfg.WebhookURL, format: cfg.WebhookFormat, min: cfg.WebhookSeverity, wake: make(chan struct{}, 1), done: make(chan struct{})}
	n.host, _ = os.Hostname()
	if n.format == "auto" {
		n.format = DetectWebhookFormat(n.url)
	}
	if n.url != "" {
		go n.worker()
	}
	return n
}

// WebhookFormatOf is the format alerts go in: WEBHOOK_FORMAT, or worked out
// from the URL when it's "auto".
func WebhookFormatOf(cfg *config.Config) string {
	if cfg.WebhookFormat == "" || cfg.WebhookFormat == "auto" {
		return DetectWebhookFormat(cfg.WebhookURL)
	}
	return cfg.WebhookFormat
}

func DetectWebhookFormat(u string) string {
	l := strings.ToLower(u)
	switch {
	case strings.Contains(l, "discord.com/api/webhooks"), strings.Contains(l, "discordapp.com/api/webhooks"):
		return "discord"
	case strings.Contains(l, "hooks.slack.com"):
		return "slack"
	case strings.Contains(l, "ntfy"):
		return "ntfy"
	case strings.Contains(l, "/message?token=") || strings.Contains(l, "gotify"):
		return "gotify"
	}
	return "json"
}

func (n *Notifier) Enabled() bool { return n != nil && n.url != "" }

// LogTo writes a line to the events log (fn) for each alert sent or failed.
// The webhook's address is never in it.
func (n *Notifier) LogTo(fn func(t time.Time, text string)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.logLine = fn
}

// logged writes the outcome of sending an alert (n.mu held).
func (n *Notifier) logged(a *alert, err error, retry time.Time) {
	if n.logLine == nil {
		return
	}
	now := time.Now()
	switch {
	case err == nil:
		n.logLine(now, fmt.Sprintf("ALERT sent: %s (%s)", asciiOnly(a.title), strings.ReplaceAll(a.body, "\n", " ")))
	case retry.IsZero():
		n.logLine(now, fmt.Sprintf("ALERT failed: %s: %s; given up after trying for 24 hours", asciiOnly(a.title), webhookErrText(err, n.url)))
	default:
		n.logLine(now, fmt.Sprintf("ALERT failed: %s: %s; trying again at %s", asciiOnly(a.title), webhookErrText(err, n.url), retry.Format("15:04:05")))
	}
}

// Alert queues a webhook for a note, if it alerts at WEBHOOK_SEVERITY.
func (n *Notifier) Alert(note Note) {
	if !n.Enabled() || !note.Alerts(n.min) {
		return
	}
	a := &alert{note: note, title: note.Heading(), body: note.Body(), created: time.Now(), next: time.Now(),
		urgent: !note.End && (note.Sev == "critical" || note.Rule == "EVENT_DROPOUT")}
	n.mu.Lock()
	if note.End {
		// The event and its end become one "over" alert if the first hasn't gone out.
		q := n.queue[:0]
		for _, x := range n.queue {
			if x.note.Key != note.Key || x.note.End {
				q = append(q, x)
			}
		}
		n.queue = q
	}
	n.queue = append(n.queue, a)
	if len(n.queue) > 200 {
		n.queue = n.queue[len(n.queue)-200:]
	}
	n.mu.Unlock()
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

// Close stops the sending goroutine (when the monitor stops or restarts in
// the app). Alerts still queued are dropped; they're in the logs anyway.
func (n *Notifier) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.done != nil {
		select {
		case <-n.done:
		default:
			close(n.done)
		}
	}
}

func (n *Notifier) worker() {
	for {
		select {
		case <-n.done:
			return
		default:
		}
		n.mu.Lock()
		var a *alert
		wait := time.Minute
		now := time.Now()
		for _, x := range n.queue {
			if !x.next.After(now) {
				a = x
				break
			}
			if d := x.next.Sub(now); d < wait {
				wait = d
			}
		}
		n.mu.Unlock()
		if a == nil {
			select {
			case <-n.wake:
			case <-n.done:
				return
			case <-time.After(wait):
			}
			continue
		}
		err := n.send(a)
		n.mu.Lock()
		if err == nil || time.Since(a.created) > 24*time.Hour {
			for i, x := range n.queue {
				if x == a {
					n.queue = append(n.queue[:i], n.queue[i+1:]...)
					break
				}
			}
			if err == nil {
				n.sent++
				n.lastOK = time.Now()
				n.lastErr = "" // working again
			} else {
				n.failed++
			}
			n.logged(a, err, time.Time{})
		} else {
			a.tries++
			backoff := []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}
			a.next = time.Now().Add(backoff[human.MinInt(a.tries-1, len(backoff)-1)])
			// The status file is readable by everyone: keep the URL out.
			n.lastErr = webhookErrText(err, n.url)
			n.logged(a, err, a.next)
		}
		n.mu.Unlock()
	}
}

func (n *Notifier) send(a *alert) error {
	var body []byte
	ctype := "application/json"
	headers := map[string]string{}
	host := n.host
	switch n.format {
	case "discord":
		text := "**" + a.title + "** · " + host + "\n" + a.body
		if r := []rune(text); len(r) > 1900 { // Discord's limit is 2000 characters
			text = string(r[:1900]) + "…"
		}
		body, _ = json.Marshal(map[string]string{"content": text, "username": "droptrace"})
	case "slack":
		body, _ = json.Marshal(map[string]string{"text": "*" + a.title + "* · " + host + "\n" + a.body})
	case "ntfy":
		ctype = "text/plain; charset=utf-8"
		body = []byte(a.body)
		headers["Title"] = asciiOnly(a.title) + " (" + host + ")"
		if a.urgent {
			headers["Priority"] = "high"
		}
		headers["Tags"] = "globe_with_meridians"
	case "gotify":
		prio := 5
		if a.urgent {
			prio = 8
		}
		body, _ = json.Marshal(map[string]any{"title": a.title + " (" + host + ")", "message": a.body, "priority": prio})
	default:
		nt := a.note
		body, _ = json.Marshal(map[string]any{
			"source": "droptrace", "host": host, "rule": nt.Rule, "severity": nt.Sev, "end": nt.End,
			"title": a.title, "message": a.body, "time": nt.T, "detail": nt.Detail,
		})
	}
	req, err := http.NewRequest("POST", n.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", about.Name+"/"+about.Version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: netprobe.NoDowngrade}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the webhook answered HTTP %d", resp.StatusCode)
	}
	return nil
}

// webhookErrText is a send error without the webhook's URL in it. Go's own
// errors quote the URL (with any password starred out, so it no longer
// matches the setting), and the path or query is often the secret itself.
func webhookErrText(err error, u string) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return strings.ReplaceAll(err.Error(), u, config.RedactURL(u))
}

// HTTP headers can't safely carry emoji.
func asciiOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 128 {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

type NotifyStatus struct {
	Enabled bool   `json:"enabled"`
	Format  string `json:"format,omitempty"`
	Queued  int    `json:"queued"`
	Sent    int    `json:"sent"`
	Failed  int    `json:"failed"`
	LastErr string `json:"last_error,omitempty"`
}

func (n *Notifier) Status() NotifyStatus {
	if !n.Enabled() {
		return NotifyStatus{}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return NotifyStatus{Enabled: true, Format: n.format, Queued: len(n.queue), Sent: n.sent, Failed: n.failed, LastErr: n.lastErr}
}

// SendTest sends one message straight away (for the test-webhook command).
func (n *Notifier) SendTest() error {
	return n.send(&alert{title: "✅ DropTrace test", body: "Webhook alerts are working.", note: Note{Rule: "test", Sev: "info", T: time.Now().Unix()}, created: time.Now()})
}
