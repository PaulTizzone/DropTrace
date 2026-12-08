//go:build linux

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Linux: the service (systemd, OpenRC, runit or SysV), settings changes from
// the command line or the desktop app, and a few facts only Linux knows.

var platformCommands = map[string]func(cfgPath string, opts []string) int{
	"install":         cmdInstall,
	"uninstall":       cmdUninstall,
	"start":           func(_ string, _ []string) int { return cmdServiceControl("start") },
	"stop":            func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"restart":         func(_ string, _ []string) int { return cmdServiceControl("restart") },
	"on":              func(_ string, _ []string) int { return cmdServiceControl("start") }, // the scripts' words
	"off":             func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"service-control": func(_ string, o []string) int { return cmdServiceControl(strings.Join(o, "")) },
	"set":             cmdSet,
	"apply-config":    cmdApplyConfig,
}

const platformUsage = `  install [KEY=value ...] [--server | --http] [--no-dynamic-setup] [--no-firewall] [--no-start]
                      Install as a service that starts at boot (as root): copies
                      this program to /usr/local/bin/droptrace, writes the config
                      if there isn't one, and sets up systemd, OpenRC, runit or
                      SysV. Settings given here are saved to the config, e.g.
                      install "TARGETS=1.1.1.1 Cloudflare" KEEP_DAYS=30.
                      --server turns on the web page (HTTPS on 443 unless WEB_PORT
                      is given; --http for plain HTTP on 80 instead);
                      --no-dynamic-setup skips measuring the connection;
                      --no-firewall leaves firewalld or ufw alone (WEB_FIREWALL=off).
  uninstall [--purge] Remove what install did. --purge also deletes the config and
                      logs (from a custom LOG_DIR, only DropTrace's own files),
                      the droptrace user and the droptrace-logs group.
  start | stop | restart
                      Control the service (as root).
  set KEY=value [KEY=value ...]
                      Change settings (as root) and restart the service. Only
                      those lines of the config change.
  desktop-install     Add the desktop app (droptrace-gui) to the applications menu,
                      autostart and the admin prompt (as root; install.sh --gui does it).
  desktop-uninstall   Remove the desktop app, leaving the service.
`

// serviceStateText is the service's state in the same words the Windows
// service uses (running, stopped, not installed, ...), which the dashboard
// understands.
func serviceStateText() string {
	d := serviceDetail()
	switch {
	case strings.HasPrefix(d, "running"):
		return "running"
	case strings.HasPrefix(d, "activating"):
		return "starting"
	case strings.HasPrefix(d, "deactivating"):
		return "stopping"
	case strings.HasPrefix(d, "not installed"), d == "no service":
		return "not installed"
	case strings.HasPrefix(d, "running in a container"):
		return "running"
	}
	return "stopped"
}

// cmdSet changes settings from the command line:
//
//	sudo droptrace set "TARGETS=1.1.1.1 Cloudflare" KEEP_DAYS=30
//
// Same checks and same careful file edit as the Settings page, then a restart.
func cmdSet(cfgPath string, opts []string) int {
	needRoot("changing settings")
	changes, err := setArgs(opts, os.Stdin, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", progName, err)
		return applyInvalid
	}
	b, _ := json.Marshal(changes)
	code := cmdApplyConfig(cfgPath, []string{base64.RawURLEncoding.EncodeToString(b)})
	switch code {
	case applyOK:
		fmt.Println("Saved. Service:", serviceStateText())
		if cfg, _, err := LoadConfig(cfgPath); err == nil {
			if n := webLoginNotice(cfg); n != "" {
				fmt.Println(n)
			}
		}
	case applyInvalid:
		cur, _, _ := fileValues(cfgPath)
		if _, err := buildConfig(mergeValues(cur, changes), false); err != nil {
			fmt.Fprintf(os.Stderr, "Not saved, the settings have problems:\n%s\n", indent(err.Error()))
		}
	case applyNoRestart:
		fmt.Println("Saved, but the service didn't restart.")
	default:
		fmt.Fprintln(os.Stderr, "Not saved: writing the config failed.")
	}
	return code
}

