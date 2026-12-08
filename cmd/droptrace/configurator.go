package main

// The Configurator (docs/configurator.md): the Settings page on a web page of
// its own, run entirely in the browser by this program built for WebAssembly
// (configurator_js.go). It makes config files to copy onto a machine, and a
// Docker Compose file, with exactly the program's defaults, help text and
// checks. It never reads or writes secrets: no password, no webhook URL.
//
// Everything here works on text, never on files, so it runs (and is tested)
// on every platform.

import (
	"fmt"
	"sort"
	"strings"
)

const (
	modePrograms = "programs"
	modeScripts  = "scripts"
)

// confFiles is what each mode reads and writes.
var confFiles = map[string][]string{
	modePrograms: {fileCore, fileEvents, fileReport},
	modeScripts:  {fileScripts},
}

// confSession is one set of loaded files.
type confSession struct {
	Mode  string
	Text  map[string]string            // file -> its text, upgraded, for files that were loaded
	Vals  map[string]map[string]string // file -> its settings
	All   map[string]string            // every loaded setting together
	Notes []string                     // what loading did, for the person
}

// confPayload is what the page shows (a cut-down settingsPayload).
type confPayload struct {
	Mode       string              `json:"mode"`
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
}

// confOutput is the files the page hands back.
type confOutput struct {
	Files []confFile `json:"files"`
	Notes []string   `json:"notes"`
}

type confFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// confDefs is the settings a mode offers: the scripts' own list, or every
// program setting except the secrets.
func confDefs(mode string) []settingDef {
	if mode == modeScripts {
		return scriptsSettingDefs()
	}
	var out []settingDef
	for _, d := range settingDefs {
		if !isSecretKey(d.Key) {
			out = append(out, d)
		}
	}
	return out
}

func confDefault(mode, k string) string {
	for _, d := range confDefs(mode) {
		if d.Key == k {
			return d.Default
		}
	}
	return ""
}

func confKnown(mode, k string) bool {
	if mode == modePrograms {
		return isKnownKey(k) && !isSecretKey(k)
	}
	for _, d := range confDefs(mode) {
		if d.Key == k {
			return true
		}
	}
	return false
}

// confLoad reads the files given (name -> text; none for a fresh start).
// Old formats are upgraded as the program would; secrets are left out.
func confLoad(mode string, files map[string]string) (*confSession, error) {
	if _, ok := confFiles[mode]; !ok {
		return nil, fmt.Errorf("unknown mode %q", mode)
	}
	s := &confSession{Mode: mode, Text: map[string]string{}, Vals: map[string]map[string]string{}, All: map[string]string{}}
	for _, name := range sortedKeys(files) {
		if name == fileSecrets {
			s.Notes = append(s.Notes, fileSecrets+" was left out: the Configurator never reads or writes secrets. Set them on the machine (see the page's notes).")
			continue
		}
		wanted := false
		for _, f := range confFiles[mode] {
			wanted = wanted || f == name
		}
		if !wanted {
			return nil, fmt.Errorf("%s isn't one of this mode's files (%s)", name, strings.Join(confFiles[mode], ", "))
		}
		text := strings.ReplaceAll(decodeText([]byte(files[name])), "\r\n", "\n")
		switch n := fileFormat(text); {
		case n < 0:
			return nil, fmt.Errorf("%s: %s isn't a number", name, versionKey)
		case n > configVersion:
			return nil, fmt.Errorf("%s was written by a newer DropTrace (config format %d; this Configurator knows up to %d): use the Configurator for that version", name, n, configVersion)
		case n < configVersion:
			for i := n; i < configVersion; i++ {
				var more []string
				var err error
				if text, more, err = configSteps[i](name, text); err != nil {
					return nil, fmt.Errorf("upgrading %s: %v", name, err)
				}
				s.Notes = append(s.Notes, more...)
			}
			text = withFormat(text, configVersion)
			s.Notes = append(s.Notes, fmt.Sprintf("%s was from an older DropTrace: it comes back in config format %d.", name, configVersion))
		}
		vals, warns := parseConfigText(text)
		for _, w := range warns {
			s.Notes = append(s.Notes, name+": "+w)
		}
		// Secrets (and an old password in the clear) never pass through here.
		drop := map[string]string{}
		for k := range vals {
			if isSecretKey(k) || k == plainPasswordKey {
				drop[k] = dropKey
				delete(vals, k)
			}
		}
		if len(drop) > 0 {
			text = updateConfigText(text, drop)
			s.Notes = append(s.Notes, fmt.Sprintf("%s held %s, which the Configurator leaves out: it comes back without it, so set it again on the machine.", name, strings.Join(sortedKeys(drop), " and ")))
		}
		s.Text[name], s.Vals[name] = text, vals
		for k, v := range vals {
			if !confKnown(mode, k) {
				if k != versionKey {
					s.Notes = append(s.Notes, fmt.Sprintf("%s: %s isn't a setting this version knows; it's kept as it is.", name, k))
				}
				continue
			}
			s.All[k] = v
		}
	}
	return s, nil
}

