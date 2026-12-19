// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// testChannel is channel n for the tests, with no worker: sends are
// recorded, not made.
func testChannel(t *testing.T, a config.AlertChannel, now time.Time) (*channel, *[]*alert) {
	t.Helper()
	n := &Notifier{}
	c := n.newChannel(a, now)
	var sent []*alert
	c.send = func(al *alert) error { sent = append(sent, al); return nil }
	n.chans = append(n.chans, c)
	return c, &sent
}

// Each channel follows its own severity and alert=, skips side effects, and
// an event whose end is queued before it went out becomes one "over" alert.
func TestChannelQueue(t *testing.T) {
	n := &Notifier{}
	high := n.newChannel(config.AlertChannel{N: 1, Type: "json", URL: "http://127.0.0.1:1/x", Min: config.SevHigh, Send: config.AlertSend{Each: true}}, time.Now())
	low := n.newChannel(config.AlertChannel{N: 2, Type: "json", URL: "http://127.0.0.1:1/y", Min: config.SevMedium - 1, Send: config.AlertSend{Each: true}}, time.Now())
	n.chans = []*channel{high, low}
	n.Alert(Note{Key: "d1", Rule: "EVENT_DROPOUT", Sev: "high", Title: "Dropout"})
	n.Alert(Note{Key: "d1", Rule: "EVENT_DROPOUT", Sev: "high", Title: "Dropout", End: true, Detail: "down for 30s"})
	n.Alert(Note{Key: "x", Sev: "medium", Title: "Consecutive loss"})        // below channel 1's severity
	n.Alert(Note{Key: "y", Sev: "low", Title: "Mine", Alert: "always"})      // forced on
	n.Alert(Note{Key: "z", Sev: "critical", Title: "Quiet", Alert: "never"}) // forced off
	n.Alert(Note{Key: "w", Sev: "high", Title: "DNS outage", Side: true})    // during a dropout
	if len(high.queue) != 2 || !high.queue[0].note.End || high.queue[0].title != "✅ Dropout over" || high.queue[1].note.Title != "Mine" {
		for _, a := range high.queue {
			t.Logf("%+v", a.note)
		}
		t.Error("wrong queue on channel 1")
	}
	if len(low.queue) != 3 || low.queue[1].note.Title != "Consecutive loss" {
		t.Errorf("channel 2 has %d queued", len(low.queue))
	}
	st := n.Status()
	if !st.Enabled || len(st.Channels) != 2 || st.Queued != 5 || st.Channels[1].Severity != "low" {
		t.Errorf("status %+v", st)
	}
}

// A digest channel gathers what isn't critical, sends one message at its
// time (nothing gathered, nothing sent), and the next is due after it.
func TestDigest(t *testing.T) {
	loc := time.FixedZone("AEDT", 11*3600)
	start := time.Date(2026, 12, 14, 7, 0, 0, 0, loc)
	send, _ := config.ParseAlertSend("daily 08:00")
	c, _ := testChannel(t, config.AlertChannel{N: 1, Type: "email", Min: config.SevMedium, Send: send}, start)
	if want := time.Date(2026, 12, 14, 8, 0, 0, 0, loc); !c.due.Equal(want) {
		t.Fatalf("due %v, want %v", c.due, want)
	}
	c.add(Note{Key: "a", Sev: "high", Title: "Dropout", T: start.Unix(), Detail: "down for 42s"}, start)
	c.add(Note{Key: "b", Sev: "critical", Title: "Extended outage", T: start.Unix()}, start)
	c.add(Note{Key: "c", Sev: "medium", Title: "Consecutive loss", T: start.Unix()}, start)
	if len(c.queue) != 1 || c.queue[0].note.Key != "b" || len(c.digest) != 2 {
		t.Fatalf("critical straight away, the rest gathered: queue %d, digest %d", len(c.queue), len(c.digest))
	}
	c.queue = nil
	c.takeDigest(start.Add(30 * time.Minute))
	if len(c.queue) != 0 {
		t.Fatal("a digest went early")
	}
	c.takeDigest(start.Add(time.Hour))
	if len(c.queue) != 1 || len(c.digest) != 0 {
		t.Fatalf("the digest didn't go: queue %d", len(c.queue))
	}
	d := c.queue[0]
	if !strings.Contains(d.subject, "digest: 2 alerts since Mon 14 Dec 07:00") || !strings.Contains(d.body, "Dropout (high): Down for 42s") ||
		!strings.Contains(d.body, "Consecutive loss (medium)") || !strings.HasPrefix(d.logText, "digest of 2 alerts") {
		t.Errorf("digest:\n%s\n%s\n%s", d.subject, d.body, d.logText)
	}
	if want := time.Date(2026, 12, 15, 8, 0, 0, 0, loc); !c.due.Equal(want) {
		t.Errorf("next due %v, want %v", c.due, want)
	}
	// Nothing gathered: nothing sent, and the time moves on.
	c.queue = nil
	c.takeDigest(time.Date(2026, 12, 15, 8, 0, 5, 0, loc))
	if len(c.queue) != 0 || !c.due.Equal(time.Date(2026, 12, 16, 8, 0, 0, 0, loc)) {
		t.Errorf("an empty digest: queue %d, due %v", len(c.queue), c.due)
	}
	// Asleep past several: the next still to come.
	c.takeDigest(time.Date(2026, 12, 19, 9, 0, 0, 0, loc))
	if !c.due.Equal(time.Date(2026, 12, 20, 8, 0, 0, 0, loc)) {
		t.Errorf("after a long sleep, due %v", c.due)
	}
}

