// SPDX-License-Identifier: GPL-3.0-or-later

// Droptrace logs internet dropouts as evidence an ISP will accept. This
// package is the command line: it reads the command and runs it with the
// packages beside it, lowest first: about, human, platform, netprobe,
// config, logstore, system, update, analyser, engine, web, backend and
// window (docs/building.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // so TIMEZONE works with IANA names on every Windows version

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/backend"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// version, defaultCommand and packaging are set by the build (-ldflags "-X
// main.version=... -X main.defaultCommand=tray", and -X main.packaging=docker
// in the Dockerfile) and handed on before anything runs.
var (
	version        = "dev"
	defaultCommand = ""
	packaging      = ""
)

func init() {
	about.Version, about.DefaultCommand = version, defaultCommand
	platform.Packaging = packaging
}

// previewCommand exists only in test builds (-tags preview): see preview.go.
var previewCommand func(cfgPath string, opts []string) int

func usage() {
	fmt.Printf(`%s %s (%s) - logs internet dropouts as evidence for your ISP

Usage: %s <command> [options]

  run                 Run the monitor in the foreground (Ctrl+C stops it). The
                      service does the same thing in the background.
%s  status              Is it running, and what's the connection doing right now.
  check               Check the config and show every setting and where it came from.
  profile [list | new NAME | use NAME | rename OLD NEW | delete NAME]
                      Profiles: separate settings and logs for different tests.
                      One is active at a time; "default" always exists. Changing
                      them needs root/administrator. See: %s profile help
  setup [--yes]       Measure the connection (5 minutes) and save it as the baseline
                      the "auto" latency limits use (as root/administrator). Shows
                      the old and new numbers and asks first, unless --yes.
  speedtest [--quick] [--json] [--no-save]
                      Test download and upload speed with Cloudflare. Uses up
                      to 250 MB (--quick: 50 MB). Saved to the logs and the
                      report unless --no-save (as root/administrator).
  diagnostics [list | add | edit N | upgrade N | delete N]
                      Your own record of steps tried, conditions and notes (the
                      Diagnostics tab), shown on the fault report as your
                      account. Changes go through the service. See:
                      %s diagnostics help
  export pdf|zip|csv|txt|log|hits|viewer [--days N | --from WHEN [--to WHEN]] [--out FILE]
                      Make what the Export page makes: the ISP fault report (pdf),
                      the evidence pack (zip), a table as CSV (--table incidents,
                      events, minutes or speedtests), the text summary, the log,
                      the raw log's failures (hits), or a DropTrace Viewer
                      export (viewer) to open elsewhere.
                      The last 7 days unless --days or --from (a day, or
                      "YYYY-MM-DD HH:MM" in the logs' time zone); --out - prints it.
                      A Viewer export also takes --all (every day on record) and
                      --all-profiles (one per profile with logs, in the folder
                      --out names, or this one).
  viewer [FILE] [--browser]
                      Open a Viewer export, evidence ZIP or folder of logs from
                      another computer in a read-only dashboard.
  configurator [--no-open | --out FOLDER]
                      Make config files and a Docker Compose file in your browser,
                      with this version's Settings page, to copy onto a machine.
                      Changes nothing here. --out saves the page to host yourself.
  import FILE [--name NAME]
                      Make a new profile from a Viewer export: its settings and
                      logs, named after the computer it came from (or NAME).
                      Root/administrator. Moves the history to this computer.
  collect [--days N] [--out FILE.zip]
                      Save the last N days (default 7) as a ZIP: PDF report,
                      tables and logs. The same as the ZIP export on the dashboard.
  cert [show | renew] The web page's HTTPS certificate: show it, or make a new
                      self-signed one (as root/administrator; then restart).
  web-password [--stdin] [--print]
                      Set the web page's password (asks for it twice; saved only
                      as a hash). --print just prints the hash.
  web-mfa [setup | recovery-codes | off] [--print]
                      Two-step sign-in for the web page: whether it's on; set it
                      up (shows the secret for the authenticator app, then the
                      recovery codes); make new recovery codes; or turn it off
                      (for a lost phone). As root/administrator. --print saves
                      nothing and prints the values for Docker's .env file.
  cleanup             Run log cleanup now (it also runs by itself).
  test-alert [N]      Send a test alert through alert channel N, or every one
                      that's on (as root/administrator: secrets.conf).
  healthcheck         Exit 0 if the monitor is running and recording.
  default-config [events|report|secrets|compose] [--out FILE]
                      Print (or save) droptrace.conf, events.conf, report.conf
                      or secrets.conf with every setting and its default, or
                      the Docker Compose file.
  version             Show the version and edition.

Options for every command:
  --profile NAME      Use this profile's settings and logs (default: the active
                      profile, now %s).
  --config FILE       Use this droptrace.conf instead of a profile's (no
                      profiles). events.conf, report.conf and secrets.conf are
                      read from the same folder.

Every setting can also come from an environment variable named DT_<KEY>.
More: https://github.com/PaulTizzone/droptrace
`, about.Name, about.Version, about.Edition(), about.Name, platformUsage, about.Name, about.Name, config.ActiveProfile())
}

