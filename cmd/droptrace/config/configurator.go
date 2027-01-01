// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// confFiles is what the Configurator reads and writes.
var confFiles = []string{FileCore, FileEvents, FileReport}

// ConfSession is one set of loaded files.
type ConfSession struct {
	Text  map[string]string            // file -> its text, for files that were loaded
	Vals  map[string]map[string]string // file -> its settings
	All   map[string]string            // every loaded setting together
	Notes []string                     // what loading did, for the person
}

// confPayload is what the page shows (a cut-down settingsPayload).
type confPayload struct {
	Loaded     []string            `json:"loaded"`
	Values     map[string]string   `json:"values"`
	InFile     map[string]bool     `json:"in_file"`
	Defaults   map[string]string   `json:"defaults"`
	Help       map[string]string   `json:"help"`
	FileOf     map[string]string   `json:"file_of"`
	Errors     map[string]string   `json:"errors"`
	Warnings   []string            `json:"warnings"`
	Severities []string            `json:"severities"`
	Rules      map[string]RuleInfo `json:"rules"`
	Watches    []string            `json:"watches"`
	Conditions map[string][]string `json:"conditions"`
	Secrets    map[string]string   `json:"secrets"`
	Version    string              `json:"version"`
	Files      map[string]string   `json:"files"`
	Text       map[string]string   `json:"text"` // the loaded files without their secrets: the page hands them back with each call
}

// confOutput is the files the page hands back.
type confOutput struct {
	Files []confFile `json:"files"`
	Notes []string   `json:"notes"`
	Linux string     `json:"linux"`   // the profile's folder on Linux
	Win   string     `json:"windows"` // and on Windows
}

type confFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// ConfCall answers one call from the Configurator's page, the same whether
// it's DropTrace built for WebAssembly on the website (configurator_js.go) or
// `droptrace configurator` on this computer (web/configurator.go). Nothing is
// kept between calls: the page sends the loaded files each time.
//
//	load    files                    what the page shows, with the files less their secrets
//	check   files, values            the settings page's live check
//	rule    key, value               one event rule as the rule dialog shows it
//	output  files, values, profile   the files to hand back, and the profile's folders
func ConfCall(op string, body []byte) any {
	fail := func(why string) any { return map[string]string{"error": why} }
	var in struct {
		Files   map[string]string `json:"files"` // droptrace.conf: its text, ...
		Values  map[string]string `json:"values"`
		Key     string            `json:"key"`
		Value   string            `json:"value"`
		Profile string            `json:"profile"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return fail("couldn't read the page's request")
	}
	if op == "rule" {
		if !IsEventKey(in.Key) {
			return RuleInfo{Error: "the name can only use letters, digits and _ (it becomes EVENT_NAME)"}
		}
		return RuleInfoOf(in.Key, in.Value)
	}
	s, err := ConfLoad(in.Files)
	if err != nil {
		return fail(err.Error())
	}
	switch op {
	case "load":
		return s.Payload()
	case "check":
		errs := s.Check(in.Values)
		return map[string]any{"ok": len(errs) == 0, "errors": errs, "changes": s.Changes(in.Values)}
	case "output":
		if in.Profile == "" {
			in.Profile = DefaultProfile
		}
		if err := ValidProfileName(in.Profile); err != nil {
			return fail(err.Error())
		}
		out := s.Output(in.Values)
		out.Linux, out.Win = "/etc/droptrace/profiles/"+in.Profile, `C:\ProgramData\DropTrace\profiles\`+in.Profile
		return out
	}
	return fail("the Configurator has no " + op)
}

// confDefs is the settings the Configurator offers: every program setting
// except the secrets.
func confDefs() []settingDef {
	var out []settingDef
	for _, d := range SettingDefs {
		if !IsSecretKey(d.Key) {
			out = append(out, d)
		}
	}
	return out
}

func confDefault(k string) string {
	for _, d := range confDefs() {
		if d.Key == k {
			return d.Default
		}
	}
	return ""
}

func confKnown(k string) bool {
	return IsKnownKey(k) && !IsSecretKey(k)
}

// ConfLoad reads the files given (name -> text; none for a fresh start).
// A file in another config format is refused; secrets are left out.
func ConfLoad(files map[string]string) (*ConfSession, error) {
	s := &ConfSession{Text: map[string]string{}, Vals: map[string]map[string]string{}, All: map[string]string{}}
	for _, name := range human.SortedKeys(files) {
		if name == FileSecrets {
			s.Notes = append(s.Notes, FileSecrets+" was left out: the Configurator never reads or writes secrets. Set them on the machine (see the page's notes).")
			continue
		}
		wanted := false
		for _, f := range confFiles {
			wanted = wanted || f == name
		}
		if !wanted {
			return nil, fmt.Errorf("%s isn't one of the Configurator's files (%s)", name, strings.Join(confFiles, ", "))
		}
		text := strings.ReplaceAll(decodeText([]byte(files[name])), "\r\n", "\n")
		if n := FileFormat(text); n != ConfigVersion {
			return nil, FormatError(name, n)
		}
		vals, warns := ParseConfigText(text)
		for _, w := range warns {
			s.Notes = append(s.Notes, name+": "+w)
		}
		// Secrets (and a password in the clear) never pass through here.
		drop := map[string]string{}
		for k := range vals {
			if IsSecretKey(k) || k == PlainPasswordKey {
				drop[k] = dropKey
				delete(vals, k)
			}
		}
		if len(drop) > 0 {
			text = updateConfigText(text, drop)
			s.Notes = append(s.Notes, fmt.Sprintf("%s held %s, which the Configurator leaves out: it comes back without it, so set it again on the machine.", name, strings.Join(human.SortedKeys(drop), " and ")))
		}
		s.Text[name], s.Vals[name] = text, vals
		for k, v := range vals {
			if !confKnown(k) {
				if k != VersionKey {
					s.Notes = append(s.Notes, fmt.Sprintf("%s: %s isn't a setting this version knows; it's kept as it is.", name, k))
				}
				continue
			}
			s.All[k] = v
		}
	}
	return s, nil
}

// Payload is what the page shows for this session.
func (s *ConfSession) Payload() confPayload {
	p := confPayload{Loaded: human.SortedKeys(s.Text), Values: map[string]string{}, InFile: map[string]bool{}, Defaults: map[string]string{},
		Help: map[string]string{}, FileOf: map[string]string{}, Errors: map[string]string{}, Warnings: s.Notes,
		Severities: append([]string{"off"}, SeverityNames...), Rules: map[string]RuleInfo{}, Watches: WatchKinds, Conditions: RuleConditions(),
		Secrets: map[string]string{}, Version: about.Version, Files: map[string]string{}, Text: s.Text}
	if p.Loaded == nil {
		p.Loaded = []string{}
	}
	for _, f := range confFiles {
		p.Files[f] = f
	}
	keys := []string{}
	for _, d := range confDefs() {
		keys = append(keys, d.Key)
		p.Defaults[d.Key] = d.Default
		p.Help[d.Key] = d.Help
	}
	for _, k := range human.SortedKeys(s.All) {
		if !HasDefault(k) {
			keys = append(keys, k) // the person's own rules
		}
	}
	for _, k := range keys {
		p.FileOf[k] = KeyFile(k)
		p.Values[k] = confDefault(k)
		if v, ok := s.All[k]; ok {
			p.Values[k], p.InFile[k] = v, true
		}
		if IsEventKey(k) {
			p.Rules[k] = RuleInfoOf(k, p.Values[k])
		}
	}
	p.Errors = s.Check(p.Values)
	return p
}

// Changes is what differs from the loaded files (or the defaults).
func (s *ConfSession) Changes(values map[string]string) map[string]string {
	ch := map[string]string{}
	for k, v := range values {
		if !confKnown(k) {
			continue
		}
		v = oneLine(v)
		cur, ok := s.All[k]
		if !ok {
			cur = confDefault(k)
		}
		if v != cur {
			ch[k] = v
		}
	}
	return ch
}

// Check returns the problems with values, by key, with the program's own
// rules.
func (s *ConfSession) Check(values map[string]string) map[string]string {
	all := MergeValues(s.All, s.Changes(values))
	// The password is set on the machine, never here: with a user name, it's
	// taken to be there, as the desktop app does when it can't read
	// secrets.conf.
	if strings.TrimSpace(all["WEB_USER"]) != "" {
		all["WEB_PASSWORD_HASH"] = hiddenValue
	}
	errs := map[string]string{}
	if _, err := BuildConfig(all, false); err != nil {
		errs = ErrorsByKey(err)
	}
	return errs
}

// Output makes the files for values: each loaded file with only the changed
// lines rewritten, and any other file the changes need from the defaults
// (every file when nothing was loaded).
func (s *ConfSession) Output(values map[string]string) confOutput {
	var out confOutput
	ch := s.Changes(values)
	byFile := map[string]map[string]string{}
	for k, v := range ch {
		f := KeyFile(k)
		for name, vals := range s.Vals { // a key already in a loaded file stays there
			if _, ok := vals[k]; ok {
				f = name
			}
		}
		if byFile[f] == nil {
			byFile[f] = map[string]string{}
		}
		byFile[f][k] = v
	}
	fresh := len(s.Text) == 0
	for _, f := range confFiles {
		text, loaded := s.Text[f]
		switch {
		case loaded:
			text = updateConfigText(text, byFile[f])
		case fresh || len(byFile[f]) > 0:
			all := map[string]string{}
			for k, v := range MergeValues(s.All, ch) {
				if KeyFile(k) == f && confKnown(k) {
					all[k] = v
				}
			}
			text = DefaultConfigText(f, all)
			if !fresh {
				out.Notes = append(out.Notes, f+" wasn't loaded, so it's made from the defaults with your changes. Load your own to keep what's in it.")
			}
		default:
			out.Notes = append(out.Notes, f+" wasn't loaded and nothing in it changed, so it isn't included.")
			continue
		}
		out.Files = append(out.Files, confFile{Name: f, Text: text})
	}
	out.Files = append(out.Files, confFile{Name: "docker-compose.yml", Text: ComposeText(MergeValues(s.All, ch))})
	return out
}

// Docker Compose ------------------------------------------------------------

// composeSkip are settings the Compose file never carries: Docker's own
// place for logs (/data/<profile>), the secrets, and what the file writes
// itself.
var composeSkip = map[string]bool{"LOG_DIR": true, "TIMEZONE": true, "WEB_PORT": true, "WEB_REDIRECT_PORT": true, "WEB_USER": true, "WEB_NO_LOGIN": true, "WEB_TLS": true, "WEB_FIREWALL": true, VersionKey: true,
	// A container can't update itself: the host does it (docs/automatic-updates.md).
	"UPDATE_AUTO": true, "UPDATE_WHEN": true, "UPDATE_SECURITY_NOW": true, "UPDATE_DELAY": true}

// composeHints are shown, commented out, when they're at their defaults.
var composeHints = []struct{ Key, Comment string }{
	{"WEB_SETTINGS", "Speed tests, Re-measure and a Settings page for anyone signed in. Settings\nsaves nothing: it shows the lines to copy into this file:"},
	{"UPDATE_CHECK", "Check for updates and warn about security fixes: asks GitHub for the latest\nrelease every six hours. It installs nothing:"},
	{"WEB_LOGIN_ATTEMPTS", ""},
	{"WEB_LOGIN_LOCKOUT", ""},
	{"WEB_SESSION_IDLE", ""},
	{"WEB_SESSION_REMEMBER", ""},
	{"WEB_TRUSTED_PROXY", "Behind HAProxy, nginx or another reverse proxy, its address, so the\nlockout locks out the visitor rather than the proxy:"},
	{"WEB_CERT", "Your own certificate instead of the self-signed one (mount it read-only):"},
	{"WEB_KEY", ""},
}

// composeExamples are commented examples when no other setting is changed.
var composeExamples = []string{"TARGETS", "GATEWAY", "HOP_COUNT", "KEEP_DAYS", "DISK_MIN_FREE", "METRICS"}

var composeExampleValues = map[string]string{"WEB_TRUSTED_PROXY": "192.168.1.2", "WEB_CERT": "/config/cert.pem", "WEB_KEY": "/config/key.pem", "METRICS": "on", "UPDATE_CHECK": "on"}

// composeQuote writes a value as a YAML double-quoted string that Compose
// leaves alone ($ would start a variable).
func composeQuote(v string) string {
	v = strings.ReplaceAll(cleanValue(v), `\`, `\\`)
	return `"` + strings.ReplaceAll(v, "$", "$$") + `"`
}

// ComposeText is the server edition's Docker Compose file with these
// settings. With the defaults it's the repo's docker-compose.yml (a test
// checks): `droptrace default-config compose` writes it.
func ComposeText(vals map[string]string) string {
	get := func(k string) string {
		if v, ok := vals[k]; ok {
			return v
		}
		return SettingDefault(k)
	}
	changed := func(k string) bool { v, ok := vals[k]; return ok && v != SettingDefault(k) }
	var b strings.Builder
	b.WriteString(composeHead)
	tz := strings.TrimSpace(get("TIMEZONE"))
	if tz == "" {
		tz = "Australia/Sydney"
	}
	b.WriteString("      # Your time zone, so timestamps match your clock.\n      TZ: " + composeQuote(tz) + "\n\n")

	port, redirect := strings.TrimSpace(get("WEB_PORT")), strings.TrimSpace(get("WEB_REDIRECT_PORT"))
	tls := strings.TrimSpace(get("WEB_TLS")) != "off"
	if port == "0" || port == "" { // the page is the point of the server edition
		port = map[bool]string{true: "443", false: "80"}[tls]
	}
	if tls {
		b.WriteString("      # The report page: HTTPS on " + port + ", with a self-signed certificate made on\n      # first start (kept in ./data)")
		if redirect != "0" {
			b.WriteString(". Port " + redirect + " only sends browsers on to it")
		}
		b.WriteString(".\n      # Change them if something on the host already uses them. For plain HTTP\n      # instead (not recommended): DT_WEB_TLS: \"off\" and DT_WEB_PORT: \"80\".\n")
	} else {
		b.WriteString("      # The report page, over plain HTTP on " + port + ": passwords and pages cross the\n      # network readable. DT_WEB_TLS: \"on\" serves HTTPS instead.\n      DT_WEB_TLS: \"off\"\n")
	}
	b.WriteString("      DT_WEB_PORT: " + composeQuote(port) + "\n")
	if tls {
		b.WriteString("      DT_WEB_REDIRECT_PORT: " + composeQuote(redirect) + "\n")
	}
	b.WriteString("\n")

	noLogin := strings.TrimSpace(get("WEB_NO_LOGIN")) == "yes"
	if noLogin {
		b.WriteString("      # No login: anyone who can reach the page sees it (your public IP, router\n      # and route), and its reports leave your service details out.\n      DT_WEB_NO_LOGIN: \"yes\"\n")
	} else {
		user := strings.TrimSpace(get("WEB_USER"))
		if user == "" {
			user = "droptrace"
		}
		b.WriteString("      # The page's login. The password must be given (step 3 above); wrong\n      # ones lock that address out (" + get("WEB_LOGIN_ATTEMPTS") + " tries, then " + get("WEB_LOGIN_LOCKOUT") + ").\n")
		b.WriteString("      DT_WEB_USER: " + composeQuote(user) + "\n")
		b.WriteString("      DT_WEB_PASSWORD: \"${DROPTRACE_PASSWORD:?set DROPTRACE_PASSWORD (see the top of this file)}\"\n")
		b.WriteString("      # Two-step sign-in: `docker exec -it droptrace droptrace web-mfa setup --print`\n      # gives two lines for .env; then here:\n")
		b.WriteString("      # DT_WEB_TOTP_SECRET: \"${DROPTRACE_TOTP_SECRET}\"\n      # DT_WEB_RECOVERY_CODES: \"${DROPTRACE_RECOVERY_CODES}\"\n")
	}
	done := map[string]bool{}
	for _, h := range composeHints {
		done[h.Key] = true
		if h.Comment != "" {
			for _, l := range strings.Split(h.Comment, "\n") {
				b.WriteString("      # " + l + "\n")
			}
		}
		if changed(h.Key) {
			b.WriteString("      DT_" + h.Key + ": " + composeQuote(vals[h.Key]) + "\n")
		} else {
			ex := composeExampleValues[h.Key]
			if ex == "" {
				ex = SettingDefault(h.Key)
			}
			b.WriteString("      # DT_" + h.Key + ": " + composeQuote(ex) + "\n")
		}
	}

	var own []string
	for _, d := range SettingDefs {
		if !done[d.Key] && !composeSkip[d.Key] && !IsSecretKey(d.Key) && changed(d.Key) {
			own = append(own, d.Key)
		}
	}
	var rules []string
	for k := range vals {
		if (IsEventKey(k) || (IsAlertKey(k) && !IsSecretKey(k))) && !HasDefault(k) && strings.TrimSpace(vals[k]) != "" {
			rules = append(rules, k)
		}
	}
	sortOwnKeys(rules)
	own = append(own, rules...)
	b.WriteString("\n      # Any setting in droptrace.conf works here as DT_<SETTING>.")
	if len(own) == 0 {
		b.WriteString(" Some common ones:\n")
		for _, k := range composeExamples {
			ex := composeExampleValues[k]
			if ex == "" {
				ex = SettingDefault(k)
			}
			b.WriteString("      # DT_" + k + ": " + composeQuote(ex) + "\n")
		}
	} else {
		b.WriteString(" Yours:\n")
		for _, k := range own {
			b.WriteString("      DT_" + k + ": " + composeQuote(vals[k]) + "\n")
		}
	}
	// An alert channel's URL, token or password is a secret: like the
	// web page's password, it goes in .env.
	b.WriteString("      # An alert channel's secret (ALERT_1_URL, ALERT_1_TOKEN or ALERT_1_PASSWORD)\n      # goes in .env beside this file, as a line like\n      # DROPTRACE_ALERT_1_URL='https://ntfy.sh/your-secret-topic', and here as:\n      # DT_ALERT_1_URL: \"${DROPTRACE_ALERT_1_URL}\"\n")
	for n := 1; n <= MaxAlertChannels; n++ {
		if n == 1 && strings.TrimSpace(vals[AlertKey(n, "TYPE")]) == "" {
			continue
		}
		switch t := strings.TrimSpace(vals[AlertKey(n, "TYPE")]); {
		case t == "email" && strings.TrimSpace(vals[AlertKey(n, "SMTP_USER")]) != "":
			b.WriteString(fmt.Sprintf("      # DT_ALERT_%d_PASSWORD: \"${DROPTRACE_ALERT_%d_PASSWORD}\"\n", n, n))
		case t != "" && t != "email":
			b.WriteString(fmt.Sprintf("      # DT_ALERT_%d_URL: \"${DROPTRACE_ALERT_%d_URL}\"\n", n, n))
		}
	}
	return b.String()
}

const composeHead = `# DropTrace (server edition) with Docker Compose.
#
#   1. Copy this file to a folder on the machine that will run it.
#   2. Change the settings below if you want to (or make this file again with
#      the Configurator: https://paultizzone.github.io/DropTrace/configurator/).
#   3. Start it with a password for the web page (user name: DT_WEB_USER below):
#        read -rsp 'Password for the web page: ' p && printf "DROPTRACE_PASSWORD='%s'\n" "$p" > .env && chmod 600 .env && unset p
#        docker compose up -d
#      That saves it in .env beside this file, never on a command line.
#   4. Open the report:     https://<this machine's IP>/   (your browser warns
#      about the self-signed certificate once; see docs/server.md#https)
#
# Update:   docker compose pull && docker compose up -d
# Status:   docker exec droptrace droptrace status

services:
  droptrace:
    image: ghcr.io/paultizzone/droptrace:latest
    container_name: droptrace
    restart: unless-stopped

    # Host networking is needed: it lets the container see your real router and
    # the real route to the internet. With Docker's default (bridge) networking,
    # it would find Docker's internal gateway instead of your router, every
    # traceroute would get an extra hop, and the verdicts would be wrong.
    # (Because of this there's no "ports:" section: the page uses the host's port.)
    network_mode: host

    # Locked down: every capability dropped except raw sockets (pings and
    # traceroutes) and binding ports below 1024 (the page on 443 and 80), no
    # way to gain more, and a read-only filesystem apart from ./data.
    cap_drop:
      - ALL
    cap_add:
      - NET_RAW
      - NET_BIND_SERVICE
    security_opt:
      - no-new-privileges:true
    read_only: true
    tmpfs:
      - /tmp:mode=1777

    # To run as a user of your own instead of the container's root
    # (docs/docker.md#running-as-another-user), uncomment "user:" with its
    # user and group IDs, give it ./data (sudo chown -R 1000:1000 data), and
    # move the page's ports below to 1024 or above (8443, and 8080 for the
    # redirect): lower ones need root. It then pings and traces without NET_RAW,
    # through ping sockets, which the host must allow the group to use
    # (sysctl net.ipv4.ping_group_range; most systemd distros allow every group).
    # user: "1000:1000"

    # Limits, so a fault can't starve the host. 256m is enough for reports of
    # a month on a connection with hundreds of dropouts a day. For longer ones,
    # raise mem_limit (1g for three months): over it, the container is stopped
    # and starts again.
    mem_limit: 256m
    cpus: 1.0
    pids_limit: 200

    volumes:
      # Logs and report data, a folder for each profile (./data/default/).
      # Keep this so history survives updates.
      - ./data:/data
      # Optional: config files instead of (or as well as) the settings below,
      # a folder for each profile (./config/profiles/default/droptrace.conf).
      # - ./config:/config:ro

    environment:
      # The profile: "default" unless set. Another profile runs as another
      # container with the same two folders (see docs/docker.md#profiles).
      # DT_PROFILE: "default"

`
