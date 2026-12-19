// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Alert channels (#99): up to MaxAlertChannels places alerts go, each with
// its own type, minimum severity and sending schedule. Their settings are
// numbered, ALERT_<n>_<FIELD>, and like the person's own event rules they're
// only in the files when set: events.conf holds the channel's settings, and
// secrets.conf its URL, token and password.

// MaxAlertChannels is how many alert channels there can be.
const MaxAlertChannels = 5

// AlertTypes are the kinds of channel, as ALERT_n_TYPE names them.
var AlertTypes = []string{"ntfy", "discord", "slack", "gotify", "json", "email"}

// alertFields are a channel's settings, in the order they're written.
var alertFields = []string{"TYPE", "NAME", "SEVERITY", "SEND", "URL", "TOKEN",
	"SMTP_HOST", "SMTP_PORT", "SMTP_TLS", "SMTP_USER", "PASSWORD", "FROM", "TO"}

// alertSecretFields go in secrets.conf.
var alertSecretFields = map[string]bool{"URL": true, "TOKEN": true, "PASSWORD": true}

var alertKeyRe = regexp.MustCompile(`^ALERT_([1-9])_([A-Z_]+)$`)

// alertKeyParts splits ALERT_2_SMTP_HOST into 2 and SMTP_HOST, for a key
// that names a channel's setting.
func alertKeyParts(k string) (n int, field string, ok bool) {
	m := alertKeyRe.FindStringSubmatch(k)
	if m == nil {
		return 0, "", false
	}
	n, _ = strconv.Atoi(m[1])
	if n > MaxAlertChannels {
		return 0, "", false
	}
	for _, f := range alertFields {
		if f == m[2] {
			return n, f, true
		}
	}
	return 0, "", false
}

// IsAlertKey says whether k is one of an alert channel's settings.
func IsAlertKey(k string) bool { _, _, ok := alertKeyParts(k); return ok }

// isAlertSecret says whether k is a channel's URL, token or password.
func isAlertSecret(k string) bool {
	_, f, ok := alertKeyParts(k)
	return ok && alertSecretFields[f]
}

// AlertKey names channel n's setting field: AlertKey(2, "TYPE") is ALERT_2_TYPE.
func AlertKey(n int, field string) string { return "ALERT_" + strconv.Itoa(n) + "_" + field }

// AlertSecretKeys are every channel's secrets, in order: for the "set" or
// "not set" the Settings page shows.
func AlertSecretKeys() []string {
	var out []string
	for n := 1; n <= MaxAlertChannels; n++ {
		for _, f := range alertFields {
			if alertSecretFields[f] {
				out = append(out, AlertKey(n, f))
			}
		}
	}
	return out
}

// sortOwnKeys orders settings without a default as they're written: the
// person's own rules by name, then the alert channels by number, each
// channel's settings in alertFields' order.
func sortOwnKeys(keys []string) {
	rank := func(k string) (int, int) {
		n, f, ok := alertKeyParts(k)
		if !ok {
			return 0, 0
		}
		for i, x := range alertFields {
			if x == f {
				return n, i
			}
		}
		return n, 0
	}
	sort.SliceStable(keys, func(i, j int) bool {
		ni, fi := rank(keys[i])
		nj, fj := rank(keys[j])
		if ni != nj {
			return ni < nj
		}
		if ni == 0 {
			return keys[i] < keys[j]
		}
		return fi < fj
	})
}

// AlertSend is when a channel sends: each alert as it comes (Each), or a
// digest every so often, daily or weekly. A digest channel still sends
// critical alerts straight away.
type AlertSend struct {
	Each  bool
	Every time.Duration // a digest every so often
	Daily bool          // a digest daily at Hour:Min
	Week  bool          // a digest weekly on Day at Hour:Min
	Day   time.Weekday
	Hour  int
	Min   int
}

// Digest says the channel gathers alerts into digests.
func (s AlertSend) Digest() bool { return !s.Each }

func (s AlertSend) String() string {
	at := fmt.Sprintf("%02d:%02d", s.Hour, s.Min)
	switch {
	case s.Every > 0:
		if s.Every%time.Hour == 0 {
			return fmt.Sprintf("every %dh", s.Every/time.Hour)
		}
		return fmt.Sprintf("every %dm", s.Every/time.Minute)
	case s.Daily:
		return "daily " + at
	case s.Week:
		return "weekly " + strings.ToLower(s.Day.String()[:3]) + " " + at
	}
	return "each"
}