// cmdApplyConfig is what the desktop app's Settings page runs through pkexec
// (the polkit admin prompt), and what `set` runs. The changes come as base64
// JSON, on standard input ("-") from the desktop app or as an argument from
// `set`, so nothing passes through a file another user could swap. Only known
// settings are written.
func cmdApplyConfig(cfgPath string, opts []string) int {
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, progName+": apply-config needs root (the desktop app runs it through pkexec)")
		return applyWriteFailed
	}
	if len(opts) < 1 {
		return applyInvalid
	}
	b, err := payloadArg(opts[0])
	if err != nil {
		return applyInvalid
	}
	var changes map[string]string
	if json.Unmarshal(b, &changes) != nil {
		return applyInvalid
	}
	for k := range changes {
		if !isKnownKey(k) {
			delete(changes, k)
		}
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		logError("Settings weren't saved: " + err.Error())
		return applyWriteFailed
	}
	if err := applySettings(cfgPath, changes); err != nil {
		logError("Settings weren't saved: " + err.Error())
		if isInvalidSettings(err) {
			return applyInvalid
		}
		return applyWriteFailed
	}
	var keys []string
	for k := range changes {
		keys = append(keys, k)
	}
	logInfo("Settings changed: " + strings.Join(keys, ", "))
	if cfg, _, err := LoadConfig(cfgPath); err == nil {
		os.MkdirAll(cfg.LogDir, 0o750)
		ensureSelfSigned(cfg)
		if isActiveConfig(cfgPath) {
			did, err := syncFirewall(cfg)
			for _, d := range did {
				logInfo(d)
			}
			if err != nil {
				logWarn(err.Error())
			}
		}
	}
	// Before the restart, not just on exit: a new log folder or certificate
	// is root's until then, and the service couldn't write or read it.
	protectSecrets()
	fixServiceOwnership()
	if isActiveConfig(cfgPath) && serviceStateText() == "running" { // another profile's settings wait until it's used
		if err := serviceControl("restart"); err != nil {
			logError("Settings were saved, but the service didn't restart: " + err.Error())
			return applyNoRestart
		}
	}
	return applyOK
}

// Messages for whoever is watching: the journal (or the service log) catches stderr.
func logError(text string) { fmt.Fprintln(os.Stderr, progName+": error: "+text) }
func logInfo(text string)  { fmt.Fprintln(os.Stderr, progName+": "+text) }
func logWarn(text string)  { fmt.Fprintln(os.Stderr, progName+": warning: "+text) }

func startPlatformWatchers(ctx context.Context, m *Monitor, cfg *Config) {}

// clockStatus asks the kernel whether the clock is synchronised (this works
// in containers too).
func clockStatus() (int, string) {
	var tx syscall.Timex
	state, err := syscall.Adjtimex(&tx)
	if err != nil {
		return -1, ""
	}
	if state == 5 /* TIME_ERROR */ || tx.Status&0x40 /* STA_UNSYNC */ != 0 {
		return 0, "the kernel reports the clock as unsynchronised (NTP)"
	}
	return 1, ""
}

func platformAdapters() []adapterInfo { return listAdapters() }

