// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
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

// Linux: the service (systemd, OpenRC, runit or SysV), settings changes from
// the command line or the desktop app, and a few facts only Linux knows.

var platformCommands = map[string]func(cfgPath string, opts []string) int{
	"install":            cmdInstall,
	"uninstall":          cmdUninstall,
	"start":              func(_ string, _ []string) int { return cmdServiceControl("start") },
	"stop":               func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"restart":            func(_ string, _ []string) int { return cmdServiceControl("restart") },
	"on":                 func(_ string, _ []string) int { return cmdServiceControl("start") }, // the scripts' words
	"off":                func(_ string, _ []string) int { return cmdServiceControl("stop") },
	"service-control":    func(_ string, o []string) int { return cmdServiceControl(strings.Join(o, "")) },
	"set":                cmdSet,
	"apply-config":       cmdApplyConfig,
	"apply-web-settings": cmdApplyWebSettings,
	"update":             cmdUpdate,
	"logs-access":        cmdLogsAccess,
}

const platformUsage = `  install [KEY=value ...] [--server | --http] [--no-dynamic-setup] [--firewall] [--no-start]
                      Install as a service that starts at boot (as root): copies
                      this program to /usr/local/bin/droptrace, writes the config
                      if there isn't one, and sets up systemd, OpenRC, runit or
                      SysV. Settings given here are saved to the config, e.g.
                      install "TARGETS=1.1.1.1 Cloudflare" KEEP_DAYS=30.
                      --server turns on the web page (HTTPS on 443 unless WEB_PORT
                      is given; --http for plain HTTP on 80 instead);
                      --no-dynamic-setup skips measuring the connection;
                      --firewall opens the web page's ports in firewalld or ufw
                      (WEB_FIREWALL=on; off unless given).
  uninstall [--purge] Remove what install did. --purge also deletes the config and
                      logs (from a custom LOG_DIR, only DropTrace's own files),
                      the droptrace user and the droptrace-logs group.
  start | stop | restart
                      Control the service (as root).
  set KEY=value [KEY=value ...]
                      Change settings (as root) and restart the service. Only
                      those lines of the config change.
  set --clear-removed [--yes]
                      Take the lines of settings DropTrace no longer has out of
                      the config files (as root). Any with your own
                      dates or notes are shown first; --yes doesn't ask.
  logs-access         Let your account read the logs (sudo droptrace logs-access):
                      adds it to the droptrace-logs group. Log out and back in
                      once for it to take effect.
  desktop-install     Add the desktop app (droptrace-gui) to the applications menu,
                      autostart and the admin prompt (as root; install.sh --gui does it).
  desktop-uninstall   Remove the desktop app, leaving the service.
` + updateUsage

// cmdSet changes settings from the command line:
//
//	sudo droptrace set "TARGETS=1.1.1.1 Cloudflare" KEEP_DAYS=30
//
// Same checks and same careful file edit as the Settings page, then a restart.
func cmdSet(cfgPath string, opts []string) int {
	platform.NeedRoot("changing settings")
	opts, yes := takeYes(opts)
	changes, err := config.SetArgs(opts, os.Stdin, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return web.ApplyInvalid
	}
	if _, ok := changes[config.ClearRemovedKey]; ok && len(config.RemovedSettings(cfgPath)) == 0 {
		delete(changes, config.ClearRemovedKey)
		if len(changes) == 0 {
			fmt.Println("No removed settings in the config files: nothing to clear.")
			return 0
		}
	} else if ok && !yes && !okToClear(config.RemovedNotes(cfgPath)) {
		fmt.Println("Nothing was changed.")
		return 1
	}
	if err := autoUpdateRefused(changes); err != nil {
		fmt.Fprintf(os.Stderr, "Not saved: %v\n", err)
		return web.ApplyInvalid
	}
	b, _ := json.Marshal(changes)
	code := applyConfig(cfgPath, []string{base64.RawURLEncoding.EncodeToString(b)}, config.ChangeCommand)
	switch code {
	case web.ApplyOK:
		fmt.Println("Saved. Service:", platform.ServiceStateText())
		if cfg, _, err := config.LoadConfig(cfgPath); err == nil {
			if n := web.WebLoginNotice(cfg); n != "" {
				fmt.Println(n)
			}
		}
	case web.ApplyInvalid:
		cur, _, _ := config.FileValues(cfgPath)
		if _, err := config.BuildConfig(config.MergeValues(cur, changes), false); err != nil {
			fmt.Fprintf(os.Stderr, "Not saved, the settings have problems:\n%s\n", human.Indent(err.Error()))
		}
	case web.ApplyNoRestart:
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
	return applyConfig(cfgPath, opts, config.ChangeSettings)
}

// applyConfig saves the changes, noting how they came (config.ChangeSettings
// from the desktop app, config.ChangeCommand from `set`).
func applyConfig(cfgPath string, opts []string, how string) int {
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, about.Name+": apply-config needs root (the desktop app runs it through pkexec)")
		return web.ApplyWriteFailed
	}
	if len(opts) < 1 {
		return web.ApplyInvalid
	}
	b, err := web.PayloadArg(opts[0])
	if err != nil {
		return web.ApplyInvalid
	}
	var changes map[string]string
	if json.Unmarshal(b, &changes) != nil {
		return web.ApplyInvalid
	}
	for k := range changes {
		if !config.IsChangeKey(k) {
			delete(changes, k)
		}
	}
	if code := saveSettings(cfgPath, changes, how, platform.ChangedBy()); code != web.ApplyOK {
		return code
	}
	return restartAfterSave(cfgPath)
}