// pkexecCommands are what the desktop app runs as root through pkexec. The
// polkit policy covers the whole program, so when it's started that way it
// does only these, and only on a profile's config in the system's config
// folder: a program running as the person can't use the admin prompt to do
// anything else as root (write other files, read another config).
var pkexecCommands = map[string]bool{"apply-config": true, "service-control": true, "cleanup": true, "save-baseline": true, "keep-baseline": true, "save-diagnostics": true, "profile": true, "test-alert": true, "update": true, "logs-access": true}

func pkexecAllowed(cfgPath string, rest []string) error {
	if len(rest) == 0 || !pkexecCommands[rest[0]] {
		return errors.New("through pkexec, only the desktop app's own admin commands can be run")
	}
	if rest[0] == "profile" && (len(rest) < 2 || !map[string]bool{"new": true, "use": true, "rename": true, "delete": true}[rest[1]]) &&
		!(len(rest) >= 3 && rest[1] == "network" && rest[2] == "add") {
		return errors.New("through pkexec, only profile new, use, rename, delete and network add can be run")
	}
	if rest[0] == "logs-access" && len(rest) != 1 {
		return errors.New("through pkexec, logs-access takes nothing: it gives the account asking access")
	}
	if rest[0] == "update" && (len(rest) != 2 || rest[1] != "--yes") {
		return errors.New("through pkexec, update runs only as update --yes (the desktop app has asked)")
	}
	if config.ProfileOf(cfgPath) == "" || filepath.Base(cfgPath) != "droptrace.conf" {
		return fmt.Errorf("through pkexec, the config must be a profile's droptrace.conf in %s", config.ProfilesRoot(config.ConfigRoot()))
	}
	return nil
}

// exitAfter ends a command, first giving the service back any log files it
// made as root (Linux; see fixServiceOwnership).
func exitAfter(code int) {
	system.FixServiceOwnership()
	os.Exit(code)
}

// cmdDefaultConfig prints or saves one of the default config files. --out
// writes the file directly: PowerShell's > would save it as UTF-16.
func cmdDefaultConfig(opts []string) int {
	file, out := config.FileCore, ""
	for i := 0; i < len(opts); i++ {
		switch o := opts[i]; {
		case o == "--out" && i+1 < len(opts):
			out = opts[i+1]
			i++
		case o == "core" || o == "droptrace" || o == config.FileCore:
			file = config.FileCore
		case o == "events" || o == config.FileEvents:
			file = config.FileEvents
		case o == "report" || o == config.FileReport:
			file = config.FileReport
		case o == "secrets" || o == config.FileSecrets:
			file = config.FileSecrets
		case o == "compose" || o == "docker-compose.yml":
			file = "docker-compose.yml"
		default:
			fmt.Fprintf(os.Stderr, "%s: default-config takes events, report, secrets, compose and --out FILE (got %q)\n", about.Name, o)
			return 1
		}
	}
	text := config.DefaultConfigText(file, nil)
	if file == "docker-compose.yml" {
		text = config.ComposeText(nil) // the server's Docker Compose file (config/configurator.go)
	}
	if out == "" {
		fmt.Print(text)
		return 0
	}
	if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, about.Name+":", err)
		return 1
	}
	return 0
}

func mustConfig(path string) *config.Config {
	cfg, warnings, err := config.LoadConfig(path)
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning: "+w)
	}
	if err != nil {
		platform.Die("the settings have problems:\n%s", human.Indent(err.Error()))
	}
	config.ApplyTimezone(cfg)
	return cfg
}

