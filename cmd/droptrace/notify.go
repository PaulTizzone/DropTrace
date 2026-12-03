package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Alerts go out as webhooks. They're outgoing requests, so they work behind
// CGNAT. During a dropout an internet webhook can't be delivered, so alerts
// wait in a queue and are retried; when a dropout ends before its "started"
// alert went out, that alert is replaced by the single "dropout over" one.

var webhookEventKinds = []string{"dropout", "degraded", "target", "ipv6", "dns", "tcp", "public_ip", "route", "monitor", "cleanup", "adapter"}

func eventKind(typ string) string {
	switch strings.TrimSuffix(typ, "_start") {
	case "dropout":
		return "dropout"
	case "ipv6":
		return "ipv6"
	case "degraded":
		return "degraded"
	case "target", "gateway":
		return "target"
	case "dns", "dns_system":
		return "dns"
	case "tcp":
		return "tcp"
	case "public_ip":
		return "public_ip"
	case "route":
		return "route"
	case "monitor", "clock", "cgnat", "sleep":
		return "monitor"
	case "adapter", "wifi":
		return "adapter"
	case "cleanup":
		return "cleanup"
	}
	return ""
}

type alert struct {
	key     string
	title   string
	body    string
	urgent  bool
	ev      Rec
	created time.Time
	tries   int
	next    time.Time
}

type Notifier struct {
	url, format string
	kinds       map[string]bool
	host        string
	mu          sync.Mutex
	queue       []*alert
	wake        chan struct{}
	sent        int
	failed      int
	lastErr     string
	lastOK      time.Time
}

func NewNotifier(cfg *Config) *Notifier {
	n := &Notifier{url: cfg.WebhookURL, format: cfg.WebhookFormat, kinds: cfg.WebhookEvents, wake: make(chan struct{}, 1)}
	n.host, _ = os.Hostname()
	if n.format == "auto" {
		n.format = detectWebhookFormat(n.url)
	}
	if n.url != "" {
		go n.worker()
	}
	return n
}

func detectWebhookFormat(u string) string {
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

// Event is called for every event the monitor writes.
func (n *Notifier) Event(r Rec) {
	if !n.Enabled() || r.Reason == "during-dropout" {
		return
	}
	kind := eventKind(r.Type)
	if kind == "" || !n.kinds[kind] {
		return
	}
	starting := strings.HasSuffix(r.Type, "_start")
	title := r.Title
	var body strings.Builder
	when := func(u int64) string { return time.Unix(u, 0).Format("2006-01-02 15:04:05") }
	switch {
	case starting:
		title = "⚠️ " + title + " started"
		fmt.Fprintf(&body, "Started %s.", when(r.Start))
		if r.Detail != "" {
			fmt.Fprintf(&body, " %s.", capFirst(r.Detail))
		}
	case r.End != 0:
		title = "✅ " + title + " over"
		fmt.Fprintf(&body, "%s to %s (%s).", when(r.Start), time.Unix(r.End, 0).Format("15:04:05"), fmtDur(time.Duration(r.Dur*float64(time.Second))))
		if r.Layer != "" {
			if name, ok := layerNames[r.Layer]; ok {
				fmt.Fprintf(&body, "\nWhere: %s.", name)
			}
		}
		if r.Verdict != "" {
			fmt.Fprintf(&body, "\n%s", r.Verdict)
		} else if r.Detail != "" {
			fmt.Fprintf(&body, "\n%s.", capFirst(r.Detail))
		}
	default:
		title = "ℹ️ " + title
		fmt.Fprintf(&body, "%s.", when(r.U))
		if r.Detail != "" {
			fmt.Fprintf(&body, " %s.", capFirst(strings.TrimSuffix(r.Detail, ".")))
		}
		if r.Verdict != "" {
			fmt.Fprintf(&body, "\n%s", r.Verdict)
		}
	}
	a := &alert{key: r.ID, title: title, body: body.String(), urgent: starting && kind == "dropout", ev: r, created: time.Now(), next: time.Now()}
	n.mu.Lock()
	if !starting && r.ID != "" {
		// Drop the matching "started" alert if it hasn't gone out yet.
		q := n.queue[:0]
		for _, x := range n.queue {
			if !(x.key == r.ID && strings.HasSuffix(x.ev.Type, "_start")) {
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

func (n *Notifier) worker() {
	for {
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
			} else {
				n.failed++
			}
		} else {
			a.tries++
			backoff := []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}
			a.next = time.Now().Add(backoff[minInt(a.tries-1, len(backoff)-1)])
			n.lastErr = err.Error()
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
		if len(text) > 1900 {
			text = text[:1900] + "…"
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
		ev := a.ev
		body, _ = json.Marshal(map[string]any{
			"source": "droptrace", "host": host, "event": ev.Type,
			"title": a.title, "message": a.body, "start": ev.Start, "end": ev.End,
			"duration_seconds": ev.Dur, "layer": ev.Layer, "verdict": ev.Verdict, "detail": ev.Detail,
		})
	}
	req, err := http.NewRequest("POST", n.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", progName+"/"+version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 15 * time.Second}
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

type notifyStatus struct {
	Enabled bool   `json:"enabled"`
	Format  string `json:"format,omitempty"`
	Queued  int    `json:"queued"`
	Sent    int    `json:"sent"`
	Failed  int    `json:"failed"`
	LastErr string `json:"last_error,omitempty"`
}

func (n *Notifier) Status() notifyStatus {
	if !n.Enabled() {
		return notifyStatus{}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return notifyStatus{Enabled: true, Format: n.format, Queued: len(n.queue), Sent: n.sent, Failed: n.failed, LastErr: n.lastErr}
}

// SendTest sends one message straight away (for the test-webhook command).
func (n *Notifier) SendTest() error {
	return n.send(&alert{title: "✅ droptrace test", body: "Webhook alerts are working.", ev: Rec{Type: "test"}, created: time.Now()})
}
