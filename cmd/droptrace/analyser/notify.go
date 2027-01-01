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

// Alerts come from the rules engine: every event that's shown (not a repeat
// inside its rule's cooldown), and the end of one that was, becomes a Note.
// Each alert channel (ALERT_n_, #99) sends the notes at its own severity or
// worse; the desktop apps show the ones at NOTIFY_SEVERITY or worse (they
// read them from the status). A rule's alert=always or alert=never
// overrides them all.
//
// Alerts are outgoing connections, so they work behind CGNAT. During a
// dropout one can't be delivered, so alerts wait in a queue and are retried;
// when an event ends before its alert went out, the two become one "over"
// alert. Each channel has its own queue, so one that's down or failing holds
// up no other. A digest channel gathers its alerts and sends them as one
// message at its times (nothing gathered, nothing sent), except critical
// ones, which go straight away.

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

// plainTitle is the note's title without its icon: for an email's subject.
func (n Note) plainTitle() string {
	if n.End {
		return n.Title + " over"
	}
	return n.Title
}

// alert is one message waiting to go: one note, or a digest of several.
type alert struct {
	note    Note
	title   string
	subject string // an email's subject
	body    string
	logText string // what the events log says it was
	urgent  bool
	created time.Time
	tries   int
	next    time.Time
}

func noteAlert(note Note) *alert {
	return &alert{note: note, title: note.Heading(), body: note.Body(), created: time.Now(), next: time.Now(),
		subject: "[DropTrace] " + note.Sev + ": " + note.plainTitle(),
		logText: asciiOnly(note.Heading()) + " (" + note.Body() + ")",
		urgent:  !note.End && (note.Sev == "critical" || note.Rule == "EVENT_DROPOUT")}
}

// maxDigest is how many alerts a digest lists; more are counted.
const maxDigest = 100

// digestAlert is one message for the notes gathered since since.
func digestAlert(notes []Note, more int, since time.Time) *alert {
	total := len(notes) + more
	what := fmt.Sprintf("%d alert%s since %s", total, map[bool]string{true: "", false: "s"}[total == 1], since.Format("Mon 2 Jan 15:04"))
	var b strings.Builder
	for _, n := range notes {
		fmt.Fprintf(&b, "%s %s (%s)", time.Unix(n.T, 0).Format("Mon 15:04:05"), n.Heading(), n.Sev)
		if d := strings.TrimSuffix(n.Detail, "."); d != "" {
			b.WriteString(": " + human.CapFirst(d))
		}
		b.WriteString("\n")
	}
	if more > 0 {
		fmt.Fprintf(&b, "… and %d more: see the events log.\n", more)
	}
	urgent := false
	for _, n := range notes {
		urgent = urgent || n.Sev == "critical"
	}
	return &alert{title: "📋 DropTrace digest: " + what, subject: "[DropTrace] digest: " + what,
		body: strings.TrimSuffix(b.String(), "\n"), logText: "digest of " + what,
		note: Note{Rule: "digest", Sev: "info", T: time.Now().Unix()}, created: time.Now(), next: time.Now(), urgent: urgent}
}

// Notifier sends the alerts, through every channel that's on.
type Notifier struct {
	chans   []*channel
	host    string
	mu      sync.Mutex
	logLine func(t time.Time, text string) // the events log: each alert sent or failed
	hidden  bool                           // secrets.conf couldn't be read: a missing secret is unknown
}

// channel is one alert channel: its own queue, digest and sender.
type channel struct {
	cfg  config.AlertChannel
	n    *Notifier
	send func(a *alert) error

	mu      sync.Mutex
	queue   []*alert
	digest  []Note
	more    int       // notes past maxDigest, counted
	since   time.Time // the digest gathers from here
	due     time.Time // when it goes
	wake    chan struct{}
	done    chan struct{} // closed by Close: the worker stops
	sent    int
	failed  int
	lastErr string
	missing string // the secret it needs and hasn't got
}

func NewNotifier(cfg *config.Config) *Notifier {
	n := &Notifier{hidden: cfg.SecretsHidden}
	n.host, _ = os.Hostname()
	for _, a := range cfg.Alerts {
		c := n.newChannel(a, time.Now())
		n.chans = append(n.chans, c)
		if c.missing == "" {
			go c.worker()
		}
	}
	return n
}