// Next is when the next digest after t goes, in t's time zone (the logs').
// For "every", it's one interval after t.
func (s AlertSend) Next(t time.Time) time.Time {
	switch {
	case s.Every > 0:
		return t.Add(s.Every)
	case s.Daily, s.Week:
		at := time.Date(t.Year(), t.Month(), t.Day(), s.Hour, s.Min, 0, 0, t.Location())
		for !at.After(t) || (s.Week && at.Weekday() != s.Day) {
			at = time.Date(at.Year(), at.Month(), at.Day()+1, s.Hour, s.Min, 0, 0, t.Location())
		}
		return at
	}
	return time.Time{}
}

// Digest intervals: at least 5 minutes, at most a week.
const (
	minDigestEvery = 5 * time.Minute
	maxDigestEvery = 7 * 24 * time.Hour
)

var weekdays = map[string]time.Weekday{"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday,
	"wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday}

// ParseAlertSend reads ALERT_n_SEND: each, every 30m, every 2h,
// daily 08:00 or weekly mon 08:00. Empty means each.
func ParseAlertSend(s string) (AlertSend, error) {
	f := strings.Fields(strings.ToLower(s))
	clock := func(v string, out *AlertSend) error {
		h, m, ok := strings.Cut(v, ":")
		hh, err1 := strconv.Atoi(h)
		mm, err2 := strconv.Atoi(m)
		if !ok || err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 || len(m) != 2 {
			return fmt.Errorf("%q isn't a time like 08:00", v)
		}
		out.Hour, out.Min = hh, mm
		return nil
	}
	var out AlertSend
	switch {
	case len(f) == 0 || (len(f) == 1 && f[0] == "each"):
		return AlertSend{Each: true}, nil
	case len(f) == 2 && f[0] == "every":
		d, err := time.ParseDuration(f[1])
		if err != nil || d%time.Minute != 0 {
			return out, fmt.Errorf("%q isn't a time like 30m or 2h", f[1])
		}
		if d < minDigestEvery || d > maxDigestEvery {
			return out, fmt.Errorf("a digest goes every 5m at least and every 168h (a week) at most")
		}
		out.Every = d
		return out, nil
	case len(f) == 2 && f[0] == "daily":
		out.Daily = true
		return out, clock(f[1], &out)
	case len(f) == 3 && f[0] == "weekly":
		d, ok := weekdays[f[1]]
		if !ok && len(f[1]) > 3 {
			d, ok = weekdays[f[1][:3]]
		}
		if !ok {
			return out, fmt.Errorf("%q isn't a day like mon", f[1])
		}
		out.Week, out.Day = true, d
		return out, clock(f[2], &out)
	}
	return out, fmt.Errorf("must be each, every 30m, every 2h, daily 08:00 or weekly mon 08:00")
}

// AlertChannel is one alert channel, read from its ALERT_n_ settings.
type AlertChannel struct {
	N    int
	Type string // one of AlertTypes
	Name string // the label for logs and Settings: never the URL or address
	Min  Severity
	Send AlertSend

	URL   string // webhooks (a secret)
	Token string // ntfy or Gotify's access token (a secret), or ""

	SMTPHost string
	SMTPPort int
	SMTPTLS  string // starttls, tls, or none (only to a server on the LAN)
	SMTPUser string
	Password string // a secret
	From     string // as it goes in the From header
	To       []string
}

// IsEmail says the channel sends email.
func (a AlertChannel) IsEmail() bool { return a.Type == "email" }

// Label is the channel's name, or what it is when it has none.
func (a AlertChannel) Label() string {
	if a.Name != "" {
		return a.Name
	}
	return a.Type
}

// Title names the channel in log lines and messages: "channel 2, Phone".
func (a AlertChannel) Title() string {
	return fmt.Sprintf("channel %d, %s", a.N, a.Label())
}

// Missing says which secret the channel needs and hasn't got, or "".
// With hidden (secrets.conf can't be read here) nothing's known missing.
func (a AlertChannel) Missing(hidden bool) string {
	switch {
	case hidden:
		return ""
	case !a.IsEmail() && a.URL == "":
		return AlertKey(a.N, "URL")
	case a.IsEmail() && a.SMTPUser != "" && a.Password == "":
		return AlertKey(a.N, "PASSWORD")
	}
	return ""
}

// Secrets are the channel's secret values, to keep out of errors.
func (a AlertChannel) Secrets() []string {
	var out []string
	for _, s := range []string{a.URL, a.Token, a.Password} {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// MaxAlertTo is how many addresses one email channel sends to.
const MaxAlertTo = 10

// maxAlertName is the longest a channel's name can be.
const maxAlertName = 40

// ParseAlertChannels reads every channel from the settings. A channel whose
// TYPE is empty is off. Problems go to bad, by key.
func ParseAlertChannels(raw map[string]string, bad func(key, msg string)) []AlertChannel {
	var out []AlertChannel
	for n := 1; n <= MaxAlertChannels; n++ {
		if a, ok := ParseAlertChannel(n, raw, bad); ok {
			out = append(out, a)
		}
	}
	return out
}

// ParseAlertChannel reads channel n from the settings: ok is false when its
// TYPE is empty (it's off) or it has problems.
func ParseAlertChannel(n int, raw map[string]string, bad func(key, msg string)) (AlertChannel, bool) {
	get := func(f string) string { return strings.TrimSpace(raw[AlertKey(n, f)]) }
	a := AlertChannel{N: n, Type: strings.ToLower(get("TYPE"))}
	if a.Type == "" {
		return a, false
	}
	problems := 0
	fail := func(f, msg string) { problems++; bad(AlertKey(n, f), msg) }
	known := false
	for _, t := range AlertTypes {
		known = known || t == a.Type
	}
	if !known {
		fail("TYPE", "must be "+orList(AlertTypes)+", or empty (the channel is off)")
	}
	a.Name = get("NAME")
	if len([]rune(a.Name)) > maxAlertName {
		fail("NAME", fmt.Sprintf("can be %d characters at most", maxAlertName))
	}
	for _, r := range a.Name {
		if unicode.IsControl(r) {
			fail("NAME", "can't hold control characters")
			break
		}
	}
	a.Min = SevHigh
	if v := get("SEVERITY"); v != "" {
		s, err := ParseSeverity(v)
		if err != nil {
			fail("SEVERITY", err.Error())
		}
		a.Min = s
	}
	send, err := ParseAlertSend(get("SEND"))
	if err != nil {
		fail("SEND", err.Error())
	}
	a.Send = send
	a.URL, a.Token = get("URL"), get("TOKEN")
	if a.Token != "" && strings.ContainsAny(a.Token, " \t\r\n") {
		fail("TOKEN", "can't hold spaces")
	}
	if a.IsEmail() {
		parseEmailChannel(&a, get, fail)
	} else if a.URL != "" {
		if u, err := url.Parse(a.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(a.URL, " \t\r\n") {
			fail("URL", "must be an http:// or https:// address")
		}
	}
	return a, problems == 0
}

// parseEmailChannel reads an email channel's SMTP settings.
func parseEmailChannel(a *AlertChannel, get func(string) string, fail func(f, msg string)) {
	a.SMTPHost = strings.ToLower(get("SMTP_HOST"))
	switch {
	case a.SMTPHost == "":
		fail("SMTP_HOST", "needs the mail server's name, like smtp.gmail.com")
	case !validHost(a.SMTPHost):
		fail("SMTP_HOST", "must be a server's name or IP address")
	}
	a.SMTPTLS = strings.ToLower(get("SMTP_TLS"))
	if a.SMTPTLS == "" {
		a.SMTPTLS = "starttls"
	}
	port := map[string]int{"starttls": 587, "tls": 465, "none": 25}[a.SMTPTLS]
	if port == 0 {
		fail("SMTP_TLS", "must be starttls (usually port 587), tls (usually 465), or none (only to a server on your network)")
	}
	if v := get("SMTP_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			fail("SMTP_PORT", "must be a port number from 1 to 65535")
		}
		port = p
	}
	a.SMTPPort = port
	a.SMTPUser = get("SMTP_USER")
	if strings.ContainsAny(a.SMTPUser, "\r\n") {
		fail("SMTP_USER", "must be on one line")
	}
	a.Password = get("PASSWORD")
	if a.SMTPTLS == "none" {
		if a.SMTPHost != "" && !LANHost(a.SMTPHost) {
			fail("SMTP_TLS", "none is only for a mail server on your own network: use starttls or tls")
		}
		if a.SMTPUser != "" {
			fail("SMTP_USER", "a password is only sent over TLS: set SMTP_TLS to starttls or tls, or leave SMTP_USER empty")
		}
	}
	if v := get("FROM"); v == "" {
		fail("FROM", "needs the address alerts come from")
	} else if addr, err := oneAddress(v); err != nil {
		fail("FROM", err.Error())
	} else {
		a.From = addr.String()
	}
	to := get("TO")
	if to == "" {
		fail("TO", "needs at least one address to send to")
		return
	}
	for _, v := range splitList(to) {
		addr, err := oneAddress(v)
		if err != nil {
			fail("TO", err.Error())
			return
		}
		a.To = append(a.To, addr.Address)
	}
	if len(a.To) > MaxAlertTo {
		fail("TO", fmt.Sprintf("can have %d addresses at most", MaxAlertTo))
	}
}

// oneAddress reads one email address, refusing anything that could add a
// header line.
func oneAddress(s string) (*mail.Address, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, fmt.Errorf("%q must be on one line", s)
	}
	a, err := mail.ParseAddress(s)
	if err != nil || strings.ContainsAny(a.Address, " \t<>") {
		return nil, fmt.Errorf("%q isn't an email address", s)
	}
	return a, nil
}

// validHost is a server's name or an IP address.
func validHost(h string) bool {
	if net.ParseIP(strings.Trim(h, "[]")) != nil {
		return true
	}
	if len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// LANHost says a server's name or address is on the home network by its
// look: a private, link-local or loopback address, or a name with no dot or
// ending in .lan, .local, .home.arpa, .internal or .localdomain. Sending
// plain text there is checked again on the addresses the name resolves to.
func LANHost(h string) bool {
	h = strings.ToLower(strings.Trim(h, "[]"))
	if ip := net.ParseIP(h); ip != nil {
		return LANIP(ip)
	}
	if !strings.Contains(h, ".") {
		return true
	}
	for _, s := range []string{".lan", ".local", ".home.arpa", ".internal", ".localdomain"} {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

// LANIP is an address on the home network: private, link-local or loopback.
func LANIP(ip net.IP) bool {
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback())
}

// PlainHTTPOffLAN says a webhook's URL is plain http:// to a server off the
// home network.
func PlainHTTPOffLAN(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	return !LANHost(u.Hostname())
}

// orList lists choices as "a, b or c".
func orList(list []string) string {
	if len(list) < 2 {
		return strings.Join(list, "")
	}
	return strings.Join(list[:len(list)-1], ", ") + " or " + list[len(list)-1]
}

// ChannelValues are channel n's settings among vals.
func ChannelValues(n int, vals map[string]string) map[string]string {
	out := map[string]string{}
	for _, f := range alertFields {
		if v, ok := vals[AlertKey(n, f)]; ok {
			out[AlertKey(n, f)] = v
		}
	}
	return out
}

// ChannelFrom reads channel n from its settings (ChannelValues), with every
// problem in the error.
func ChannelFrom(n int, vals map[string]string) (AlertChannel, error) {
	if n < 1 || n > MaxAlertChannels {
		return AlertChannel{}, fmt.Errorf("there's no alert channel %d (they're numbered 1 to %d)", n, MaxAlertChannels)
	}
	var errs []string
	a, ok := ParseAlertChannel(n, vals, func(k, msg string) { errs = append(errs, k+": "+msg) })
	switch {
	case len(errs) > 0:
		return a, errors.New(strings.Join(errs, "\n"))
	case !ok:
		return a, fmt.Errorf("alert channel %d isn't set up (%s is empty)", n, AlertKey(n, "TYPE"))
	}
	return a, nil
}

// alertSecretFollows: changing one of these from the web page needs the
// channel's saved secret typed again, so a saved password or token is never
// sent somewhere other than where it was saved for (WebSaveCheck).
var alertSecretFollows = map[string][]string{
	"PASSWORD": {"TYPE", "SMTP_HOST", "SMTP_PORT", "SMTP_TLS", "SMTP_USER"},
	"TOKEN":    {"TYPE", "URL"},
}

// alertSecretFence adds to bad each saved secret a web page change would
// send elsewhere without it being typed again.
func alertSecretFence(changes, cur map[string]string, bad map[string]string) {
	for n := 1; n <= MaxAlertChannels; n++ {
		for secret, follows := range alertSecretFollows {
			sk := AlertKey(n, secret)
			if strings.TrimSpace(cur[sk]) == "" {
				continue
			}
			if _, typed := changes[sk]; typed {
				continue
			}
			if t, ok := changes[AlertKey(n, "TYPE")]; ok && strings.TrimSpace(t) == "" {
				continue // the channel's being removed
			}
			for _, f := range follows {
				k := AlertKey(n, f)
				if v, ok := changes[k]; ok && strings.TrimSpace(v) != strings.TrimSpace(cur[k]) {
					bad[sk] = fmt.Sprintf("type the %s again: a saved one goes only to the server it was saved for, and %s changed", strings.ToLower(secret), k)
					break
				}
			}
		}
	}
}

// SecretKeys are every secret setting: secrets.conf's and each channel's.
func SecretKeys() []string {
	var out []string
	for _, d := range SecretDefs {
		out = append(out, d.Key)
	}
	return append(out, AlertSecretKeys()...)
}