// saveSettings writes the changes and does what they need as root (the log
// folder, the certificate, the firewall, the files' owners), without
// restarting the service: apply-config and the web page's helper (#80).
func saveSettings(cfgPath string, changes map[string]string, how, by string) int {
	if err := autoUpdateRefused(changes); err != nil {
		platform.LogError("Settings weren't saved: " + err.Error())
		return web.ApplyInvalid
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		platform.LogError("Settings weren't saved: " + err.Error())
		return web.ApplyWriteFailed
	}
	names := config.ChangeNames(changes, config.RemovedSettings(cfgPath))
	if err := config.ApplySettingsNotedBy(cfgPath, changes, how, by); err != nil {
		platform.LogError("Settings weren't saved: " + err.Error())
		if config.IsInvalidSettings(err) {
			return web.ApplyInvalid
		}
		return web.ApplyWriteFailed
	}
	platform.LogInfo("Settings changed: " + strings.Join(names, ", "))
	if cfg, _, err := config.LoadConfig(cfgPath); err == nil {
		os.MkdirAll(cfg.LogDir, 0o750)
		system.EnsureSelfSigned(cfg)
		// Not from the web page (#80): nothing it may change moves the
		// firewall rule (config.WebSaveCheck), and its helper can't reach it.
		if config.IsActiveConfig(cfgPath) && how != config.ChangeWeb {
			did, err := system.SyncFirewall(cfg)
			for _, d := range did {
				platform.LogInfo(d)
			}
			if err != nil {
				platform.LogWarn(err.Error())
			}
		}
	}
	if how != config.ChangeWeb { // the web page can't change them
		syncAutoUpdate()
	}
	// Before the restart, not just on exit: a new log folder or certificate
	// is root's until then, and the service couldn't write or read it.
	system.ProtectSecrets()
	system.FixServiceOwnership()
	return web.ApplyOK
}

// restartAfterSave restarts the service when cfgPath is the profile it
// monitors.
func restartAfterSave(cfgPath string) int {
	if config.IsActiveConfig(cfgPath) && platform.ServiceStateText() == "running" { // another profile's settings wait until it's used
		if err := system.ServiceControl("restart"); err != nil {
			platform.LogError("Settings were saved, but the service didn't restart: " + err.Error())
			return web.ApplyNoRestart
		}
	}
	return web.ApplyOK
}