func (n *Notifier) newChannel(a config.AlertChannel, now time.Time) *channel {
	c := &channel{cfg: a, n: n, wake: make(chan struct{}, 1), done: make(chan struct{}), missing: a.Missing(n.hidden), since: now}
	c.send = func(al *alert) error { return sendAlert(a, n.host, al) }
	if a.Send.Digest() {
		c.due = a.Send.Next(now)
	}
	return c
}

// SendTestAlert sends one test message through a channel straight away: the
// Settings page's Test and `droptrace test-alert`.
func SendTestAlert(a config.AlertChannel) error {
	if m := a.Missing(false); m != "" {
		return fmt.Errorf("%s isn't set", m)
	}
	host, _ := os.Hostname()
	return sendAlert(a, host, &alert{title: "✅ DropTrace test", subject: "[DropTrace] test",
		body:    "Alerts to " + a.Title() + " are working.",
		note:    Note{Rule: "test", Sev: "info", T: time.Now().Unix()},
		created: time.Now()})
}

// DetectWebhookFormat works out a webhook's type from its URL: the Settings
// page suggests it.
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

// Enabled says any channel is on.
func (n *Notifier) Enabled() bool { return n != nil && len(n.chans) > 0 }

// LogTo writes a line to the events log (fn) for each alert sent or failed.
// It names the channel, never its address.
func (n *Notifier) LogTo(fn func(t time.Time, text string)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.logLine = fn
}

// logged writes the outcome of sending an alert.
func (c *channel) logged(a *alert, err error, retry time.Time) {
	c.n.mu.Lock()
	fn := c.n.logLine
	c.n.mu.Unlock()
	if fn == nil {
		return
	}
	who := "(" + c.cfg.Title() + ")"
	switch {
	case err == nil:
		fn(time.Now(), fmt.Sprintf("ALERT sent %s: %s", who, a.logText))
	case retry.IsZero():
		fn(time.Now(), fmt.Sprintf("ALERT failed %s: %s: %s; given up after trying for 24 hours", who, a.logText, c.errText(err)))
	default:
		fn(time.Now(), fmt.Sprintf("ALERT failed %s: %s: %s; trying again at %s", who, a.logText, c.errText(err), retry.Format("15:04:05")))
	}
}

// Alert hands a note to every channel it alerts on.
func (n *Notifier) Alert(note Note) {
	if n == nil {
		return
	}
	for _, c := range n.chans {
		if c.missing == "" && note.Alerts(c.cfg.Min) {
			c.add(note, time.Now())
		}
	}
}

// add queues a note, or gathers it into the digest.
func (c *channel) add(note Note, now time.Time) {
	c.mu.Lock()
	if c.cfg.Send.Digest() && note.Sev != "critical" {
		if len(c.digest) < maxDigest {
			c.digest = append(c.digest, note)
		} else {
			c.more++
		}
		c.mu.Unlock()
		return
	}
	if note.End {
		// The event and its end become one "over" alert if the first hasn't gone out.
		q := c.queue[:0]
		for _, x := range c.queue {
			if x.note.Key != note.Key || x.note.End {
				q = append(q, x)
			}
		}
		c.queue = q
	}
	c.push(noteAlert(note))
	c.mu.Unlock()
	c.poke()
}

// push queues an alert (c.mu held).
func (c *channel) push(a *alert) {
	c.queue = append(c.queue, a)
	if len(c.queue) > 200 {
		c.queue = c.queue[len(c.queue)-200:]
	}
}

func (c *channel) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// takeDigest queues the digest when it's due (c.mu held), and says when the
// next one is.
func (c *channel) takeDigest(now time.Time) {
	if !c.cfg.Send.Digest() || now.Before(c.due) {
		return
	}
	if len(c.digest) > 0 || c.more > 0 {
		c.push(digestAlert(c.digest, c.more, c.since))
	}
	c.digest, c.more, c.since = nil, 0, now
	next := c.cfg.Send.Next(c.due)
	for !next.After(now) { // asleep or stopped past one: the next still to come
		next = c.cfg.Send.Next(next)
	}
	c.due = next
}

// Close stops the sending goroutines (when the monitor stops or restarts in
// the app). Alerts still queued or gathered are dropped; they're in the logs
// anyway.
func (n *Notifier) Close() {
	if n == nil {
		return
	}
	for _, c := range n.chans {
		c.mu.Lock()
		select {
		case <-c.done:
		default:
			close(c.done)
		}
		c.mu.Unlock()
	}
}

var backoff = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

