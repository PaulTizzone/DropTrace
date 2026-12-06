package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // so TIMEZONE works with IANA names on every Windows version
)

var version = "dev" // set at build time

// previewCommand exists only in test builds (-tags preview): see preview.go.
var previewCommand func(cfgPath string, opts []string) int

// defaultCommand is what runs with no command given. The desktop app
// (droptrace-gui) sets it to "tray" at build time.
var defaultCommand = ""

// cfgExplicit is set when the settings come from a file outside the profiles
// folder (--config or DT_CONFIG): then there are no profiles to switch.
var cfgExplicit bool

const progName = "droptrace"

func usage() {
	fmt.Printf(`%s %s (%s) - logs internet dropouts as evidence for your ISP

Usage: %s <command> [options]

  run                 Run the monitor in the foreground (Ctrl+C stops it). The
                      service does the same thing in the background.
%s  status              Is it running, and what's the connection doing right now.
  check               Check the config and show every setting and where it came from.
  profile [list | new NAME | use NAME | rename OLD NEW | delete NAME]
                      Profiles: separate settings and logs for each network this
                      device is used on (a laptop at home, at work, ...). One is
                      active at a time; "default" always exists. Changing them
                      needs root/administrator. See: %s profile help
  setup [--yes]       Measure the connection (5 minutes) and save it as the baseline
                      the "auto" latency limits use (as root/administrator). Shows
                      the old and new numbers and asks first, unless --yes.
  speedtest [--quick] [--json] [--no-save]
                      Test download and upload speed with Cloudflare. Uses up
                      to 250 MB (--quick: 50 MB). Saved to the logs and the
                      report unless --no-save (as root/administrator).
  export pdf|zip|csv|txt|log|viewer [--days N | --from DATE [--to DATE]] [--out FILE]
                      Make what the Export page makes: the ISP fault report (pdf),
                      the evidence pack (zip), a table as CSV (--table incidents,
                      events, minutes or speedtests), the text summary, the log,
                      or a DropTrace Viewer export (viewer) to open elsewhere.
                      The last 7 days unless --days or --from; --out - prints it.
  viewer [FILE] [--browser]
                      Open a Viewer export, evidence ZIP or folder of logs from
                      another computer in a read-only dashboard.
  collect [--days N] [--out FILE.zip]
                      Save the last N days (default 7) as a ZIP: PDF report,
                      logs and data. The same as the ZIP export on the dashboard.
  cert [show | renew] The web page's HTTPS certificate: show it, or make a new
                      self-signed one (as root/administrator; then restart).
  web-password [--stdin] [--print]
                      Set the web page's password (asks for it twice; saved only
                      as a hash). --print just prints the hash.
  cleanup             Run log cleanup now (it also runs by itself).
  test-webhook        Send a test alert to WEBHOOK_URL (as root/administrator).
  healthcheck         Exit 0 if the monitor is running and recording.
  default-config [events|report|secrets|scripts] [--out FILE]
                      Print (or save) droptrace.conf, events.conf, report.conf,
                      secrets.conf or the scripts' droptrace-scripts.conf with
                      every setting and its default.
  version             Show the version and edition.

Options for every command:
  --profile NAME      Use this profile's settings and logs (default: the active
                      profile, now %s).
  --config FILE       Use this droptrace.conf instead of a profile's (or the
                      DT_CONFIG environment variable). events.conf,
                      report.conf and secrets.conf are read from the same folder.

Every setting can also come from an environment variable named DT_<KEY>.
More: https://github.com/PaulTizzone/droptrace
`, progName, version, edition(), progName, platformUsage, progName, activeProfile())
}

// edition names this build, as shown by `version` and on the dashboard.
func edition() string {
	if defaultCommand == "viewer" {
		return "viewer"
	}
	if hasGUI && defaultCommand == "tray" {
		return "gui"
	}
	return "cli"
}

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, progName+": "+format+"\n", a...)
	logError(fmt.Sprintf(format, a...))
	os.Exit(1)
}