// payload is what the page shows for this session.
func (s *confSession) payload() confPayload {
	p := confPayload{Mode: s.Mode, Loaded: sortedKeys(s.Text), Values: map[string]string{}, InFile: map[string]bool{}, Defaults: map[string]string{},
		Help: map[string]string{}, FileOf: map[string]string{}, Errors: map[string]string{}, Warnings: s.Notes,
		Severities: append([]string{"off"}, severityNames...), Rules: map[string]RuleInfo{}, Watches: watchKinds, Conditions: ruleConditions(),
		Secrets: map[string]string{}, Version: version, Files: map[string]string{}}
	if p.Loaded == nil {
		p.Loaded = []string{}
	}
	for _, f := range confFiles[s.Mode] {
		p.Files[f] = f
	}
	keys := []string{}
	for _, d := range confDefs(s.Mode) {
		keys = append(keys, d.Key)
		p.Defaults[d.Key] = d.Default
		p.Help[d.Key] = d.Help
	}
	if s.Mode == modePrograms {
		for _, k := range sortedKeys(s.All) {
			if !hasDefault(k) {
				keys = append(keys, k) // the person's own rules
			}
		}
	}
	for _, k := range keys {
		p.FileOf[k] = keyFile(k)
		if s.Mode == modeScripts {
			p.FileOf[k] = fileScripts
		}
		p.Values[k] = confDefault(s.Mode, k)
		if v, ok := s.All[k]; ok {
			p.Values[k], p.InFile[k] = v, true
		}
		if s.Mode == modePrograms && isEventKey(k) {
			p.Rules[k] = ruleInfo(k, p.Values[k])
		}
	}
	p.Errors = s.check(p.Values)
	return p
}

// changes is what differs from the loaded files (or the defaults).
func (s *confSession) changes(values map[string]string) map[string]string {
	ch := map[string]string{}
	for k, v := range values {
		if !confKnown(s.Mode, k) {
			continue
		}
		v = oneLine(v)
		cur, ok := s.All[k]
		if !ok {
			cur = confDefault(s.Mode, k)
		}
		if v != cur {
			ch[k] = v
		}
	}
	return ch
}

// check returns the problems with values, by key, with the program's own
// rules. The scripts' settings are checked as the programs check the same
// keys, plus the scripts' own limits.
func (s *confSession) check(values map[string]string) map[string]string {
	all := mergeValues(s.All, s.changes(values))
	if s.Mode == modePrograms {
		// The password is set on the machine, never here: with a user name,
		// it's taken to be there, as the desktop app does when it can't read
		// secrets.conf.
		if strings.TrimSpace(all["WEB_USER"]) != "" {
			all["WEB_PASSWORD_HASH"] = hiddenValue
		}
		if _, err := buildConfig(all, false); err != nil {
			return errorsByKey(err)
		}
		return map[string]string{}
	}
	vals := map[string]string{}
	for _, d := range confDefs(modeScripts) {
		vals[d.Key] = d.Default
	}
	for k, v := range all {
		vals[k] = v
	}
	errs := map[string]string{}
	check := map[string]string{}
	for k, v := range vals {
		if k != "TRACE_PROTOCOL" && k != "TARGETS" {
			check[k] = v
		}
	}
	// The scripts ping the last target, IPv4 or IPv6.
	if list := splitList(vals["TARGETS"]); len(list) == 0 {
		errs["TARGETS"] = "give a target to ping"
	} else if last := list[len(list)-1]; !validTarget(last, false) && !validTarget(last, true) {
		_, err := parseTargets(last, false)
		errs["TARGETS"] = strings.TrimPrefix(fmt.Sprint(err), "TARGETS: ")
	}
	if _, err := buildConfig(check, false); err != nil {
		for k, msg := range errorsByKey(err) {
			if _, ours := vals[k]; ours {
				errs[k] = msg
			}
		}
	}
	switch strings.TrimSpace(vals["TRACE_PROTOCOL"]) {
	case "icmp", "udp", "tcp":
	default:
		errs["TRACE_PROTOCOL"] = "must be icmp, udp or tcp"
	}
	every, e1 := parseFinite(strings.TrimSpace(vals["PING_EVERY"]))
	timeout, e2 := parseFinite(strings.TrimSpace(vals["PING_TIMEOUT"]))
	if e1 == nil && e2 == nil && timeout > every && errs["PING_TIMEOUT"] == "" {
		errs["PING_TIMEOUT"] = "can't be longer than PING_EVERY: the scripts send one ping at a time"
	}
	return errs
}