// utcWarning is the warning when the logs and reports will be in UTC only
// because nothing chose a zone (#41), with how to set one here; or "".
func utcWarning(cfg *config.Config) string {
	if cfg == nil || !config.DefaultsToUTC(cfg) {
		return ""
	}
	how := "sudo " + about.Name + " set TIMEZONE=Australia/Sydney (it restarts the service)"
	switch {
	case platform.Docker():
		how = "set TZ for the container, e.g. TZ: \"Australia/Sydney\" in docker-compose.yml, then docker compose up -d"
	case runtime.GOOS == "windows":
		how = about.Name + " set TIMEZONE=Australia/Sydney in a terminal run as administrator (it restarts the service)"
	case platform.UserMode() || config.CfgExplicit:
		how = about.Name + " set TIMEZONE=Australia/Sydney"
	}
	return config.UTCZoneWarning(how)
}

func cmdRun(cfgPath string) {
	cfg := mustConfig(cfgPath)
	r, err := backend.StartMonitor(cfg)
	if err != nil {
		platform.Die("%v", err)
	}
	fmt.Printf("%s %s: logging to %s (Ctrl+C stops it)\n", about.Name, about.Version, cfg.LogDir)
	if w := utcWarning(cfg); w != "" {
		fmt.Println("WARNING: " + w)
	}
	if w := runWarning(); w != "" {
		fmt.Println("WARNING: " + w)
		r.Store.System(time.Now(), "WARNING "+w)
	}
	if old := config.OldDockerFiles(); len(old) > 0 {
		w := "files from before Docker had profiles aren't read: " + strings.Join(old, ", ") +
			". Move them to /config/profiles/" + config.DefaultProfile + "/ and /data/" + config.DefaultProfile + "/ (docs/docker.md#profiles)."
		fmt.Println("WARNING: " + w)
		r.Store.System(time.Now(), "WARNING "+w)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM) // SIGTERM: systemd, Docker
	<-sig
	fmt.Println("\nstopping...")
	r.Stop()
}

func cmdStatus(cfgPath string) int {
	cfg := mustConfig(cfgPath)
	state := platform.ServiceStateText()
	fmt.Printf("Service:   %s\n", state)
	if cfg.AutoUpdate.On() {
		if ok, why := update.AutoAvailable(); !ok {
			fmt.Printf("Updates:   %s\n", why)
		} else if config.IsActiveConfig(cfgPath) {
			fmt.Printf("Updates:   %s\n", update.AutoText(cfg.AutoUpdate, update.ReadAutoState(), about.Version, time.Now()))
		}
	}
	st, fresh := engine.ReadStatus(cfg.LogDir)
	if st == nil || !fresh {
		if st != nil && st.Asleep {
			fmt.Println("Monitor:   paused while the computer was asleep")
		} else if _, err := os.Stat(engine.StatusPath(cfg.LogDir)); os.IsPermission(err) || (err == nil && !platform.Readable(engine.StatusPath(cfg.LogDir))) {
			if runtime.GOOS == "windows" {
				fmt.Println("Monitor:   can't read its status: only administrators can (LOGS_READABLE_BY is admins); run this as administrator")
			} else {
				fmt.Printf("Monitor:   can't read its status: only root and the %s group can (sudo %s status)\n", platform.LogGroupName, about.Name)
			}
		} else {
			fmt.Println("Monitor:   not recording right now (no recent status from the service)")
		}
		if state == "not installed" {
			return 2
		}
		return 1
	}
	fmt.Printf("Monitor:   running for %s (version %s)\n", human.Dur(time.Duration(st.UptimeSec)*time.Second), st.Version)
	conn := "UP"
	if st.Internet.Down {
		conn = "DOWN since " + time.Unix(st.Internet.Since, 0).Format("15:04:05")
	} else if st.Waking {
		conn = "waiting for the network after waking up"
	}
	fmt.Printf("Internet:  %s\n", conn)
	for _, p := range st.Probes {
		state := "ok"
		if !p.OK {
			state = "no reply"
		}
		rtt := ""
		if p.OK {
			rtt = human.Ms(p.RTT) + " ms"
		}
		name := p.Name
		if p.Kind == "lan" { // a label alone wouldn't say it's a LAN address
			name = "LAN " + p.IP
			if p.Label != "" {
				name += " (" + p.Label + ")"
			}
		}
		fmt.Printf("  %-34s %-9s %s\n", name, state, rtt)
	}
	if st.Wifi != nil {
		w := "disconnected"
		if st.Wifi.Connected {
			w = fmt.Sprintf("%s, signal %d%%", st.Wifi.SSID, st.Wifi.Quality)
		}
		fmt.Printf("Wi-Fi:     %s (%s)\n", w, st.Wifi.Adapter)
	}
	store := &logstore.Store{Dir: cfg.LogDir}
	now := time.Now()
	rep := analyser.BuildReport(cfg, store, human.StartOfDay(now), now, engine.StatusLive{Snap: st})
	fmt.Printf("Today:     %s, %s down\n", human.Plural("dropout", rep.Totals.Dropouts), human.Dur(time.Duration(rep.Totals.DownSec)*time.Second))
	for _, u := range rep.Unread {
		fmt.Printf("           %s\n", u.Text)
	}
	if st.PublicIP != "" {
		fmt.Printf("Public IP: %s\n", st.PublicIP)
	}
	if st.Remeasure != nil {
		fmt.Printf("Baseline:  %s\n", st.Remeasure.Text)
	}
	if st.Clock == 0 {
		fmt.Printf("Clock:     NOT synchronised (%s)\n", st.ClockWhy)
	} else if st.Clock == -1 && st.ClockWhy != "" {
		fmt.Printf("Clock:     unknown (%s)\n", st.ClockWhy)
	}
	if st.Analyser != "" {
		fmt.Printf("Analyser:  STOPPED: %s\n", st.Analyser)
	}
	if w := utcWarning(cfg); w != "" {
		fmt.Printf("Time zone: UTC: %s\n", w)
	}
	return 0
}