// The worker sends, retries on failure, and logs each outcome naming the
// channel, never its address.
func TestChannelWorkerLogs(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	n := &Notifier{}
	n.LogTo(func(_ time.Time, s string) { mu.Lock(); lines = append(lines, s); mu.Unlock() })
	c := n.newChannel(config.AlertChannel{N: 3, Type: "ntfy", Name: "Phone", URL: "https://ntfy.example/secret-topic", Min: config.SevHigh, Send: config.AlertSend{Each: true}}, time.Now())
	tries := 0
	c.send = func(*alert) error {
		tries++
		if tries == 1 {
			return &netErr{"dial tcp: lookup https://ntfy.example/secret-topic: no such host"}
		}
		return nil
	}
	n.chans = []*channel{c}
	backoff[0] = 10 * time.Millisecond
	defer func() { backoff[0] = 10 * time.Second }()
	go c.worker()
	defer n.Close()
	n.Alert(Note{Key: "d", Sev: "high", Title: "Dropout", T: time.Now().Unix()})
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		got := len(lines)
		mu.Unlock()
		if got >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "ALERT failed (channel 3, Phone): Dropout (") || !strings.HasPrefix(lines[1], "ALERT sent (channel 3, Phone): Dropout (") {
		t.Fatalf("lines: %q", lines)
	}
	if strings.Contains(strings.Join(lines, "\n"), "secret-topic") {
		t.Errorf("the URL is in the log: %q", lines)
	}
}

type netErr struct{ s string }

func (e *netErr) Error() string { return e.s }

// Secrets and addresses never reach an error's text.
func TestAlertErrTextHidesSecrets(t *testing.T) {
	a := config.AlertChannel{Type: "email", SMTPUser: "me@example.com", Password: "hunter22", From: "DropTrace <dt@example.com>", To: []string{"you@example.org"}, Token: "tk_secret"}
	err := errors.New("535 auth failed for me@example.com with hunter22; 550 <you@example.org> unknown; from dt@example.com; token tk_secret")
	got := AlertErrText(err, a)
	for _, leak := range []string{"me@example.com", "hunter22", "you@example.org", "dt@example.com", "tk_secret"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaks %s", got, leak)
		}
	}
}

// ntfy and Gotify get their tokens as headers; a channel that needs a
// secret it hasn't got sends nothing.
func TestWebhookTokens(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		io.Copy(io.Discard, r.Body)
	}))
	defer srv.Close()
	if err := SendTestAlert(config.AlertChannel{N: 1, Type: "ntfy", URL: srv.URL + "/topic", Token: "tk_1"}); err != nil {
		t.Fatal(err)
	}
	if got.Get("Authorization") != "Bearer tk_1" || got.Get("Title") == "" {
		t.Errorf("ntfy headers: %v", got)
	}
	if err := SendTestAlert(config.AlertChannel{N: 1, Type: "gotify", URL: srv.URL + "/message", Token: "tk_2"}); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Gotify-Key") != "tk_2" {
		t.Errorf("gotify headers: %v", got)
	}
	if err := TestChannel(1, map[string]string{"ALERT_1_TYPE": "ntfy"}); err == nil || !strings.Contains(err.Error(), "ALERT_1_URL isn't set") {
		t.Errorf("no URL: %v", err)
	}
	if err := TestChannel(2, map[string]string{"ALERT_1_TYPE": "ntfy"}); err == nil || !strings.Contains(err.Error(), "isn't set up") {
		t.Errorf("channel 2 off: %v", err)
	}
	n := NewNotifier(&config.Config{Alerts: []config.AlertChannel{{N: 1, Type: "slack"}}})
	defer n.Close()
	n.Alert(Note{Sev: "critical", Title: "x"})
	if st := n.Status(); st.Channels[0].Missing != "ALERT_1_URL" || st.Queued != 0 || !strings.Contains(st.LastErr, "isn't set") {
		t.Errorf("status %+v", st)
	}
}