// pkexecCommands are what the desktop app runs as root through pkexec. The
// polkit policy covers the whole program, so when it's started that way it
// does only these, and only on a profile's config in the system's config
// folder: a program running as the person can't use the admin prompt to do
// anything else as root (write other files, read another config).
var pkexecCommands = map[string]bool{"apply-config": true, "service-control": true, "cleanup": true, "save-baseline": true, "save-speedtest": true, "profile": true, "test-webhook": true}

func pkexecAllowed(cfgPath string, rest []string) error {
	if len(rest) == 0 || !pkexecCommands[rest[0]] {
		return errors.New("through pkexec, only the desktop app's own admin commands can be run")
	}
	if rest[0] == "profile" && (len(rest) < 2 || !map[string]bool{"new": true, "use": true, "rename": true, "delete": true}[rest[1]]) {
		return errors.New("through pkexec, only profile new, use, rename and delete can be run")
	}
	if profileOf(cfgPath) == "" || filepath.Base(cfgPath) != "droptrace.conf" {
		return fmt.Errorf("through pkexec, the config must be a profile's droptrace.conf in %s", profilesRoot(configRoot()))
	}
	return nil
}

func main() {
	args := os.Args[1:]
	cfgPath := defaultConfigPath()
	profile := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--config" && i+1 < len(args):
			cfgPath = args[i+1]
			i++
		case strings.HasPrefix(a, "--config="):
			cfgPath = strings.TrimPrefix(a, "--config=")
		case a == "--profile" && i+1 < len(args):
			profile = args[i+1]
			i++
		case strings.HasPrefix(a, "--profile="):
			profile = strings.TrimPrefix(a, "--profile=")
		default:
			rest = append(rest, a)
		}
	}
	if profile != "" {
		p := findProfile(configRoot(), profile)
		if p == "" {
			die("there's no profile called %s (see: %s profile list)", profile, progName)
		}
		cfgPath = profileConfigPath(p)
	}
	if os.Getenv("PKEXEC_UID") != "" {
		if err := pkexecAllowed(cfgPath, rest); err != nil {
			die("%v", err)
		}
	}
	// A config outside the profiles folder (--config, DT_CONFIG) means no profiles.
	cfgExplicit = profileOf(cfgPath) == ""
	if defaultCommand == "viewer" {
		// droptrace-viewer is the Viewer and nothing else: no service,
		// settings or admin commands, whatever it's given.
		if len(rest) > 0 && (rest[0] == "version" || rest[0] == "--version") {
			fmt.Printf("DropTrace Viewer %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
			os.Exit(0)
		}
		if len(rest) == 0 || rest[0] != "viewer" {
			rest = append([]string{"viewer"}, rest...)
		}
		exitAfter(cmdViewer(rest[1:]))
	}
	if len(rest) == 0 {
		if defaultCommand != "" {
			rest = []string{defaultCommand} // the tray build opens the tray app
		} else {
			usage()
			os.Exit(0)
		}
	}
	cmd, opts := rest[0], rest[1:]
	if cmd == "preview" && previewCommand != nil {
		exitAfter(previewCommand(cfgPath, opts))
	}
	if fn, ok := platformCommands[cmd]; ok {
		exitAfter(fn(cfgPath, opts))
	}
	switch cmd {
	case "run":
		cmdRun(cfgPath)
	case "status":
		exitAfter(cmdStatus(cfgPath))
	case "check":
		exitAfter(cmdCheck(cfgPath))
	case "setup", "calibrate":
		exitAfter(cmdSetup(cfgPath, opts))
	case "save-baseline", "save-speedtest": // the desktop app's admin prompt
		exitAfter(cmdSaveRecord(cfgPath, cmd, opts))
	case "speedtest", "speed-test":
		exitAfter(cmdSpeedtest(cfgPath, opts))
	case "profile", "profiles":
		exitAfter(cmdProfile(cfgPath, opts))
	case "export":
		exitAfter(cmdExport(cfgPath, opts))
	case "viewer":
		exitAfter(cmdViewer(opts))
	case "cert":
		exitAfter(cmdCert(cfgPath, opts))
	case "web-password":
		exitAfter(cmdWebPassword(cfgPath, opts))
	case "collect":
		cmdCollect(cfgPath, opts)
	case "cleanup":
		cmdCleanup(cfgPath)
	case "test-webhook":
		cmdTestWebhook(cfgPath)
	case "healthcheck":
		exitAfter(cmdHealthcheck(cfgPath))
	case "icon":
		exitAfter(cmdIcon(cfgPath, opts))
	case "default-config":
		exitAfter(cmdDefaultConfig(opts))
	case "version", "--version", "-v":
		fmt.Println(progName, version, edition(), runtime.GOOS+"/"+runtime.GOARCH)
	case "help", "--help", "-h", "/?":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "%s: unknown command %q\n\n", progName, cmd)
		usage()
		os.Exit(1)
	}
	fixServiceOwnership()
}