// editionHere is the edition, with the packaging or mode that limits what
// it can use: "cli, Docker", "gui, user mode".
func editionHere() string {
	e := about.Edition()
	switch {
	case platform.Docker():
		e += ", Docker"
	case platform.UserMode():
		e += ", user mode"
	}
	if config.CfgExplicit {
		e += ", --config"
	}
	return e
}

func cmdCheck(cfgPath string) int {
	cfg, warnings, err := config.LoadConfig(cfgPath)
	if cfg != nil {
		if len(cfg.Files) == 0 {
			fmt.Printf("Config: no config files in %s (defaults and environment only)\n\n", filepath.Dir(cfgPath))
		} else {
			fmt.Printf("Config: %s\n\n", strings.Join(cfg.Files, ", "))
		}
		if cfg.Profile != "" {
			note := ""
			if a := config.ActiveProfile(); a != cfg.Profile {
				note = " (not monitored: the active profile is " + a + ")"
			}
			fmt.Printf("Profile: %s%s\n", cfg.Profile, note)
		}
		fmt.Printf("Logs: %s\n\n", cfg.LogDir)
		fmt.Print(cfg.Describe())
		fmt.Println()
		on := 0
		for _, r := range cfg.Rules {
			if !r.Off() {
				on++
			}
		}
		d, _ := cfg.Rule("EVENT_DROPOUT")
		fmt.Printf("Pinging every %s (timeout %s). %d of %d event rules on; the internet counts as down after %s.\n",
			human.Secs(cfg.PingEvery), human.Secs(cfg.PingTimeout), on, len(cfg.Rules), d.Cond.String())
		fmt.Printf("Latency: high %s, severe %s. Jitter: high %s. Alerts: notifications %s and up, %s.\n\n",
			config.LatencyText(cfg.LatencyHigh, config.FallbackLatencyHigh), config.LatencyText(cfg.LatencySevere, config.FallbackLatencySevere),
			config.LatencyText(cfg.JitterHigh, config.FallbackJitterHigh),
			cfg.NotifySeverity, alertChannelsText(cfg))
		switch bl, err := analyser.LoadBaseline(cfg.LogDir); {
		case bl != nil:
			fmt.Println("Baseline (\"auto\" latency and jitter limits come from it; \"droptrace setup\" measures again):")
			fmt.Println(bl.Describe() + bl.HistoryText())
			if st, fresh := engine.ReadStatus(cfg.LogDir); fresh && st.Remeasure != nil {
				fmt.Printf("%s\n\n", st.Remeasure.Text)
			}
		case err != nil && !os.IsNotExist(err):
			fmt.Printf("Baseline: %v\n\n", err)
		case cfg.DynamicSetup:
			fmt.Println("Baseline: not measured yet. The monitor measures the connection over its first healthy few minutes (250 pings per target: about 5 minutes at 1 s pings).")
			fmt.Println()
		default:
			fmt.Println("Baseline: none (DYNAMIC_SETUP is off; \"droptrace setup\" measures it by hand).")
			fmt.Println()
		}
	}
	for _, w := range warnings {
		fmt.Println("warning: " + w)
	}
	if w := utcWarning(cfg); w != "" {
		fmt.Println("warning: " + w)
	}
	if cfg != nil && cfg.AutoUpdate.On() {
		if ok, why := update.AutoAvailable(); !ok {
			fmt.Println("warning: UPDATE_AUTO is " + cfg.AutoUpdate.Mode + ", but nothing will be installed by itself. " + why)
		} else if config.IsActiveConfig(cfgPath) {
			config.ApplyTimezone(cfg)
			fmt.Println("Automatic updates: " + update.AutoText(cfg.AutoUpdate, update.ReadAutoState(), about.Version, time.Now()) + "\n")
		}
	}
	if cfg != nil && cfg.SpeedLibre && strings.HasPrefix(strings.ToLower(cfg.SpeedServer), "http://") {
		fmt.Println("warning: SPEEDTEST_SERVER uses plain http://, so anything on the way could change a speed test's result. Use https:// if the server has it.")
	}
	if err != nil {
		fmt.Printf("Problems:\n%s\n", human.Indent(err.Error()))
		return 1
	}
	ok := true
	p, perr := netprobe.NewPinger(cfg.Interface, false)
	if perr != nil {
		fmt.Println("✗ Ping:", perr)
		ok = false
	} else {
		r, got, _ := p.Probe(cfg.Targets[0].IP, 0, 2*time.Second)
		if got && r.Kind == netprobe.KindEcho {
			fmt.Printf("✓ Ping works (%s answered in %s ms)\n", cfg.Targets[0].Name(), human.Ms(float64(r.RTT.Microseconds())/1000))
		} else {
			fmt.Printf("! Ping is available, but %s didn't answer just now\n", cfg.Targets[0].Name())
		}
	}
	if cfg.Gateway == "auto" {
		if gw := netprobe.DefaultGateway(cfg.Interface); gw != nil {
			fmt.Println("✓ Router found:", gw)
		} else {
			fmt.Println("! No default gateway found, so router monitoring will wait until there is one")
		}
	}
	if perr == nil {
		checkLanAddrs(cfg, p)
		p.Close()
	}
	switch {
	case cfg.IPv6 == "off":
		fmt.Println("- IPv6 testing is off")
	case netprobe.HasGlobalIPv6():
		fmt.Println("✓ This machine has a public IPv6 address, so IPv6 will be tested")
	case cfg.IPv6 == "on":
		fmt.Println("! IPV6 is on but this machine has no public IPv6 address; IPv6 will show as down")
	default:
		fmt.Println("- No public IPv6 address, so IPv6 won't be tested (IPV6=auto)")
	}
	if fi, err := os.Stat(cfg.LogDir); err == nil && fi.IsDir() {
		free, total, _ := platform.DiskSpace(cfg.LogDir)
		fmt.Printf("✓ Log folder %s (%s free of %s)\n", cfg.LogDir, human.Bytes(free), human.Bytes(total))
		if p := system.LogDirProblem(cfg); p != "" {
			fmt.Println("! " + p)
		}
	} else {
		fmt.Printf("- Log folder %s will be created when it starts\n", cfg.LogDir)
	}
	if p := shortcutProblem(); p != "" {
		fmt.Println("! " + p)
	}
	if cfg.LogsAdminOnly && system.TrayAutostarts() {
		fmt.Println("! LOGS_READABLE_BY is admins, but the tray app starts at sign-in: it can't show anything to users who aren't administrators (on Windows, install with TRAY=0)")
	}
	if web.WebNeedsLogin(cfg) {
		what := "no login"
		if cfg.WebUser != "" {
			what = "WEB_USER but no password"
		}
		fmt.Printf("! WEB_PORT is %d but the web page has %s, so it won't start. Set the login with `%s web-password --user NAME`, or WEB_NO_LOGIN=yes\n", cfg.WebPort, what, about.Name)
	} else if cfg.WebPort != 0 {
		login := "no login (WEB_NO_LOGIN=yes: anyone on the network can see it)"
		if cfg.WebHasLogin() {
			login = "a login"
			if cfg.LoginAttempts > 0 && cfg.LoginLockout > 0 {
				login += fmt.Sprintf(", locked out for %s after %d wrong tries", human.Dur(cfg.LoginLockout), cfg.LoginAttempts)
			}
		}
		fmt.Printf("✓ Web page on %s, with %s\n", web.WebPageURL(cfg), login)
		if !cfg.WebTLS {
			fmt.Println("! The web page is plain HTTP (WEB_TLS off): logins and pages cross the network readable")
		} else if s, err := system.CertSummary(cfg); err == nil {
			fmt.Println("  " + strings.ReplaceAll(s, "\n", "\n  "))
		} else {
			fmt.Printf("- No certificate yet: the service makes a self-signed one when it starts (or run \"%s cert renew\")\n", about.Name)
		}
	}
	checkOokla(cfg)
	checkAlerts(cfg)
	// The config is shared by every edition: say which of its settings this
	// one skips (they're kept, for a swap back).
	if keys := cfg.Unused(); len(keys) > 0 {
		unused := config.UnusedKeys()
		fmt.Printf("- Set, but not used here (%s), and kept for the editions that use them:\n", editionHere())
		for _, k := range keys {
			fmt.Printf("    %-19s %s\n", k, unused[k])
		}
	}
	if ok {
		fmt.Println("\nSettings are OK.")
		return 0
	}
	return 1
}