func (c *channel) worker() {
	for {
		select {
		case <-c.done:
			return
		default:
		}
		c.mu.Lock()
		now := time.Now()
		c.takeDigest(now)
		var a *alert
		wait := time.Minute
		if c.cfg.Send.Digest() {
			wait = min(wait, c.due.Sub(now))
		}
		for _, x := range c.queue {
			if !x.next.After(now) {
				a = x
				break
			}
			wait = min(wait, x.next.Sub(now))
		}
		c.mu.Unlock()
		if a == nil {
			select {
			case <-c.wake:
			case <-c.done:
				return
			case <-time.After(max(wait, time.Second)):
			}
			continue
		}
		err := c.send(a)
		c.mu.Lock()
		if err == nil || time.Since(a.created) > 24*time.Hour {
			for i, x := range c.queue {
				if x == a {
					c.queue = append(c.queue[:i], c.queue[i+1:]...)
					break
				}
			}
			if err == nil {
				c.sent++
				c.lastErr = "" // working again
			} else {
				c.failed++
			}
			c.mu.Unlock()
			c.logged(a, err, time.Time{})
		} else {
			a.tries++
			a.next = time.Now().Add(backoff[human.MinInt(a.tries-1, len(backoff)-1)])
			// The status file is readable by everyone: keep the secrets out.
			c.lastErr = c.errText(err)
			c.mu.Unlock()
			c.logged(a, err, a.next)
		}
	}
}

// errText is a send error without the channel's secrets or addresses in it.
func (c *channel) errText(err error) string { return AlertErrText(err, c.cfg) }

// AlertErrText is a send error without the channel's secrets (its URL,
// token and password) or email addresses in it. Go's own errors quote the
// URL (with any password starred out, so it no longer matches the setting),
// and the path or query is often the secret itself.
func AlertErrText(err error, a config.AlertChannel) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	s := err.Error()
	if a.URL != "" {
		s = strings.ReplaceAll(s, a.URL, config.RedactURL(a.URL))
		if u, perr := url.Parse(a.URL); perr == nil && u.User != nil {
			if p, ok := u.User.Password(); ok && p != "" {
				s = strings.ReplaceAll(s, p, "(hidden)")
			}
		}
	}
	for _, x := range []string{a.Token, a.Password} {
		if x != "" {
			s = strings.ReplaceAll(s, x, "(hidden)")
		}
	}
	for _, x := range append([]string{a.SMTPUser}, a.To...) {
		if x != "" {
			s = strings.ReplaceAll(s, x, "(address)")
		}
	}
	if a.From != "" {
		if addr, perr := mailAddress(a.From); perr == nil {
			s = strings.ReplaceAll(s, addr, "(address)")
		}
	}
	return s
}

// sendAlert sends one message through a channel.
func sendAlert(a config.AlertChannel, host string, al *alert) error {
	if a.IsEmail() {
		return sendEmail(a, host, al)
	}
	return sendWebhook(a, host, al)
}