// exitAfter ends a command, first giving the service back any log files it
// made as root (Linux; see fixServiceOwnership).
func exitAfter(code int) {
	fixServiceOwnership()
	os.Exit(code)
}

// cmdDefaultConfig prints or saves one of the default config files. --out
// writes the file directly: PowerShell's > would save it as UTF-16.
func cmdDefaultConfig(opts []string) int {
	file, out := fileCore, ""
	for i := 0; i < len(opts); i++ {
		switch o := opts[i]; {
		case o == "--out" && i+1 < len(opts):
			out = opts[i+1]
			i++
		case o == "core" || o == "droptrace" || o == fileCore:
			file = fileCore
		case o == "events" || o == fileEvents:
			file = fileEvents
		case o == "report" || o == fileReport:
			file = fileReport
		case o == "secrets" || o == fileSecrets:
			file = fileSecrets
		case o == "scripts" || o == fileScripts:
			file = fileScripts
		default:
			fmt.Fprintf(os.Stderr, "%s: default-config takes events, report, secrets, scripts and --out FILE (got %q)\n", progName, o)
			return 1
		}
	}
	text := defaultConfigText(file, nil)
	if out == "" {
		fmt.Print(text)
		return 0
	}
	if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, progName+":", err)
		return 1
	}
	return 0
}

func mustConfig(path string) *Config {
	cfg, warnings, err := LoadConfig(path)
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning: "+w)
	}
	if err != nil {
		die("the settings have problems:\n%s", indent(err.Error()))
	}
	applyTimezone(cfg)
	return cfg
}

func applyTimezone(cfg *Config) {
	if cfg.Timezone == "" {
		return
	}
	if loc, err := time.LoadLocation(cfg.Timezone); err == nil {
		time.Local = loc
	}
}

func indent(s string) string {
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}

// runner is one running monitor: what `run` and the service both start,
// with the web page when WEB_PORT is set.
type runner struct {
	cfg     *Config
	store   *Store
	pinger  *Pinger
	mon     *Monitor
	notify  *Notifier
	cancel  context.CancelFunc
	done    chan struct{}
	stopWeb func()
}