// runWarning warns about setups that make the evidence wrong.
func runWarning() string {
	if detectInit() != "container" {
		return ""
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, i := range ifaces {
		if i.Name != "lo" && i.Name != "eth0" {
			return "" // host networking shows the host's interfaces
		}
	}
	gw := defaultGateway("")
	_, docker, _ := net.ParseCIDR("172.16.0.0/12")
	if gw != nil && docker.Contains(gw) {
		return "this container seems to use Docker's bridge network (gateway " + gw.String() + "). " +
			"Run it with host networking (network_mode: host) so it sees your real router, or the verdicts will be wrong."
	}
	return ""
}

// Installing as a service. Supported init systems, checked in this order:
//   systemd  (Debian, Ubuntu, Fedora, RHEL, Arch, openSUSE, most distros)
//   OpenRC   (Alpine, Gentoo, Artix-OpenRC)
//   runit    (Void, Artix-runit)
//   SysV     (Devuan, Slackware and other /etc/init.d systems)
// Anything else (or a Docker container) can just run "droptrace run".
//
// Whichever edition installs it (CLI, server or the desktop app's installer),
// the service is called "droptrace" and runs /usr/local/bin/droptrace, so
// scripts and the desktop app always know where to find it.

const (
	binPath      = "/usr/local/bin/droptrace"
	systemdUnit  = "/etc/systemd/system/" + progName + ".service"
	openrcScript = "/etc/init.d/" + progName
	sysvScript   = "/etc/init.d/" + progName
	runitDir     = "/etc/sv/" + progName
	serviceLog   = "/var/log/" + progName + ".service.log"
)

func detectInit() string {
	if fileExists("/.dockerenv") || fileExists("/run/.containerenv") {
		return "container"
	}
	if fileExists("/run/systemd/system") {
		return "systemd"
	}
	if (fileExists("/sbin/openrc-run") || fileExists("/usr/sbin/openrc-run")) && fileExists("/run/openrc") {
		return "openrc"
	}
	if haveCmd("sv") && (fileExists("/run/runit") || fileExists("/var/service") || fileExists("/etc/runit/runsvdir")) {
		return "runit"
	}
	if fileExists("/etc/init.d") {
		return "sysv"
	}
	return "none"
}

func haveCmd(name string) bool { _, err := exec.LookPath(name); return err == nil }

func runQuiet(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput() // #nosec G204 G702 -- system tools with fixed names, as root, no shell
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func needRoot(what string) {
	if os.Geteuid() != 0 {
		die("%s needs root. Run it with sudo.", what)
	}
}

func say(format string, a ...any) { fmt.Printf("==> "+format+"\n", a...) }

func cmdInstall(cfgPath string, opts []string) int {
	needRoot("install")
	overrides := map[string]string{}
	noStart := false
	opts = installFlags(cfgPath, opts, overrides)
	for _, o := range opts {
		if o == "--no-start" {
			noStart = true
			continue
		}
		eq := strings.IndexByte(o, '=')
		if eq <= 0 {
			die("install takes settings as KEY=value (got %q)", o)
		}
		k := strings.ToUpper(strings.TrimPrefix(o[:eq], "--"))
		k = strings.ReplaceAll(k, "-", "_")
		if !isKnownKey(k) {
			die("unknown setting %s (see: %s default-config)", k, progName)
		}
		overrides[k] = o[eq+1:]
	}
	initSys := detectInit()
	if initSys == "container" {
		fmt.Printf("This is a container, so there's nothing to install: the container runs \"%s run\" itself.\n", progName)
		fmt.Println("Change settings with DT_ environment variables (or a config file mounted at /config) and restart the container.")
		return 0
	}

	// 1. The program
	self, err := os.Executable()
	if err != nil {
		die("can't find this program's own file: %v", err)
	}
	self, _ = filepath.EvalSymlinks(self)
	if self != binPath {
		say("Installing the program to %s", binPath)
		if err := copyFile(self, binPath, 0o755); err != nil {
			die("can't copy the program: %v", err)
		}
	}

	// 2. The config files (never overwritten; settings given here are saved into them)
	if fileExists(cfgPath) {
		say("Keeping your config in %s", filepath.Dir(cfgPath))
	} else {
		say("Writing the config to %s", filepath.Dir(cfgPath))
	}
	os.Setenv(envPrefix+"CONFIG", "")
	notes, err := upgradeAllConfigs(cfgPath)
	for _, n := range notes {
		say("%s", n)
	}
	if err != nil {
		die("%v", err)
	}
	askWebLoginAtInstall(cfgPath, overrides)
	if err := saveConfigSet(cfgPath, overrides, true); err != nil {
		die("those settings have problems, so nothing was changed:\n%s", indent(err.Error()))
	}
	cfg := mustConfig(cfgPath)
	if made, err := ensureSelfSigned(cfg); err != nil {
		fmt.Println("warning: making the web page's certificate failed:", err)
	} else if made {
		say("Made a self-signed certificate for the web page (%s cert show)", progName)
	}
	if err := os.MkdirAll(cfg.LogDir, 0o750); err != nil {
		die("can't create %s: %v", cfg.LogDir, err)
	}
	// The service's own user (see svcuser_linux.go): it owns the logs and
	// reads the secrets; root keeps the config.
	asUser := true
	if err := ensureServiceUser(); err != nil {
		fmt.Printf("warning: %v; the service will run as root instead\n", err)
		asUser = false
	} else {
		say("The service runs as the %s user", svcUser)
		for _, n := range upgradeLayout() {
			say("%s", n)
		}
		protectSecrets()
		fixServiceOwnership()
	}
	if cfgExplicit || isActiveConfig(cfgPath) {
		did, err := syncFirewall(cfg)
		for _, d := range did {
			say("%s", d)
		}
		if err != nil {
			fmt.Println("warning:", err)
		}
	}
	if p, err := NewPinger(cfg.Interface, false); err != nil {
		fmt.Println("warning:", err)
	} else {
		p.Close()
	}

	// 3. The service
	cfgArg := ""
	if cfgExplicit { // otherwise the service runs the active profile
		// The path goes into a systemd unit or a shell script as it is.
		if abs, err := filepath.Abs(cfgPath); err == nil {
			cfgPath = abs
		}
		if !safeServicePath(cfgPath) {
			die("the service can't use %q: a config path for the service may only have letters, numbers and / . _ - in it (no spaces)", cfgPath)
		}
		cfgArg = " --config " + cfgPath
	}
	// The other init systems run a copy that carries its capabilities.
	daemon := binPath
	if asUser && initSys != "systemd" && initSys != "none" {
		_, gid, _ := serviceIDs()
		if err := installServiceBinary(binPath, gid); err != nil {
			fmt.Printf("warning: %v; the service will run as root instead\n", err)
			asUser = false
		} else {
			daemon = svcBinPath
		}
	}
	switch initSys {
	case "systemd":
		say("Setting up the systemd service")
		must(os.WriteFile(systemdUnit, []byte(systemdUnitText(cfgArg, asUser)), 0o644))
		must(runQuiet("systemctl", "daemon-reload"))
		must(runQuiet("systemctl", "enable", progName))
		if !noStart {
			must(runQuiet("systemctl", "restart", progName))
		}
	case "openrc":
		say("Setting up the OpenRC service")
		script := fmt.Sprintf(`#!/sbin/openrc-run
name="%[1]s"
description="DropTrace: internet dropout monitor"
command="%[2]s"
command_args="run%[3]s"%[5]s
supervisor="supervise-daemon"
respawn_delay=5
respawn_max=0
output_log="%[4]s"
error_log="%[4]s"

depend() {
	need net
	after firewall
}
`, progName, daemon, cfgArg, serviceLog, map[bool]string{true: "\ncommand_user=\"" + svcUser + ":" + svcUser + "\"", false: ""}[asUser])
		must(os.WriteFile(openrcScript, []byte(script), 0o755))
		must(runQuiet("rc-update", "add", progName, "default"))
		if !noStart {
			runQuiet("rc-service", progName, "stop")
			must(runQuiet("rc-service", progName, "start"))
		}
	case "runit":
		say("Setting up the runit service")
		must(os.MkdirAll(runitDir, 0o755))
		run := fmt.Sprintf("#!/bin/sh\nexec 2>&1\nexec %s run%s\n", daemon, cfgArg)
		if asUser {
			run = fmt.Sprintf("#!/bin/sh\nexec 2>&1\nexec chpst -u %s:%s %s run%s\n", svcUser, svcUser, daemon, cfgArg)
		}
		must(os.WriteFile(filepath.Join(runitDir, "run"), []byte(run), 0o755))
		link := runitServiceDir()
		if link == "" {
			die("can't find runit's service folder (/var/service or /etc/runit/runsvdir/default)")
		}
		dst := filepath.Join(link, progName)
		if !fileExists(dst) {
			must(os.Symlink(runitDir, dst))
		}
		if !noStart {
			time.Sleep(6 * time.Second) // runsvdir picks new services up within 5 seconds
			runQuiet("sv", "restart", progName)
		}
	case "sysv":
		say("Setting up the SysV init script")
		must(os.WriteFile(sysvScript, []byte(sysvScriptText(daemon, cfgArg, asUser)), 0o755))
		switch {
		case haveCmd("update-rc.d"):
			must(runQuiet("update-rc.d", progName, "defaults"))
		case haveCmd("chkconfig"):
			must(runQuiet("chkconfig", "--add", progName))
		default:
			fmt.Println("warning: couldn't find update-rc.d or chkconfig; add", sysvScript, "to your startup scripts yourself")
		}
		if !noStart {
			runQuiet(sysvScript, "stop")
			must(runQuiet(sysvScript, "start"))
		}
	default:
		say("No supported init system found, so no service was set up.")
		fmt.Printf("Start it with \"%s run\" from your own startup script or supervisor.\n", progName)
		return 0
	}
	fmt.Println()
	if noStart {
		fmt.Println("Installed. Start it with:", progName, "start")
	} else {
		fmt.Println("Installed and running.")
	}
	if line := webPageLine(cfg); line != "" {
		fmt.Println(line)
	}
	fmt.Printf("Settings:    %s   (then: %s restart)\n", cfgPath, progName)
	fmt.Printf("Logs:        %s\n", cfg.LogDir)
	return 0
}

func must(err error) {
	if err != nil {
		die("%v", err)
	}
}

func runitServiceDir() string {
	for _, d := range []string{"/var/service", "/etc/runit/runsvdir/default", "/etc/service"} {
		if fileExists(d) {
			return d
		}
	}
	return ""
}

func sysvScriptText(daemon, cfgArg string, asUser bool) string {
	start := `"$DAEMON" run` + cfgArg
	if asUser {
		// Run as the droptrace user: setpriv (util-linux) where there is one, else su.
		if p := runAsServiceUser(); p != "" {
			start = p + ` "$DAEMON" run` + cfgArg
		} else {
			start = `su -s /bin/sh -c 'exec "$0" run` + cfgArg + `' ` + svcUser + ` "$DAEMON"`
		}
	}
	return fmt.Sprintf(`#!/bin/sh
### BEGIN INIT INFO
# Provides:          %[1]s
# Required-Start:    $network $remote_fs
# Required-Stop:     $network $remote_fs
# Default-Start:     2 3 4 5
# Default-Stop:      0 1 6
# Short-Description: DropTrace internet dropout monitor
### END INIT INFO
# chkconfig: 2345 90 10
# description: DropTrace internet dropout monitor

DAEMON="%[2]s"
PIDFILE="/var/run/%[1]s.pid"
LOG="%[3]s"

running() { [ -f "$PIDFILE" ] && kill -0 "$(cat "$PIDFILE")" 2>/dev/null; }

case "$1" in
  start)
    if running; then echo "%[1]s is already running"; exit 0; fi
    # A small loop restarts it if it ever exits.
    ( while :; do %[4]s >>"$LOG" 2>&1; [ -f "$PIDFILE.stop" ] && break; sleep 5; done ) </dev/null >/dev/null 2>&1 &
    echo $! > "$PIDFILE"
    rm -f "$PIDFILE.stop"
    echo "Started %[1]s"
    ;;
  stop)
    if running; then
      touch "$PIDFILE.stop"
      pid=$(cat "$PIDFILE")
      pkill -TERM -P "$pid" 2>/dev/null || kill -TERM $(ps -o pid= --ppid "$pid" 2>/dev/null) 2>/dev/null
      kill "$pid" 2>/dev/null
      rm -f "$PIDFILE"
      echo "Stopped %[1]s"
    fi
    ;;
  restart) "$0" stop; sleep 1; "$0" start ;;
  status)
    if running; then echo "running"; exit 0; else echo "stopped"; exit 3; fi
    ;;
  *) echo "Usage: $0 {start|stop|restart|status}"; exit 1 ;;
esac
`, progName, daemon, serviceLog, start)
}

// systemdUnitText is the service: as the droptrace user with only the two
// capabilities it needs, and the usual sandboxing (asUser), or as root.
func systemdUnitText(cfgArg string, asUser bool) string {
	user := ""
	if asUser {
		user = `User=` + svcUser + `
Group=` + svcUser + `
AmbientCapabilities=CAP_NET_RAW CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_RAW CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=full
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectHostname=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
UMask=0027
`
	}
	return fmt.Sprintf(`[Unit]
Description=DropTrace: internet dropout monitor
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=%s run%s
Restart=always
RestartSec=5
%s
[Install]
WantedBy=multi-user.target
`, binPath, cfgArg, user)
}

// protectSecrets gives every profile's secrets.conf, and the web page's key,
// to the service's user (0600), for an install that had them as root's.
func protectSecrets() {
	paths := []string{}
	for _, p := range listProfiles() {
		paths = append(paths, configPaths(profileConfigPath(p))[fileSecrets])
	}
	if cfgExplicit {
		paths = []string{configPaths(defaultConfigPath())[fileSecrets]}
	}
	paths = append(paths, filepath.Join(configRoot(), keyFileName))
	for _, p := range paths {
		if fileExists(p) {
			if err := protectSecretFile(p); err != nil {
				logWarn("couldn't make " + p + " readable by the service and root only: " + err.Error())
			}
		}
	}
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst) // works even while the old copy is running
}

func cmdServiceControl(action string) int {
	needRoot(action)
	if err := serviceControl(action); err != nil {
		die("%v", err)
	}
	fmt.Printf("%s: %s done. Service: %s\n", progName, action, serviceStateText())
	return 0
}

// serviceControl starts, stops or restarts the installed service.
func serviceControl(action string) error {
	var err error
	switch detectInit() {
	case "systemd":
		err = runQuiet("systemctl", action, progName)
	case "openrc":
		err = runQuiet("rc-service", progName, action)
	case "runit":
		a := map[string]string{"start": "up", "stop": "down", "restart": "restart"}[action]
		err = runQuiet("sv", a, progName)
	case "sysv":
		err = runQuiet(sysvScript, action)
	default:
		err = fmt.Errorf("there's no service to %s here; use \"%s run\"", action, progName)
	}
	return err
}

// serviceDetail is the service's state with how it's run, for `status`.
func serviceDetail() string {
	switch detectInit() {
	case "container":
		return "running in a container (no service)"
	case "systemd":
		if !fileExists(systemdUnit) {
			return "not installed as a service"
		}
		out, _ := exec.Command("systemctl", "is-active", progName).Output()
		en, _ := exec.Command("systemctl", "is-enabled", progName).Output()
		s := strings.TrimSpace(string(out))
		if s == "active" {
			s = "running"
		}
		return s + " (systemd, " + strings.TrimSpace(string(en)) + ")"
	case "openrc":
		if !fileExists(openrcScript) {
			return "not installed as a service"
		}
		if exec.Command("rc-service", progName, "status").Run() == nil {
			return "running (OpenRC)"
		}
		return "stopped (OpenRC)"
	case "runit":
		out, _ := exec.Command("sv", "status", progName).Output()
		s := strings.TrimSpace(string(out))
		if strings.HasPrefix(s, "run:") {
			return "running (runit)"
		}
		if s == "" {
			return "not installed as a service"
		}
		return "stopped (runit)"
	case "sysv":
		if !fileExists(sysvScript) {
			return "not installed as a service"
		}
		if exec.Command(sysvScript, "status").Run() == nil {
			return "running (SysV)"
		}
		return "stopped (SysV)"
	}
	return "no service"
}

func cmdUninstall(cfgPath string, opts []string) int {
	needRoot("uninstall")
	purge := false
	for _, o := range opts {
		if o == "--purge" {
			purge = true
		} else {
			die("unknown option %q", o)
		}
	}
	logDirs := allLogDirs(cfgPath)
	switch detectInit() {
	case "systemd":
		if fileExists(systemdUnit) {
			say("Removing the systemd service")
			runQuiet("systemctl", "disable", "--now", progName)
			os.Remove(systemdUnit)
			runQuiet("systemctl", "daemon-reload")
		}
	case "openrc":
		if fileExists(openrcScript) {
			say("Removing the OpenRC service")
			runQuiet("rc-service", progName, "stop")
			runQuiet("rc-update", "del", progName, "default")
			os.Remove(openrcScript)
		}
	case "runit":
		say("Removing the runit service")
		runQuiet("sv", "down", progName)
		if d := runitServiceDir(); d != "" {
			os.Remove(filepath.Join(d, progName))
		}
		os.RemoveAll(runitDir)
	case "sysv":
		if fileExists(sysvScript) {
			say("Removing the SysV init script")
			runQuiet(sysvScript, "stop")
			if haveCmd("update-rc.d") {
				runQuiet("update-rc.d", "-f", progName, "remove")
			} else if haveCmd("chkconfig") {
				runQuiet("chkconfig", "--del", progName)
			}
			os.Remove(sysvScript)
		}
	}
	did, err := syncFirewall(nil)
	for _, d := range did {
		say("%s", d)
	}
	if err != nil {
		fmt.Println("warning:", err)
	}
	if fileExists(binPath) {
		say("Removing %s", binPath)
		os.Remove(binPath)
	}
	os.RemoveAll(svcBinDir) // the non-systemd services' copy
	if removeDesktop() {
		say("Removed the desktop app")
	}
	os.Remove(serviceLog)
	if purge {
		say("Deleting the config and logs")
		removeConfigs(cfgPath)
		for _, logDir := range logDirs {
			removeLogDir(logDir)
		}
		os.Remove(logRoot()) // only if it's now empty
		if _, _, ok := serviceIDs(); ok {
			say("Removing the %s user", svcUser)
			if haveCmd("userdel") {
				runQuiet("userdel", svcUser)
				runQuiet("groupdel", svcUser) // where userdel left it
			} else if haveCmd("deluser") {
				runQuiet("deluser", svcUser)
				runQuiet("delgroup", svcUser)
			}
		}
		if _, ok := logGroupID(); ok {
			say("Removing the %s group", logGroup)
			if haveCmd("groupdel") {
				runQuiet("groupdel", logGroup)
			} else if haveCmd("delgroup") {
				runQuiet("delgroup", logGroup)
			}
		}
	} else {
		fmt.Printf("Kept your config (%s) and logs (%s). Add --purge to delete them.\n", configRoot(), strings.Join(logDirs, ", "))
	}
	fmt.Println("Uninstalled.")
	return 0
}

// wiredOrWifi says how this machine reaches the internet: the interface
// given, or the one with the default route.
func wiredOrWifi(iface string) string {
	if iface == "" {
		b, err := os.ReadFile("/proc/net/route")
		if err != nil {
			return ""
		}
		for _, l := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(l)
			if len(f) > 2 && f[1] == "00000000" {
				iface = f[0]
				break
			}
		}
	}
	if iface == "" {
		return ""
	}
	if _, err := os.Stat("/sys/class/net/" + iface + "/wireless"); err == nil {
		return "Wi-Fi (" + iface + ")"
	}
	return "wired (" + iface + ")"
}

// ---- profiles (profile.go) ----

func profileAdmin() bool { return userMode() || os.Geteuid() == 0 }

func adminHint() string { return "Run it with sudo." }

// prepareProfile makes a profile's log folder before the service uses it.
func prepareProfile(cfg *Config) error {
	if _, err := ensureSelfSigned(cfg); err != nil {
		logWarn("making the web page's certificate failed: " + err.Error())
	}
	if err := os.MkdirAll(cfg.LogDir, 0o750); err != nil {
		return err
	}
	if _, err := syncFirewall(cfg); err != nil {
		logWarn(err.Error())
	}
	// The service starts on this profile next: give it its files first.
	protectSecrets()
	fixServiceOwnership()
	return nil
}

func profileServiceRunning() bool { return !userMode() && serviceStateText() == "running" }

func profileServiceStop() error  { return serviceControl("stop") }
func profileServiceStart() error { return serviceControl("start") }

// safeServicePath is a path that can go into a unit file or shell script
// without quoting: an absolute path of letters, numbers and / . _ - only.
func safeServicePath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-", c)) {
			return false
		}
	}
	return true
}

func shortcutProblem() string { return "" }
