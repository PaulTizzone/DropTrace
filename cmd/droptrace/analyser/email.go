// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// Email alerts (#99): SMTP with TLS, STARTTLS on 587 or TLS from the start
// on 465, the server's certificate checked. Plain text only to a server on
// the home network, and then never a password. The message is plain text;
// every header value is checked for line breaks, so nothing in an alert can
// add a header.

// smtpRoots are the certificates a mail server's is checked against: nil
// is the system's (tests add their own).
var smtpRoots *x509.CertPool

// smtpTimeout is the most one email may take, from connecting to the end.
const smtpTimeout = time.Minute

func sendEmail(a config.AlertChannel, host string, al *alert) error {
	addr := net.JoinHostPort(a.SMTPHost, strconv.Itoa(a.SMTPPort))
	tlsCfg := &tls.Config{ServerName: a.SMTPHost, MinVersion: tls.VersionTLS12, RootCAs: smtpRoots}
	d := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if a.SMTPTLS == "tls" {
		conn, err = tls.DialWithDialer(d, "tcp", addr, tlsCfg)
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("couldn't reach the mail server: %v", err)
	}
	defer conn.Close()
	if a.SMTPTLS == "none" {
		// Checked by its look when saved; here on the address it really is.
		if ta, ok := conn.RemoteAddr().(*net.TCPAddr); !ok || !config.LANIP(ta.IP) {
			return errors.New("the mail server isn't on your network, so plain text is refused: set SMTP_TLS to starttls or tls")
		}
	}
	conn.SetDeadline(time.Now().Add(smtpTimeout))
	c, err := smtp.NewClient(conn, a.SMTPHost)
	if err != nil {
		return fmt.Errorf("the mail server didn't greet: %v", err)
	}
	defer c.Close()
	if err := c.Hello(helloName(host)); err != nil {
		return fmt.Errorf("the mail server refused HELO: %v", err)
	}
	if a.SMTPTLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the mail server doesn't offer STARTTLS: try SMTP_TLS=tls (usually port 465)")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("TLS with the mail server failed: %v", err)
		}
	}
	if a.SMTPUser != "" {
		ok, mechs := c.Extension("AUTH")
		if !ok {
			return errors.New("the mail server doesn't take a sign-in (no AUTH): leave SMTP_USER empty, or check the server and port")
		}
		var auth smtp.Auth = smtp.PlainAuth("", a.SMTPUser, a.Password, a.SMTPHost)
		if !hasMech(mechs, "PLAIN") && hasMech(mechs, "LOGIN") {
			auth = &loginAuth{user: a.SMTPUser, pass: a.Password, host: a.SMTPHost}
		}
		if err := c.Auth(auth); err != nil {
			return fmt.Errorf("the mail server refused the sign-in: %v", err)
		}
	}
	from, err := mailAddress(a.From)
	if err != nil {
		return err
	}
	msg, err := emailMessage(a, host, al, time.Now())
	if err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("the mail server refused the From address: %v", err)
	}
	for _, to := range a.To {
		if err := c.Rcpt(to); err != nil {
			return fmt.Errorf("the mail server refused a To address: %v", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("the mail server refused the message: %v", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("sending the message failed: %v", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("the mail server refused the message: %v", err)
	}
	c.Quit()
	return nil
}

// emailMessage is the whole message: headers, then the plain-text body,
// quoted-printable so it's 7-bit whatever the server.
func emailMessage(a config.AlertChannel, host string, al *alert, now time.Time) ([]byte, error) {
	subject := al.subject
	if subject == "" {
		subject = "[DropTrace] " + asciiOnly(al.title)
	}
	if host != "" {
		subject += " (" + host + ")"
	}
	if strings.ContainsAny(subject, "\r\n") {
		return nil, errors.New("the Subject header can't hold a line break")
	}
	id := make([]byte, 12)
	rand.Read(id)
	headers := [][2]string{
		{"From", a.From},
		{"To", strings.Join(a.To, ", ")},
		{"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + helloName(host) + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"},
		{"X-Mailer", about.Name + "/" + about.Version},
	}
	var b bytes.Buffer
	for _, h := range headers {
		if strings.ContainsAny(h[1], "\r\n") {
			return nil, fmt.Errorf("the %s header can't hold a line break", h[0])
		}
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	text := al.title + "\n\n" + al.body + "\n\n" + "Sent by DropTrace"
	if host != "" {
		text += " on " + host
	}
	text += ".\n"
	qp := quotedprintable.NewWriter(&b)
	qp.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n")))
	qp.Close()
	return b.Bytes(), nil
}

// mailAddress is the bare address in a From like "DropTrace <a@b.c>".
func mailAddress(s string) (string, error) {
	a, err := mail.ParseAddress(s)
	if err != nil {
		return "", errors.New("the From address can't be read")
	}
	return a.Address, nil
}

// helloName is this computer's name as SMTP's HELO takes it.
func helloName(host string) string {
	var b strings.Builder
	for _, r := range host {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "localhost"
	}
	return b.String()
}

func hasMech(list, mech string) bool {
	for _, m := range strings.Fields(strings.ToUpper(list)) {
		if m == mech {
			return true
		}
	}
	return false
}

// loginAuth is AUTH LOGIN, for servers that don't take PLAIN. Like Go's
// PlainAuth, it's only used over TLS and with the server it was made for.
type loginAuth struct{ user, pass, host string }

func (l *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("a password is only sent over TLS")
	}
	if server.Name != l.host {
		return "", nil, errors.New("wrong host name")
	}
	return "LOGIN", nil, nil
}

func (l *loginAuth) Next(from []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(from))) {
	case "username:", "user name", "username":
		return []byte(l.user), nil
	case "password:", "password":
		return []byte(l.pass), nil
	}
	return nil, errors.New("the mail server asked for something other than the user name and password")
}