func startMonitor(cfg *Config) (*runner, error) {
	restrictLogUmask(cfg)
	store, err := NewStore(cfg.LogDir)
	if err != nil {
		return nil, fmt.Errorf("can't use LOG_DIR %s: %v", cfg.LogDir, err)
	}
	want6 := cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && hasGlobalIPv6())
	pinger, err := NewPinger(cfg.Interface, want6)
	if err != nil {
		store.Close()
		return nil, err
	}
	notify := NewNotifier(cfg)
	mon := NewMonitor(cfg, store, pinger, notify)
	ctx, cancel := context.WithCancel(context.Background())
	r := &runner{cfg: cfg, store: store, pinger: pinger, mon: mon, notify: notify, cancel: cancel, done: make(chan struct{})}
	go func() { mon.Run(ctx); close(r.done) }()
	go mon.statusLoop(ctx)
	startPlatformWatchers(ctx, mon, cfg)
	// A web page that can't start (say, the port is taken) is logged, but the
	// monitor keeps recording: the evidence matters more than the page.
	if stop, err := startWebServer(cfg, r); err != nil {
		logWarn("the web page didn't start: " + err.Error())
		store.Detail(time.Now(), "WARNING the web page didn't start: "+err.Error())
	} else {
		r.stopWeb = stop
	}
	return r, nil
}

// stop ends the monitor cleanly: open events are closed and logged.
func (r *runner) stop() {
	if r.stopWeb != nil {
		r.stopWeb()
	}
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
	r.mon.writeFinalStatus()
	r.notify.Close()
	r.pinger.Close()
	r.store.Close()
}

func cmdRun(cfgPath string) {
	upgradeAtStart(cfgPath)
	cfg := mustConfig(cfgPath)
	r, err := startMonitor(cfg)
	if err != nil {
		die("%v", err)
	}
	fmt.Printf("%s %s: logging to %s (Ctrl+C stops it)\n", progName, version, cfg.LogDir)
	if w := runWarning(); w != "" {
		fmt.Println("WARNING: " + w)
		r.store.Detail(time.Now(), "WARNING "+w)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM) // SIGTERM: systemd, Docker
	<-sig
	fmt.Println("\nstopping...")
	r.stop()
}

func cmdStatus(cfgPath string) int {
	cfg := mustConfig(cfgPath)
	state := serviceStateText()
	fmt.Printf("Service:   %s\n", state)
	st, fresh := readStatus(cfg.LogDir)
	if st == nil || !fresh {
		if st != nil && st.Asleep {
			fmt.Println("Monitor:   paused while the computer was asleep")
		} else if _, err := os.Stat(statusPath(cfg.LogDir)); os.IsPermission(err) || (err == nil && !readable(statusPath(cfg.LogDir))) {
			if runtime.GOOS == "windows" {
				fmt.Println("Monitor:   can't read its status: only administrators can (LOGS_READABLE_BY is admins); run this as administrator")
			} else {
				fmt.Printf("Monitor:   can't read its status: only root and the %s group can (sudo %s status)\n", logGroupName, progName)
			}
		} else {
			fmt.Println("Monitor:   not recording right now (no recent status from the service)")
		}
		if state == "not installed" {
			return 2
		}
		return 1
	}
	fmt.Printf("Monitor:   running for %s (version %s)\n", fmtDur(time.Duration(st.UptimeSec)*time.Second), st.Version)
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
			rtt = fmtMs(p.RTT) + " ms"
		}
		fmt.Printf("  %-34s %-9s %s\n", p.Name, state, rtt)
	}
	if st.Wifi != nil {
		w := "disconnected"
		if st.Wifi.Connected {
			w = fmt.Sprintf("%s, signal %d%%", st.Wifi.SSID, st.Wifi.Quality)
		}
		fmt.Printf("Wi-Fi:     %s (%s)\n", w, st.Wifi.Adapter)
	}
	store := &Store{dir: cfg.LogDir}
	now := time.Now()
	rep := buildReport(cfg, store, startOfDay(now), now, statusLive{st})
	fmt.Printf("Today:     %s, %s down\n", plural("dropout", rep.Totals.Dropouts), fmtDur(time.Duration(rep.Totals.DownSec)*time.Second))
	if st.PublicIP != "" {
		fmt.Printf("Public IP: %s\n", st.PublicIP)
	}
	if st.Clock == 0 {
		fmt.Printf("Clock:     NOT synchronised (%s)\n", st.ClockWhy)
	}
	return 0
}