// output makes the files for values: each loaded file with only the changed
// lines rewritten, and any other file the changes need from the defaults
// (every file when nothing was loaded).
func (s *confSession) output(values map[string]string) confOutput {
	var out confOutput
	ch := s.changes(values)
	byFile := map[string]map[string]string{}
	for k, v := range ch {
		f := keyFile(k)
		if s.Mode == modeScripts {
			f = fileScripts
		}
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
	for _, f := range confFiles[s.Mode] {
		text, loaded := s.Text[f]
		switch {
		case loaded:
			text = updateConfigText(text, byFile[f])
		case fresh || len(byFile[f]) > 0:
			all := map[string]string{}
			for k, v := range mergeValues(s.All, ch) {
				if (s.Mode == modeScripts || keyFile(k) == f) && confKnown(s.Mode, k) {
					all[k] = v
				}
			}
			text = defaultConfigText(f, all)
			if !fresh {
				out.Notes = append(out.Notes, f+" wasn't loaded, so it's made from the defaults with your changes. Load your own to keep what's in it.")
			}
		default:
			out.Notes = append(out.Notes, f+" wasn't loaded and nothing in it changed, so it isn't included.")
			continue
		}
		out.Files = append(out.Files, confFile{Name: f, Text: text})
	}
	if s.Mode == modePrograms {
		out.Files = append(out.Files, confFile{Name: "docker-compose.yml", Text: composeText(mergeValues(s.All, ch))})
	}
	return out
}

func validTarget(t string, v6 bool) bool {
	_, err := parseTargets(t, v6)
	return err == nil
}

// Docker Compose ------------------------------------------------------------

// composeSkip are settings the Compose file never carries: Docker's own
// place for logs, the secrets, and what the file writes itself.
var composeSkip = map[string]bool{"LOG_DIR": true, "TIMEZONE": true, "WEB_PORT": true, "WEB_REDIRECT_PORT": true, "WEB_USER": true, "WEB_NO_LOGIN": true, "WEB_TLS": true, "WEB_FIREWALL": true, versionKey: true}

// composeHints are shown, commented out, when they're at their defaults.
var composeHints = []struct{ Key, Comment string }{
	{"WEB_LOGIN_ATTEMPTS", ""},
	{"WEB_LOGIN_LOCKOUT", ""},
	{"WEB_TRUSTED_PROXY", "Behind HAProxy, nginx or another reverse proxy, its address, so the\nlockout locks out the visitor rather than the proxy:"},
	{"WEB_CERT", "Your own certificate instead of the self-signed one (mount it read-only):"},
	{"WEB_KEY", ""},
}

// composeExamples are commented examples when no other setting is changed.
var composeExamples = []string{"TARGETS", "GATEWAY", "HOP_COUNT", "KEEP_DAYS", "DISK_MIN_FREE", "METRICS"}

var composeExampleValues = map[string]string{"WEB_TRUSTED_PROXY": "192.168.1.2", "WEB_CERT": "/config/cert.pem", "WEB_KEY": "/config/key.pem", "METRICS": "on"}

// composeQuote writes a value as a YAML double-quoted string that Compose
// leaves alone ($ would start a variable).
func composeQuote(v string) string {
	v = strings.ReplaceAll(cleanValue(v), `\`, `\\`)
	return `"` + strings.ReplaceAll(v, "$", "$$") + `"`
}

// composeText is the server edition's Docker Compose file with these
// settings. With the defaults it's the repo's docker-compose.yml (a test
// checks): `droptrace default-config compose` writes it.
func composeText(vals map[string]string) string {
	get := func(k string) string {
		if v, ok := vals[k]; ok {
			return v
		}
		return settingDefault(k)
	}
	changed := func(k string) bool { v, ok := vals[k]; return ok && v != settingDefault(k) }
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
				ex = settingDefault(h.Key)
			}
			b.WriteString("      # DT_" + h.Key + ": " + composeQuote(ex) + "\n")
		}
	}

	var own []string
	for _, d := range settingDefs {
		if !done[d.Key] && !composeSkip[d.Key] && !isSecretKey(d.Key) && changed(d.Key) {
			own = append(own, d.Key)
		}
	}
	var rules []string
	for k := range vals {
		if isEventKey(k) && !hasDefault(k) && strings.TrimSpace(vals[k]) != "" {
			rules = append(rules, k)
		}
	}
	sort.Strings(rules)
	own = append(own, rules...)
	b.WriteString("\n      # Any setting in droptrace.conf works here as DT_<SETTING>.")
	if len(own) == 0 {
		b.WriteString(" Some common ones:\n")
		for _, k := range composeExamples {
			ex := composeExampleValues[k]
			if ex == "" {
				ex = settingDefault(k)
			}
			b.WriteString("      # DT_" + k + ": " + composeQuote(ex) + "\n")
		}
	} else {
		b.WriteString(" Yours:\n")
		for _, k := range own {
			b.WriteString("      DT_" + k + ": " + composeQuote(vals[k]) + "\n")
		}
	}
	// The webhook's URL is a secret: like the password, it goes in .env.
	b.WriteString("      # Webhook alerts: put the URL in .env beside this file, as a line like\n      # DROPTRACE_WEBHOOK='https://ntfy.sh/your-secret-topic', and add:\n      # DT_WEBHOOK_URL: \"${DROPTRACE_WEBHOOK}\"\n")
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
      - /tmp

    # Limits, so a fault can't starve the host. They're generous; if a long
    # PDF or ZIP export ever fails, raise mem_limit.
    mem_limit: 256m
    cpus: 1.0
    pids_limit: 200

    volumes:
      # Logs and report data. Keep this so history survives updates.
      - ./data:/data
      # Optional: a config file instead of (or as well as) the settings below.
      # - ./droptrace.conf:/config/droptrace.conf:ro

    environment:
`