// checkOokla says whether Ookla's Speedtest CLI was found, and its version
// (#54), while SPEEDTEST_OOKLA turns it on (#60).
func checkOokla(cfg *config.Config) {
	if !cfg.SpeedOokla {
		fmt.Println("- Ookla's Speedtest CLI is off (SPEEDTEST_OOKLA): an optional third speed test provider")
		return
	}
	switch o := engine.FindOokla(context.Background()); {
	case o.Problem == "" && cfg.OoklaAccept:
		fmt.Printf("✓ Ookla's Speedtest CLI %s at %s; SPEEDTEST_OOKLA_ACCEPT passes on your acceptance of Ookla's terms\n", o.Version, o.Path)
	case o.Problem == "":
		fmt.Printf("✓ Ookla's Speedtest CLI %s at %s; SPEEDTEST_OOKLA_ACCEPT is off, so the service's tests (the dashboard's and the desktop app's) won't run until you accept Ookla's terms there\n", o.Version, o.Path)
	case o.Install != "":
		fmt.Printf("! SPEEDTEST_OOKLA is on: %s. %s\n", o.Problem, o.Install)
	case o.Guide != "":
		fmt.Printf("! %s. Install steps: %s\n", o.Problem, o.Guide)
	default:
		fmt.Println("! " + o.Problem)
	}
}