// The message: plain text, quoted-printable, every header on one line.
func TestEmailMessage(t *testing.T) {
	a := config.AlertChannel{From: "DropTrace <dt@example.com>", To: []string{"a@example.com", "b@example.com"}}
	al := noteAlert(Note{Sev: "high", Title: "Dropout", T: 1765000000, Detail: "down for 42s"})
	b, err := emailMessage(a, "host1", al, time.Unix(1765000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	head, body, _ := strings.Cut(string(b), "\r\n\r\n")
	for _, want := range []string{"From: DropTrace <dt@example.com>\r\n", "To: a@example.com, b@example.com\r\n",
		"Subject: [DropTrace] high: Dropout (host1)\r\n", "Content-Transfer-Encoding: quoted-printable\r\n", "Auto-Submitted: auto-generated\r\n"} {
		if !strings.Contains(head+"\r\n", want) {
			t.Errorf("no %q in\n%s", want, head)
		}
	}
	text, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
	if !strings.Contains(string(text), "🟠 Dropout") || !strings.Contains(string(text), "Down for 42s.") || !strings.Contains(string(text), "Sent by DropTrace on host1.") {
		t.Errorf("body:\n%s", text)
	}
	al.subject = "[DropTrace] x\r\nBcc: someone@example.net"
	if _, err := emailMessage(a, "host1", al, time.Now()); err == nil {
		t.Error("a line break in the subject was let through")
	}
}

// Email over STARTTLS with a sign-in, against a small SMTP server here; the
// server's certificate is checked (a server it doesn't trust is refused).
func TestSendEmailStartTLS(t *testing.T) {
	cert, pool := testCert(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go fakeSMTP(conn, cert, got)
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	a := config.AlertChannel{N: 2, Type: "email", SMTPHost: "localhost", SMTPPort: port, SMTPTLS: "starttls", SMTPUser: "me@example.com",
		Password: "pw", From: "dt@example.com", To: []string{"you@example.com"}}

	smtpRoots = nil // the system's: the test certificate isn't trusted
	if err := SendTestAlert(a); err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("an untrusted certificate: %v", err)
	}
	<-got
	smtpRoots = pool
	defer func() { smtpRoots = nil }()
	if err := SendTestAlert(a); err != nil {
		t.Fatal(err)
	}
	log := <-got
	for _, want := range []string{"STARTTLS", "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00me@example.com\x00pw")), "MAIL FROM:<dt@example.com>", "RCPT TO:<you@example.com>", "Subject: [DropTrace] test"} {
		if !strings.Contains(log, want) {
			t.Errorf("no %q in the session:\n%s", want, log)
		}
	}
}

// fakeSMTP is just enough of a mail server: STARTTLS, AUTH PLAIN, one
// message. It sends what it was told down got when the client goes.
func fakeSMTP(conn net.Conn, cert tls.Certificate, got chan<- string) {
	var log strings.Builder
	defer func() { conn.Close(); got <- log.String() }()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	r, w := bufio.NewReader(conn), conn
	say := func(s string) { fmt.Fprintf(w, "%s\r\n", s) }
	say("220 test ESMTP")
	tlsOn := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		log.WriteString(line + "\n")
		cmd := strings.ToUpper(strings.Fields(line + " x")[0])
		switch cmd {
		case "EHLO":
			if tlsOn {
				say("250-test\r\n250 AUTH PLAIN LOGIN")
			} else {
				say("250-test\r\n250 STARTTLS")
			}
		case "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
			if tc.Handshake() != nil {
				return
			}
			tlsOn = true
			r, w = bufio.NewReader(tc), tc
		case "AUTH":
			say("235 ok")
		case "MAIL", "RCPT":
			say("250 ok")
		case "DATA":
			say("354 go")
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				log.WriteString(l)
			}
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

// testCert is a certificate for localhost, and a pool that trusts it.
func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}