func sendWebhook(a config.AlertChannel, host string, al *alert) error {
	var body []byte
	ctype := "application/json"
	headers := map[string]string{}
	switch a.Type {
	case "discord":
		text := "**" + al.title + "** · " + host + "\n" + al.body
		if r := []rune(text); len(r) > 1900 { // Discord's limit is 2000 characters
			text = string(r[:1900]) + "…"
		}
		body, _ = json.Marshal(map[string]string{"content": text, "username": "droptrace"})
	case "slack":
		body, _ = json.Marshal(map[string]string{"text": "*" + al.title + "* · " + host + "\n" + al.body})
	case "ntfy":
		ctype = "text/plain; charset=utf-8"
		body = []byte(al.body)
		headers["Title"] = asciiOnly(al.title) + " (" + host + ")"
		if al.urgent {
			headers["Priority"] = "high"
		}
		headers["Tags"] = "globe_with_meridians"
		if a.Token != "" {
			headers["Authorization"] = "Bearer " + a.Token
		}
	case "gotify":
		prio := 5
		if al.urgent {
			prio = 8
		}
		body, _ = json.Marshal(map[string]any{"title": al.title + " (" + host + ")", "message": al.body, "priority": prio})
		if a.Token != "" {
			headers["X-Gotify-Key"] = a.Token
		}
	default:
		nt := al.note
		body, _ = json.Marshal(map[string]any{
			"source": "droptrace", "host": host, "rule": nt.Rule, "severity": nt.Sev, "end": nt.End,
			"title": al.title, "message": al.body, "time": nt.T, "detail": nt.Detail,
		})
	}
	req, err := http.NewRequest("POST", a.URL, bytes.NewReader(body))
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

// NotifyStatus is the alert channels' state, in the status file (readable
// by everyone: no URLs, addresses or secrets).
type NotifyStatus struct {
	Enabled  bool            `json:"enabled"`
	Queued   int             `json:"queued"`
	Sent     int             `json:"sent"`
	Failed   int             `json:"failed"`
	LastErr  string          `json:"last_error,omitempty"`
	Channels []ChannelStatus `json:"channels,omitempty"`
}

// ChannelStatus is one channel's state.
type ChannelStatus struct {
	N        int    `json:"n"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Severity string `json:"severity"`
	Send     string `json:"send"`
	Queued   int    `json:"queued"`
	Gathered int    `json:"gathered,omitempty"` // in the next digest
	Due      int64  `json:"due,omitempty"`      // when the next digest goes
	Sent     int    `json:"sent"`
	Failed   int    `json:"failed"`
	LastErr  string `json:"last_error,omitempty"`
	Missing  string `json:"missing,omitempty"` // the secret it needs: it's not sending
}

func (n *Notifier) Status() NotifyStatus {
	if !n.Enabled() {
		return NotifyStatus{}
	}
	s := NotifyStatus{Enabled: true}
	for _, c := range n.chans {
		c.mu.Lock()
		cs := ChannelStatus{N: c.cfg.N, Name: c.cfg.Label(), Type: c.cfg.Type, Severity: c.cfg.Min.String(), Send: c.cfg.Send.String(),
			Queued: len(c.queue), Gathered: len(c.digest) + c.more, Sent: c.sent, Failed: c.failed, LastErr: c.lastErr, Missing: c.missing}
		if c.cfg.Send.Digest() {
			cs.Due = c.due.Unix()
		}
		c.mu.Unlock()
		s.Channels = append(s.Channels, cs)
		s.Queued += cs.Queued
		s.Sent += cs.Sent
		s.Failed += cs.Failed
		if cs.LastErr != "" && s.LastErr == "" {
			s.LastErr = c.cfg.Title() + ": " + cs.LastErr
		}
		if cs.Missing != "" && s.LastErr == "" {
			s.LastErr = c.cfg.Title() + ": " + cs.Missing + " isn't set"
		}
	}
	return s
}

// TestChannel sends a test through channel n as vals describe it: its
// settings as saved (with their secrets), or as typed in Settings, where
// only typed secrets are used, so a saved one never goes to a server it
// wasn't saved for.
func TestChannel(n int, vals map[string]string) error {
	a, err := config.ChannelFrom(n, config.ChannelValues(n, vals))
	if err != nil {
		return err
	}
	if m := a.Missing(false); m != "" {
		return fmt.Errorf("%s isn't set: type it in to test before saving, or save and test the saved channel", m)
	}
	if err := SendTestAlert(a); err != nil {
		return errors.New(AlertErrText(err, a))
	}
	return nil
}

// SendNow sends an event through every channel that alerts on it, straight
// away, digest channels included: for the updater (#148), when the service
// isn't running to raise the event itself. cond is a system condition; its
// rules in events.conf give the severity and whether it alerts. report hears
// how each went, in words fit for a log.
func SendNow(cfg *config.Config, cond, detail string, report func(string)) {
	sendNow(cfg, cond, detail, report, sendAlert, 20*time.Second)
}

func sendNow(cfg *config.Config, cond, detail string, report func(string), send func(config.AlertChannel, string, *alert) error, wait time.Duration) {
	host, _ := os.Hostname()
	now := time.Now().Unix()
	for _, r := range cfg.Rules {
		if r.Off() || r.Watch.Kind != config.WatchSystem || r.Cond.Kind != cond {
			continue
		}
		note := Note{T: now, Rule: r.Key, Sev: r.Severity.String(), Title: r.Title, Detail: detail, Alert: r.Alert}
		for _, a := range cfg.Alerts {
			if !note.Alerts(a.Min) {
				continue
			}
			if m := a.Missing(false); m != "" {
				report("no alert through " + a.Title() + ": " + m + " isn't set")
				continue
			}
			var err error
			for try := 0; try < 3; try++ {
				if try > 0 {
					time.Sleep(wait)
				}
				if err = send(a, host, noteAlert(note)); err == nil {
					break
				}
			}
			if err != nil {
				report("the alert through " + a.Title() + " failed: " + AlertErrText(err, a))
			} else {
				report("alert sent through " + a.Title())
			}
		}
	}
}