// installFlags turns the install options every platform shares into
// settings: --server turns the web page on (HTTPS on 443, unless a port is
// given or one is already set), --http makes it plain HTTP on 80 instead,
// --no-dynamic-setup skips measuring the connection. It returns the options
// it didn't use.
func installFlags(cfgPath string, opts []string, overrides map[string]string) []string {
	var rest []string
	server, plain := false, false
	for _, o := range opts {
		switch o {
		case "--server":
			server = true
		case "--http":
			server, plain = true, true
		case "--no-dynamic-setup":
			overrides["DYNAMIC_SETUP"] = "off"
		case "--firewall":
			overrides["WEB_FIREWALL"] = "on"
		default:
			rest = append(rest, o)
		}
	}
	given := func(key string) bool {
		if _, ok := overrides[key]; ok {
			return true
		}
		for _, o := range rest {
			k, _, _ := strings.Cut(strings.ToUpper(strings.TrimPrefix(o, "--")), "=")
			if strings.ReplaceAll(k, "-", "_") == key {
				return true
			}
		}
		return false
	}
	if server {
		cur, _, _ := config.FileValues(cfgPath)
		if plain && !given("WEB_TLS") {
			overrides["WEB_TLS"] = "off"
		}
		if !given("WEB_PORT") && (cur["WEB_PORT"] == "" || cur["WEB_PORT"] == "0") {
			overrides["WEB_PORT"] = "443"
			if plain {
				overrides["WEB_PORT"] = "80"
			}
		}
	}
	return rest
}

func parseDaysOut(opts []string, defDays int) (int, string) {
	days, out := defDays, ""
	for i := 0; i < len(opts); i++ {
		switch {
		case opts[i] == "--days" && i+1 < len(opts):
			d, err := strconv.Atoi(opts[i+1])
			if err != nil || d < 1 {
				platform.Die("--days needs a number of 1 or more")
			}
			days = d
			i++
		case opts[i] == "--out" && i+1 < len(opts):
			out = opts[i+1]
			i++
		default:
			platform.Die("unknown option %q", opts[i])
		}
	}
	return days, out
}