// runWarning warns about setups that make the evidence wrong.
func runWarning() string {
	if platform.DetectInit() != "container" {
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
	gw := netprobe.DefaultGateway("")
	_, docker, _ := net.ParseCIDR("172.16.0.0/12")
	if gw != nil && docker.Contains(gw) {
		return "this container seems to use Docker's bridge network (gateway " + gw.String() + "). " +
			"Run it with host networking (network_mode: host) so it sees your real router, or the verdicts will be wrong."
	}
	return ""
}

func say(format string, a ...any) { fmt.Printf("==> "+format+"\n", a...) }

func cmdInstall(cfgPath string, opts []string) int {
	platform.NeedRoot("install")
	overrides := map[string]string{}
	noStart, updating := false, false
	opts = installFlags(cfgPath, opts, overrides)
	for _, o := range opts {
		switch o {
		case "--no-start":
			noStart = true
			continue
		case "--update": // run by `droptrace update`: asks nothing, notes an update
			updating = true
			continue
		}
		eq := strings.IndexByte(o, '=')
		if eq <= 0 {
			platform.Die("install takes settings as KEY=value (got %q)", o)
		}
		k := strings.ToUpper(strings.TrimPrefix(o[:eq], "--"))
		k = strings.ReplaceAll(k, "-", "_")
		if !config.IsKnownKey(k) {
			platform.Die("unknown setting %s (see: %s default-config)", k, about.Name)
		}
		overrides[k] = o[eq+1:]
	}
	initSys := platform.DetectInit()
	if initSys == "container" {
		fmt.Printf("This is a container, so there's nothing to install: the container runs \"%s service\" itself.\n", about.Name)
		fmt.Println("Change settings with DT_ environment variables (or a config file mounted at /config) and restart the container.")
		return 0
	}

	// The install's layout: written on a new install, refused if another
	// version set it up (system/layout.go).
	if err := system.CheckLayout(); err != nil {
		platform.Die("%v", err)
	}
	// What installed it, which says what may update it (#148). An update
	// keeps it.
	record := config.WriteInstalledBy
	if updating {
		record = config.KeepInstalledBy
	}
	if err := record(config.ByInstaller); err != nil {
		fmt.Println("warning: couldn't note how DropTrace was installed, so automatic updates won't be available:", err)
	}
	if err := autoUpdateRefused(overrides); err != nil {
		platform.Die("%v", err)
	}

	// 1. The program
	self, err := os.Executable()
	if err != nil {
		platform.Die("can't find this program's own file: %v", err)
	}
	self, _ = filepath.EvalSymlinks(self)
	if self != platform.BinPath {
		say("Installing the program to %s", platform.BinPath)
		if err := platform.CopyFile(self, platform.BinPath, 0o755); err != nil {
			platform.Die("can't copy the program: %v", err)
		}
	}

	// 2. The config files (never overwritten; settings given here are saved into them)
	if human.FileExists(cfgPath) {
		say("Keeping your config in %s", filepath.Dir(cfgPath))
	} else {
		say("Writing the config to %s", filepath.Dir(cfgPath))
	}
	how := config.ChangeUpdate
	if !updating {
		how = config.ChangeInstall
		askUpdateCheckAtInstall(cfgPath, overrides)
		askWebLoginAtInstall(cfgPath, overrides)
	}
	if err := config.SaveConfigSet(cfgPath, overrides, true); err != nil {
		platform.Die("those settings have problems, so nothing was changed:\n%s", human.Indent(err.Error()))
	}
	config.NoteInstall(cfgPath, how, overrides, platform.ChangedBy())
	cfg := mustConfig(cfgPath)
	if made, err := system.EnsureSelfSigned(cfg); err != nil {
		fmt.Println("warning: making the web page's certificate failed:", err)
	} else if made {
		say("Made a self-signed certificate for the web page (%s cert show)", about.Name)
	}
	if err := os.MkdirAll(cfg.LogDir, 0o750); err != nil {
		platform.Die("can't create %s: %v", cfg.LogDir, err)
	}
	// The service's own user (see system/svcuser_linux.go): it owns the logs and
	// reads the secrets; root keeps the config.
	asUser := true
	if err := system.EnsureServiceUser(); err != nil {
		fmt.Printf("warning: %v; the service will run as root instead\n", err)
		asUser = false
	} else {
		say("The service runs as the %s user", platform.SvcUser)
		system.ProtectSecrets()
		system.FixServiceOwnership()
	}
	if config.CfgExplicit || config.IsActiveConfig(cfgPath) {
		did, err := system.SyncFirewall(cfg)
		for _, d := range did {
			say("%s", d)
		}
		if err != nil {
			fmt.Println("warning:", err)
		}
	}
	if p, err := netprobe.NewPinger(cfg.Interface, false); err != nil {
		fmt.Println("warning:", err)
	} else {
		p.Close()
	}

	// 3. The service
	cfgArg := ""
	if config.CfgExplicit { // otherwise the service runs the active profile
		// The path goes into a systemd unit or a shell script as it is.
		if abs, err := filepath.Abs(cfgPath); err == nil {
			cfgPath = abs
		}
		if !system.SafeServicePath(cfgPath) {
			platform.Die("the service can't use %q: a config path for the service may only have letters, numbers and / . _ - in it (no spaces)", cfgPath)
		}
		cfgArg = " --config " + cfgPath
	}
	// The other init systems run a copy that carries its capabilities.
	daemon := platform.BinPath
	if asUser && initSys != "systemd" && initSys != "none" {
		_, gid, _ := platform.ServiceIDs()
		if err := system.InstallServiceBinary(platform.BinPath, gid); err != nil {
			fmt.Printf("warning: %v; the service will run as root instead\n", err)
			asUser = false
		} else {
			daemon = platform.SvcBinPath
		}
	}
	starting := time.Now()
	switch initSys {
	case "systemd":
		say("Setting up the systemd service")
		must(os.WriteFile(platform.SystemdUnit, []byte(systemdUnitText(cfgArg, asUser)), 0o644))
		// The web page's settings helper (#80): started by its path unit
		// when the service leaves a request.
		must(os.WriteFile(platform.SettingsServiceUnit, []byte(settingsServiceUnitText(cfgArg)), 0o644))
		must(os.WriteFile(platform.SettingsPathUnit, []byte(settingsPathUnitText), 0o644))
		must(platform.RunQuiet("systemctl", "daemon-reload"))
		must(platform.RunQuiet("systemctl", "enable", about.Name))
		must(platform.RunQuiet("systemctl", "enable", "--now", about.Name+"-settings.path"))
		if !noStart {
			must(platform.RunQuiet("systemctl", "restart", about.Name))
		}
		syncAutoUpdate()
	case "openrc":
		say("Setting up the OpenRC service")
		must(os.WriteFile(platform.OpenrcScript, []byte(openrcScriptText(daemon, cfgArg, asUser)), 0o755))
		must(platform.RunQuiet("rc-update", "add", about.Name, "default"))
		if !noStart {
			platform.RunQuiet("rc-service", about.Name, "stop")
			must(platform.RunQuiet("rc-service", about.Name, "start"))
		}
	case "runit":
		say("Setting up the runit service")
		must(os.MkdirAll(platform.RunitDir, 0o755))
		run := fmt.Sprintf("#!/bin/sh\nexec 2>&1\nexec %s service%s\n", daemon, cfgArg)
		if asUser {
			run = fmt.Sprintf("#!/bin/sh\nexec 2>&1\nexec chpst -u %s:%s %s service%s\n", platform.SvcUser, platform.SvcUser, daemon, cfgArg)
		}
		must(os.WriteFile(filepath.Join(platform.RunitDir, "run"), []byte(run), 0o755))
		link := runitServiceDir()
		if link == "" {
			platform.Die("can't find runit's service folder (/var/service or /etc/runit/runsvdir/default)")
		}
		dst := filepath.Join(link, about.Name)
		if !human.FileExists(dst) {
			must(os.Symlink(platform.RunitDir, dst))
		}
		if !noStart {
			time.Sleep(6 * time.Second) // runsvdir picks new services up within 5 seconds
			platform.RunQuiet("sv", "restart", about.Name)
		}
	case "sysv":
		say("Setting up the SysV init script")
		must(os.WriteFile(platform.SysvScript, []byte(sysvScriptText(daemon, cfgArg, asUser)), 0o755))
		switch {
		case platform.HaveCmd("update-rc.d"):
			must(platform.RunQuiet("update-rc.d", about.Name, "defaults"))
		case platform.HaveCmd("chkconfig"):
			must(platform.RunQuiet("chkconfig", "--add", about.Name))
		default:
			fmt.Println("warning: couldn't find update-rc.d or chkconfig; add", platform.SysvScript, "to your startup scripts yourself")
		}
		if !noStart {
			platform.RunQuiet(platform.SysvScript, "stop")
			must(platform.RunQuiet(platform.SysvScript, "start"))
		}
	default:
		say("No supported init system found, so no service was set up.")
		fmt.Printf("Start it with \"%s service\" from your own startup script or supervisor.\n", about.Name)
		return 0
	}
	fmt.Println()
	switch {
	case noStart:
		fmt.Println("Installed. Start it with:", about.Name, "start")
	case waitRecording(cfg.LogDir, starting, recordingWait):
		fmt.Println("Installed and running.")
	default:
		fmt.Println(notRecordingText(initSys))
	}
	if line := web.WebPageLine(cfg); line != "" {
		fmt.Println(line)
	}
	fmt.Printf("Settings:    %s   (then: %s restart)\n", cfgPath, about.Name)
	fmt.Printf("Logs:        %s\n", cfg.LogDir)
	if w := utcWarning(cfg); w != "" {
		fmt.Println("\nWarning: " + w)
	}
	return 0
}

func must(err error) {
	if err != nil {
		platform.Die("%v", err)
	}
}

func runitServiceDir() string {
	for _, d := range []string{"/var/service", "/etc/runit/runsvdir/default", "/etc/service"} {
		if human.FileExists(d) {
			return d
		}
	}
	return ""
}

// recordingWait is how long an install waits for the service it started to
// be recording before it says that it isn't.
const recordingWait = 20 * time.Second

// waitRecording waits for a monitor of this version, started since at, to be
// recording to logDir (#189): an init system can start a service that never
// gets that far, and keep retrying it.
func waitRecording(logDir string, at time.Time, wait time.Duration) bool {
	for end := time.Now().Add(wait); ; time.Sleep(250 * time.Millisecond) {
		if st, fresh := engine.ReadStatus(logDir); fresh && st.Version == about.Version && st.Started >= at.Unix()-1 {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
	}
}

// notRecordingText is what an install says of a service that was started but
// isn't recording, and where to look.
func notRecordingText(initSys string) string {
	look := about.Name + " check"
	switch initSys {
	case "systemd":
		look += ", then journalctl -u " + about.Name + " -n 50"
	case "openrc", "sysv":
		look += ", then " + platform.ServiceLog
	}
	return fmt.Sprintf("Warning: installed, but the monitor isn't recording %d seconds after it was started.\n"+
		"See whether it is now: %s status\nIf it still isn't:     %s\n", int(recordingWait.Seconds()), about.Name, look)
}

// openrcScriptText is the OpenRC service. supervise-daemon opens the output
// log as command_user, who can't make a file in /var/log, so root makes it
// first, before every start (#189).
func openrcScriptText(daemon, cfgArg string, asUser bool) string {
	user, pre := "", ""
	if asUser {
		owner := platform.SvcUser + ":" + platform.SvcUser
		user = "\ncommand_user=\"" + owner + "\""
		pre = "\nstart_pre() {\n\tcheckpath -f -o " + owner + " -m 0640 \"$output_log\"\n}\n"
	}
	return fmt.Sprintf(`#!/sbin/openrc-run
name="%[1]s"
description="DropTrace: internet dropout monitor"
command="%[2]s"
command_args="service%[3]s"%[5]s
supervisor="supervise-daemon"
respawn_delay=5
respawn_max=0
output_log="%[4]s"
error_log="%[4]s"

depend() {
	need net
	after firewall
}
%[6]s`, about.Name, daemon, cfgArg, platform.ServiceLog, user, pre)
}

func sysvScriptText(daemon, cfgArg string, asUser bool) string {
	start := `"$DAEMON" service` + cfgArg
	if asUser {
		// Run as the droptrace user: setpriv (util-linux) where there is one, else su.
		if p := system.RunAsServiceUser(); p != "" {
			start = p + ` "$DAEMON" service` + cfgArg
		} else {
			start = `su -s /bin/sh -c 'exec "$0" service` + cfgArg + `' ` + platform.SvcUser + ` "$DAEMON"`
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
`, about.Name, daemon, platform.ServiceLog, start)
}

// systemdUnitText is the service: as the droptrace user with only the two
// capabilities it needs, and the usual sandboxing (asUser), or as root.
func systemdUnitText(cfgArg string, asUser bool) string {
	user := ""
	if asUser {
		user = `User=` + platform.SvcUser + `
Group=` + platform.SvcUser + `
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
ExecStart=%s service%s
Restart=always
RestartSec=5
%s
[Install]
WantedBy=multi-user.target
`, platform.BinPath, cfgArg, user)
}

// settingsPathUnitText starts the web page's settings helper when the
// service leaves a request (#80).
const settingsPathUnitText = `[Unit]
Description=DropTrace: watch for settings saved on the web page

[Path]
PathExistsGlob=/var/lib/droptrace/web-settings/in/*.req
Unit=droptrace-settings.service

[Install]
WantedBy=multi-user.target
`

// settingsServiceUnitText is the web page's settings helper: root, but held
// by systemd to DropTrace's own folders (the rest of the system is
// read-only to it), with only the capabilities a save needs, no network
// traffic (the IP families are for iptables' sockets when ufw is used) and
// no access to people's home folders.
func settingsServiceUnitText(cfgArg string) string {
	return fmt.Sprintf(`[Unit]
Description=DropTrace: save the settings changed on the web page
StartLimitIntervalSec=60
StartLimitBurst=30

[Service]
Type=oneshot
ExecStart=%s apply-web-settings%s
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=-/etc/droptrace -/var/log/droptrace -/var/lib/droptrace
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectHostname=yes
ProtectClock=yes
CapabilityBoundingSet=CAP_CHOWN CAP_FOWNER CAP_DAC_OVERRIDE CAP_DAC_READ_SEARCH
PrivateNetwork=yes
RestrictAddressFamilies=AF_UNIX
IPAddressDeny=any
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
UMask=0022
`, platform.BinPath, cfgArg)
}

// cmdApplyWebSettings is the web page's settings helper (#80): systemd's
// droptrace-settings.service runs it as root when a request arrives.
func cmdApplyWebSettings(cfgPath string, opts []string) int {
	if os.Geteuid() != 0 || len(opts) > 0 {
		fmt.Fprintln(os.Stderr, about.Name+": apply-web-settings is for systemd to run (droptrace-settings.service), as root")
		return 1
	}
	// Once, then again for a request that came in meanwhile.
	for i := 0; i < 2 && processWebSaves(cfgPath); i++ {
	}
	return 0
}

func cmdServiceControl(action string) int {
	platform.NeedRoot(action)
	if err := system.ServiceControl(action); err != nil {
		platform.Die("%v", err)
	}
	fmt.Printf("%s: %s done. Service: %s\n", about.Name, action, platform.ServiceStateText())
	return 0
}

// cmdLogsAccess lets the person asking read the logs (#77): it adds the
// account behind pkexec (the desktop app's Give access, with an
// administrator's password) or sudo to the droptrace-logs group. Only that
// account: there's nothing to name.
func cmdLogsAccess(_ string, opts []string) int {
	platform.NeedRoot("logs-access")
	if len(opts) > 0 {
		platform.Die("logs-access takes no options: it gives the account behind sudo (or the desktop app) access")
	}
	uid := os.Getenv("PKEXEC_UID")
	if uid == "" {
		uid = os.Getenv("SUDO_UID")
	}
	u, err := user.LookupId(uid)
	if uid == "" || err != nil || u.Uid == "0" {
		platform.Die("run it as sudo %s logs-access from the account that should read the logs (root reads them already)", about.Name)
	}
	if system.ActiveLogsAdminOnly() {
		platform.Die("LOGS_READABLE_BY is admins, so only administrators can read the logs. Set LOGS_READABLE_BY=users first (Settings, Logs and cleanup)")
	}
	if err := system.EnsureServiceUser(); err != nil {
		platform.Die("%v", err)
	}
	if err := system.AddToLogGroup(u.Username); err != nil {
		platform.Die("%v", err)
	}
	fmt.Printf("Added %s to the %s group, which reads the logs: log out and back in once for it to take effect.\n", u.Username, platform.LogGroup)
	return 0
}

func cmdUninstall(cfgPath string, opts []string) int {
	platform.NeedRoot("uninstall")
	purge := false
	for _, o := range opts {
		if o == "--purge" {
			purge = true
		} else {
			platform.Die("unknown option %q", o)
		}
	}
	logDirs := config.AllLogDirs(cfgPath)
	switch platform.DetectInit() {
	case "systemd":
		if human.FileExists(platform.SystemdUnit) {
			say("Removing the systemd service")
			platform.RunQuiet("systemctl", "disable", "--now", about.Name)
			os.Remove(platform.SystemdUnit)
		}
		if human.FileExists(platform.SettingsPathUnit) || human.FileExists(platform.SettingsServiceUnit) {
			platform.RunQuiet("systemctl", "disable", "--now", about.Name+"-settings.path")
			os.Remove(platform.SettingsPathUnit)
			os.Remove(platform.SettingsServiceUnit)
		}
		system.SyncAutoUpdate(false, "")
		platform.RunQuiet("systemctl", "daemon-reload")
		system.RemoveWebSave()
	case "openrc":
		if human.FileExists(platform.OpenrcScript) {
			say("Removing the OpenRC service")
			platform.RunQuiet("rc-service", about.Name, "stop")
			platform.RunQuiet("rc-update", "del", about.Name, "default")
			os.Remove(platform.OpenrcScript)
		}
	case "runit":
		say("Removing the runit service")
		platform.RunQuiet("sv", "down", about.Name)
		if d := runitServiceDir(); d != "" {
			os.Remove(filepath.Join(d, about.Name))
		}
		os.RemoveAll(platform.RunitDir)
	case "sysv":
		if human.FileExists(platform.SysvScript) {
			say("Removing the SysV init script")
			platform.RunQuiet(platform.SysvScript, "stop")
			if platform.HaveCmd("update-rc.d") {
				platform.RunQuiet("update-rc.d", "-f", about.Name, "remove")
			} else if platform.HaveCmd("chkconfig") {
				platform.RunQuiet("chkconfig", "--del", about.Name)
			}
			os.Remove(platform.SysvScript)
		}
	}
	did, err := system.SyncFirewall(nil)
	for _, d := range did {
		say("%s", d)
	}
	if err != nil {
		fmt.Println("warning:", err)
	}
	if human.FileExists(platform.BinPath) {
		say("Removing %s", platform.BinPath)
		os.Remove(platform.BinPath)
	}
	os.RemoveAll(platform.SvcBinDir) // the non-systemd services' copy
	if found, closed := removeDesktop(); found {
		if closed > 0 {
			say("Closed the desktop app where it was open")
		}
		say("Removed the desktop app")
	}
	os.Remove(platform.ServiceLog)
	if p := update.AutoStateFile(); p != "" {
		os.Remove(p)
	}
	if p := config.InstalledByFile(); p != "" {
		os.Remove(p)
	}
	if d := updatesDir(); d != "" {
		os.RemoveAll(d) // root's own, 0700: only update folders and their lock
	}
	system.RemoveRequests()
	if purge {
		say("Deleting the config and logs")
		config.RemoveConfigs(cfgPath)
		removeRunnerWelcome() // yours only, so the Welcome Wizard shows again
		logstore.PurgeLogs(logDirs)
		if _, _, ok := platform.ServiceIDs(); ok {
			say("Removing the %s user", platform.SvcUser)
			if platform.HaveCmd("userdel") {
				platform.RunQuiet("userdel", platform.SvcUser)
				platform.RunQuiet("groupdel", platform.SvcUser) // where userdel left it
			} else if platform.HaveCmd("deluser") {
				platform.RunQuiet("deluser", platform.SvcUser)
				platform.RunQuiet("delgroup", platform.SvcUser)
			}
		}
		if _, ok := system.LogGroupID(); ok {
			say("Removing the %s group", platform.LogGroup)
			if platform.HaveCmd("groupdel") {
				platform.RunQuiet("groupdel", platform.LogGroup)
			} else if platform.HaveCmd("delgroup") {
				platform.RunQuiet("delgroup", platform.LogGroup)
			}
		}
	} else {
		fmt.Printf("Kept your config (%s) and logs (%s). Add --purge to delete them.\n", config.ConfigRoot(), strings.Join(logDirs, ", "))
	}
	fmt.Println("Uninstalled.")
	return 0
}

func shortcutProblem() string { return "" }