func cmdCheck(cfgPath string) int {
	cfg, warnings, err := LoadConfig(cfgPath)
	if cfg != nil {
		if len(cfg.Files) == 0 {
			fmt.Printf("Config: no config files in %s (defaults and environment only)\n\n", filepath.Dir(cfgPath))
		} else {
			fmt.Printf("Config: %s\n\n", strings.Join(cfg.Files, ", "))
		}
		if cfg.Profile != "" {
			note := ""
			if a := activeProfile(); a != cfg.Profile {
				note = " (not monitored: the active profile is " + a + ")"
			}
			fmt.Printf("Profile: %s%s\n", cfg.Profile, note)
		}
		fmt.Printf("Logs: %s\n\n", cfg.LogDir)
		fmt.Print(cfg.describe())
		fmt.Println()
		on := 0
		for _, r := range cfg.Rules {
			if !r.Off() {
				on++
			}
		}
		d, _ := cfg.Rule("EVENT_DROPOUT")
		fmt.Printf("Pinging every %s (timeout %s). %d of %d event rules on; the internet counts as down after %s.\n",
			fmtSecs(cfg.PingEvery), fmtSecs(cfg.PingTimeout), on, len(cfg.Rules), d.Cond.String())
		fmt.Printf("Latency: high %s, severe %s. Jitter: high %s. Alerts: notifications %s and up, webhooks %s and up.\n\n",
			latencyText(cfg.LatencyHigh, fallbackLatencyHigh), latencyText(cfg.LatencySevere, fallbackLatencySevere),
			latencyText(cfg.JitterHigh, fallbackJitterHigh),
			cfg.NotifySeverity, cfg.WebhookSeverity)
		switch bl, err := loadBaseline(cfg.LogDir); {
		case bl != nil:
			fmt.Println("Baseline (\"auto\" latency and jitter limits come from it; \"droptrace setup\" measures again):")
			fmt.Println(bl.describe())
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
	if err != nil {
		fmt.Printf("Problems:\n%s\n", indent(err.Error()))
		return 1
	}
	ok := true
	p, perr := NewPinger(cfg.Interface, false)
	if perr != nil {
		fmt.Println("✗ Ping:", perr)
		ok = false
	} else {
		r, got, _ := p.Probe(cfg.Targets[0].IP, 0, 2*time.Second)
		p.Close()
		if got && r.Kind == kindEcho {
			fmt.Printf("✓ Ping works (%s answered in %s ms)\n", cfg.Targets[0].Name(), fmtMs(float64(r.RTT.Microseconds())/1000))
		} else {
			fmt.Printf("! Ping is available, but %s didn't answer just now\n", cfg.Targets[0].Name())
		}
	}
	if cfg.Gateway == "auto" {
		if gw := defaultGateway(cfg.Interface); gw != nil {
			fmt.Println("✓ Router found:", gw)
		} else {
			fmt.Println("! No default gateway found, so router monitoring will wait until there is one")
		}
	}
	switch {
	case cfg.IPv6 == "off":
		fmt.Println("- IPv6 testing is off")
	case hasGlobalIPv6():
		fmt.Println("✓ This machine has a public IPv6 address, so IPv6 will be tested")
	case cfg.IPv6 == "on":
		fmt.Println("! IPV6 is on but this machine has no public IPv6 address; IPv6 will show as down")
	default:
		fmt.Println("- No public IPv6 address, so IPv6 won't be tested (IPV6=auto)")
	}
	if fi, err := os.Stat(cfg.LogDir); err == nil && fi.IsDir() {
		free, total, _ := diskSpace(cfg.LogDir)
		fmt.Printf("✓ Log folder %s (%s free of %s)\n", cfg.LogDir, humanBytes(free), humanBytes(total))
		if p := logDirProblem(cfg); p != "" {
			fmt.Println("! " + p)
		}
	} else {
		fmt.Printf("- Log folder %s will be created when it starts\n", cfg.LogDir)
	}
	if p := shortcutProblem(); p != "" {
		fmt.Println("! " + p)
	}
	if cfg.LogsAdminOnly && trayAutostarts() {
		fmt.Println("! LOGS_READABLE_BY is admins, but the tray app starts at sign-in: it can't show anything to users who aren't administrators (on Windows, install with TRAY=0)")
	}
	if webNeedsLogin(cfg) {
		fmt.Printf("! WEB_PORT is %d but the web page has no login, so it won't start. Set WEB_USER and a password (`%s web-password`), or WEB_NO_LOGIN=yes\n", cfg.WebPort, progName)
	} else if cfg.WebPort != 0 {
		login := "no login (WEB_NO_LOGIN=yes: anyone on the network can see it)"
		if cfg.WebUser != "" {
			login = "a login"
			if cfg.LoginAttempts > 0 && cfg.LoginLockout > 0 {
				login += fmt.Sprintf(", locked out for %s after %d wrong tries", fmtDur(cfg.LoginLockout), cfg.LoginAttempts)
			}
		}
		fmt.Printf("✓ Web page on %s, with %s\n", webPageURL(cfg), login)
		if !cfg.WebTLS {
			fmt.Println("! The web page is plain HTTP (WEB_TLS off): logins and pages cross the network readable")
		} else if s, err := certSummary(cfg); err == nil {
			fmt.Println("  " + strings.ReplaceAll(s, "\n", "\n  "))
		} else {
			fmt.Printf("- No certificate yet: the service makes a self-signed one when it starts (or run \"%s cert renew\")\n", progName)
		}
	}
	if cfg.WebhookURL != "" {
		fmt.Printf("✓ Alerts go to %s (%s format)\n", redactURL(cfg.WebhookURL), webhookFormatOf(cfg))
		if plainHTTPOffLAN(cfg.WebhookURL) {
			fmt.Println("! WEBHOOK_URL is plain http:// to a server outside your network: alerts (and the URL's secret) cross the internet unencrypted. Use https://")
		}
	}
	// The config is shared by every edition: say which settings this one skips.
	unused := unusedKeys()
	var keys []string
	for _, d := range settingDefs {
		if _, skip := unused[d.Key]; skip {
			keys = append(keys, d.Key)
		}
	}
	if len(keys) > 0 {
		fmt.Printf("- Not used by this edition (%s), kept for the others:\n", edition())
		for _, k := range keys {
			fmt.Printf("    %-15s %s\n", k, unused[k])
		}
	}
	if ok {
		fmt.Println("\nSettings are OK.")
		return 0
	}
	return 1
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
		cur, _, _ := fileValues(cfgPath)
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

func fmtSecs(d time.Duration) string { return fmtNum(d.Seconds()) + "s" }

func latencyText(v, fallback float64) string {
	if v > 0 {
		return fmtNum(v) + " ms"
	}
	return "auto (" + fmtNum(fallback) + " ms until there's a baseline)"
}

func parseDaysOut(opts []string, defDays int) (int, string) {
	days, out := defDays, ""
	for i := 0; i < len(opts); i++ {
		switch {
		case opts[i] == "--days" && i+1 < len(opts):
			d, err := strconv.Atoi(opts[i+1])
			if err != nil || d < 1 {
				die("--days needs a number of 1 or more")
			}
			days = d
			i++
		case opts[i] == "--out" && i+1 < len(opts):
			out = opts[i+1]
			i++
		default:
			die("unknown option %q", opts[i])
		}
	}
	return days, out
}

func cmdCollect(cfgPath string, opts []string) {
	cfg := mustConfig(cfgPath)
	days, out := parseDaysOut(opts, 7)
	store := &Store{dir: cfg.LogDir} // reading only, so no admin rights needed
	to := time.Now()
	from := startOfDay(to).AddDate(0, 0, -(days - 1))
	if out == "" {
		out = fmt.Sprintf("droptrace-report-%s-to-%s.zip", from.Format(dayFormat), to.Format(dayFormat))
	}
	var live LiveView
	if st, fresh := readStatus(cfg.LogDir); fresh {
		live = statusLive{st}
	}
	rep := buildReport(cfg, store, from, to, live)
	if err := writeOutput(out, func(w io.Writer) error { return writeZip(w, cfg, store, rep) }); err != nil {
		die("writing %s failed: %v", out, err)
	}
	fmt.Printf("Last %s: %s, %s down, uptime %.3f%%\n", plural("day", days), plural("dropout", rep.Totals.Dropouts),
		fmtDur(time.Duration(rep.Totals.DownSec)*time.Second), rep.Totals.UptimePct)
	for _, e := range rep.Events {
		if e.Type == "dropout" {
			fmt.Printf("  %s  %-8s  %s\n", time.Unix(e.Start, 0).Format("2006-01-02 15:04:05"), fmtDur(time.Duration(e.Dur*float64(time.Second))), layerNames[e.Layer])
		}
	}
	fmt.Println("Saved", out)
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

func cmdCleanup(cfgPath string) {
	cfg := mustConfig(cfgPath)
	store, err := NewStore(cfg.LogDir)
	if err != nil {
		die("can't open LOG_DIR (run as administrator): %v", err)
	}
	defer store.Close()
	now := time.Now()
	store.CompressOld(now.Format(dayFormat))
	r := runCleanupPass(cfg, store, now)
	for _, l := range r.Log {
		fmt.Println(l)
		store.Log(now, l)
	}
	for _, l := range r.Other {
		fmt.Println(l)
		store.Detail(now, l)
	}
	if len(r.Deleted)+len(r.Other) == 0 {
		fmt.Println("Nothing needed deleting.")
	}
	fmt.Printf("Logs use %s. Disk: %s free of %s.\n", humanBytes(r.LogBytes), humanBytes(r.Free), humanBytes(r.Total))
	if r.Warn != "" {
		fmt.Println("Warning:", r.Warn)
	}
}

func cmdTestWebhook(cfgPath string) {
	cfg := mustConfig(cfgPath)
	if cfg.WebhookURL == "" && cfg.SecretsHidden {
		die("only an administrator can read %s, where WEBHOOK_URL is: run this as root / administrator", fileSecrets)
	}
	if cfg.WebhookURL == "" {
		die("WEBHOOK_URL isn't set")
	}
	fmt.Printf("Sending a test alert to %s...\n", redactURL(cfg.WebhookURL))
	if err := sendTestAlert(cfg.WebhookURL, cfg.WebhookFormat); err != nil {
		die("it failed: %v", err)
	}
	fmt.Println("Sent.")
}

// sendTestAlert sends one test alert; the Settings page uses it too.
func sendTestAlert(url, format string) error {
	n := &Notifier{url: url, format: format}
	n.host, _ = os.Hostname()
	if n.format == "" || n.format == "auto" {
		n.format = detectWebhookFormat(n.url)
	}
	return n.SendTest()
}

func cmdHealthcheck(cfgPath string) int {
	cfg, _, err := LoadConfig(cfgPath)
	if err != nil {
		fmt.Println("config has problems")
		return 1
	}
	if _, fresh := readStatus(cfg.LogDir); !fresh {
		fmt.Println("the service isn't recording (no recent status)")
		return 1
	}
	return 0
}

// plainHTTPOffLAN is an http:// URL whose host isn't a private address or a
// local name (one without a dot, or ending in .lan, .local, .home.arpa or
// .internal).
func plainHTTPOffLAN(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(h); ip != nil {
		return !homeAddr(ip)
	}
	if !strings.Contains(h, ".") {
		return false
	}
	for _, s := range []string{".lan", ".local", ".home.arpa", ".internal", ".localdomain"} {
		if strings.HasSuffix(h, s) {
			return false
		}
	}
	return true
}

// readable says whether this user can open a file for reading.
func readable(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