func cmdCollect(cfgPath string, opts []string) {
	cfg := mustConfig(cfgPath)
	days, out := parseDaysOut(opts, 7)
	store := &logstore.Store{Dir: cfg.LogDir} // reading only, so no admin rights needed
	to := time.Now()
	from := human.StartOfDay(to).AddDate(0, 0, -(days - 1))
	if out == "" {
		out = fmt.Sprintf("droptrace-report-%s-to-%s.zip", from.Format(human.DayFormat), to.Format(human.DayFormat))
	}
	var live analyser.LiveView
	if st, fresh := engine.ReadStatus(cfg.LogDir); fresh {
		live = engine.StatusLive{Snap: st}
	}
	rep := analyser.BuildReport(cfg, store, from, to, live)
	analyser.AddBeforeSince(cfg, store, rep, live)
	if err := human.WriteOutput(out, func(w io.Writer) error { return analyser.WriteZip(w, cfg, store, rep) }); err != nil {
		platform.Die("writing %s failed: %v", out, err)
	}
	fmt.Printf("Last %s: %s, %s down, uptime %.3f%%\n", human.Plural("day", days), human.Plural("dropout", rep.Totals.Dropouts),
		human.Dur(time.Duration(rep.Totals.DownSec)*time.Second), rep.Totals.UptimePct)
	for _, u := range rep.Unread {
		fmt.Println("  " + u.Text)
	}
	for _, e := range rep.Events {
		if e.Type == "dropout" {
			fmt.Printf("  %s  %-8s  %s\n", time.Unix(e.Start, 0).Format("2006-01-02 15:04:05"), human.Dur(time.Duration(e.Dur*float64(time.Second))), analyser.LayerNames[e.Layer])
		}
	}
	fmt.Println("Saved", out)
}

func cmdCleanup(cfgPath string) {
	cfg := mustConfig(cfgPath)
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		platform.Die("can't open LOG_DIR (run as administrator): %v", err)
	}
	defer store.Close()
	now := time.Now()
	store.CompressOld(now.Format(human.DayFormat))
	r := engine.RunCleanupPass(cfg, store, now)
	for _, l := range append(append([]string(nil), r.Log...), r.Other...) {
		fmt.Println(l)
		store.System(now, l)
	}
	if len(r.Deleted)+len(r.Other) == 0 {
		fmt.Println("Nothing needed deleting.")
	}
	fmt.Printf("Logs use %s. Disk: %s free of %s.\n", human.Bytes(r.LogBytes), human.Bytes(r.Free), human.Bytes(r.Total))
	if r.Warn != "" {
		fmt.Println("Warning:", r.Warn)
	}
}

// cmdTestAlert sends a test through alert channel N, or every one that's on.
func cmdTestAlert(cfgPath string, opts []string) {
	cfg := mustConfig(cfgPath)
	if cfg.SecretsHidden {
		platform.Die("only an administrator can read %s, where the alert channels' secrets are: run this as root / administrator", config.FileSecrets)
	}
	var list []int
	switch len(opts) {
	case 0:
		for _, a := range cfg.Alerts {
			list = append(list, a.N)
		}
		if len(list) == 0 {
			platform.Die("no alert channel is set up (Settings > Alerts, or ALERT_1_TYPE in %s)", config.FileEvents)
		}
	case 1:
		n, err := strconv.Atoi(opts[0])
		if err != nil {
			platform.Die("usage: test-alert [N], where N is a channel's number, 1 to %d", config.MaxAlertChannels)
		}
		list = []int{n}
	default:
		platform.Die("usage: test-alert [N]")
	}
	failed := false
	for _, n := range list {
		a, _ := config.ChannelFrom(n, config.ChannelValues(n, cfg.Raw))
		fmt.Printf("Sending a test alert through channel %d (%s)... ", n, a.Label())
		if err := analyser.TestChannel(n, cfg.Raw); err != nil {
			fmt.Println("it failed: " + err.Error())
			failed = true
			continue
		}
		fmt.Println("sent.")
	}
	if failed {
		os.Exit(1)
	}
}

// alertChannelsText sums up the alert channels for `status`.
func alertChannelsText(cfg *config.Config) string {
	if len(cfg.Alerts) == 0 {
		return "no alert channels"
	}
	var parts []string
	for _, a := range cfg.Alerts {
		parts = append(parts, fmt.Sprintf("%s %s and up", a.Title(), a.Min))
	}
	return strings.Join(parts, "; ")
}

// checkAlerts says what each alert channel does, and what's wrong with it:
// a missing secret, a webhook in plain http:// off the network, email
// without TLS.
func checkAlerts(cfg *config.Config) {
	for n := 1; n <= config.MaxAlertChannels; n++ {
		vals := config.ChannelValues(n, cfg.Raw)
		if strings.TrimSpace(vals[config.AlertKey(n, "TYPE")]) == "" {
			for k, v := range vals {
				if strings.TrimSpace(v) != "" && !config.IsSecretKey(k) {
					fmt.Printf("- Alert channel %d has settings but no %s, so it's off\n", n, config.AlertKey(n, "TYPE"))
					break
				}
			}
		}
	}
	for _, a := range cfg.Alerts {
		send := "each alert as it happens"
		if a.Send.Digest() {
			send = "a digest " + a.Send.String() + " (critical alerts straight away)"
		}
		to := ""
		switch {
		case a.IsEmail():
			to = fmt.Sprintf(" by email through %s:%d (%s)", a.SMTPHost, a.SMTPPort, map[string]string{"starttls": "STARTTLS", "tls": "TLS", "none": "plain text"}[a.SMTPTLS])
		case a.URL != "":
			to = " to " + config.RedactURL(a.URL)
		}
		fmt.Printf("✓ Alert %s: %s and up%s, %s\n", a.Title(), a.Min, to, send)
		if m := a.Missing(cfg.SecretsHidden); m != "" {
			fmt.Printf("! %s isn't set in %s, so channel %d sends nothing\n", m, config.FileSecrets, a.N)
		}
		if !a.IsEmail() && config.PlainHTTPOffLAN(a.URL) {
			fmt.Printf("! %s is plain http:// to a server outside your network: alerts (and the URL's secret) cross the internet unencrypted. Use https://\n", config.AlertKey(a.N, "URL"))
		}
		if a.IsEmail() && a.SMTPTLS == "none" {
			fmt.Printf("! Channel %d sends email in plain text: fine only on your own network (it's refused when the server's address isn't)\n", a.N)
		}
		if cfg.SecretsHidden {
			fmt.Printf("  (only an administrator can see whether channel %d's secrets are set)\n", a.N)
		}
	}
}

// checkLanAddrs pings each of LAN_ADDRESSES a few times. Routers vary in
// passing traffic to a modem's own address, so one that never answers is
// said plainly (#91).
func checkLanAddrs(cfg *config.Config, p *netprobe.Pinger) {
	var gw net.IP
	switch cfg.Gateway {
	case "auto":
		gw = netprobe.DefaultGateway(cfg.Interface)
	case "off":
	default:
		gw = net.ParseIP(cfg.Gateway)
	}
	for _, l := range cfg.LanAddrs {
		name := "LAN address " + l.Name()
		if gw != nil && l.IP.Equal(gw) {
			fmt.Printf("- %s is your router: it's pinged once, as the router\n", name)
			continue
		}
		answered := false
		for range 3 {
			if r, got, _ := p.Probe(l.IP, 0, time.Second); got && r.Kind == netprobe.KindEcho {
				fmt.Printf("✓ %s answered in %s ms\n", name, human.Ms(float64(r.RTT.Microseconds())/1000))
				answered = true
				break
			}
		}
		if !answered {
			fmt.Printf("! %s didn't answer 3 pings. Not every router passes traffic to a modem's own address (see Troubleshooting); until it answers reliably it plays no part in the verdicts\n", name)
		}
	}
}

func cmdHealthcheck(cfgPath string) int {
	cfg, _, err := config.LoadConfig(cfgPath)
	if err != nil {
		fmt.Println("config has problems")
		return 1
	}
	if _, fresh := engine.ReadStatus(cfg.LogDir); !fresh {
		fmt.Println("the service isn't recording (no recent status)")
		return 1
	}
	return 0
}

// withDefaultCommand puts the build's default command (the tray build's
// "tray") in front when it's given no command, or only its options: the
// autostart entry and the startup shortcut run `droptrace-gui --background`,
// the menu's Settings action `--settings`, the installer `--open`.
func withDefaultCommand(rest []string) []string {
	if about.DefaultCommand == "" {
		return rest
	}
	if len(rest) == 0 {
		return []string{about.DefaultCommand}
	}
	switch rest[0] {
	case "--version", "-v", "--help", "-h":
		return rest
	}
	if strings.HasPrefix(rest[0], "-") {
		return append([]string{about.DefaultCommand}, rest...)
	}
	return rest
}
