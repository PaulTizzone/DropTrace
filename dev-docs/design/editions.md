# Editions

One program, one binary per front end. Each edition builds on the one before it (architecture.md): CLI (engine + analyser), Server (the CLI as a service, with alert channels and the web page), GUI (the server + window, tray and notifications), Viewer (analyser + window, no engine). Docker and Flatpak are packagings of the server and the GUI; what one can't do is a limitation, not an edition.

`about.Edition()` names what's running, in `version`, the status and the raw log's header: `viewer` (the Viewer build), `gui` (`droptrace-gui`, `defaultCommand=tray`), `server` (the `service` command, which every service definition and Docker start) and `cli` (anything else, including `run`). No build tags split the CLI from the server (Paul, 2026-12-09): the web page and alert channels are in the one binary, off until set.

## CLI

The `droptrace` command: the engine and the analyser, one static file, in every install. `run` is the monitor in the foreground; everything else is command driven, including every export: `droptrace export pdf|zip|csv|txt|log|viewer [--days N | --from D [--to D]] [--table T] [--out FILE|-]`, plus `setup`, `speedtest`, `set`, `update`, `web-password`, `profile`, `cert`, `viewer`, `default-config [events|report|secrets|scripts|compose]`.

## Server

The CLI installed as a service: `install.sh` (`--server` turns the web page on), the MSI with `TRAY=0`, `droptrace install`, Docker. Alert channels always; the web page when `WEB_PORT` is set.

### Linux service

- Runs as its own `droptrace` system user with only CAP_NET_RAW and CAP_NET_BIND_SERVICE. systemd: ambient capabilities plus sandboxing (NoNewPrivileges, ProtectSystem=full, PrivateTmp, PrivateDevices, kernel and namespace protections, RestrictAddressFamilies incl. AF_NETLINK, MemoryDenyWriteExecute, UMask 0027; no ProtectClock or ProtectHome). OpenRC, runit and SysV run `/usr/local/lib/droptrace/droptrace-service` (root:droptrace 0750, file capabilities). Falls back to root if the user can't be made.
- Groups: only the service's user is in `droptrace`; people who read the logs are in `droptrace-logs` (desktop-install adds SUDO_USER; anyone else with `logs-access`, run through sudo or the desktop app's Give access by pkexec, which adds only the account behind PKEXEC_UID or SUDO_UID, #77). The desktop app tells apart why it can't read the logs (`no_access_why`: admins, not-in-group, log-in-again for a group added since login, unreadable).
- Permissions: logs 2750/0640 owned droptrace:droptrace-logs (setgid folders, so what the service makes later takes droptrace-logs, #40); secrets.conf and the web key owned by droptrace, 0600; other config root's, world-readable. With `LOGS_READABLE_BY="admins"` (default `users`): logs 0700/0600, profile configs root:droptrace 0640, and the desktop user isn't added.
- Root commands that write logs hand them back through O_NOFOLLOW handles (`setOwnerMode`; links left alone), and do it before restarting the service.
- Under `admins` a standard user's tray and window say "Only administrators can read DropTrace's logs on this machine" (status `no_access`, grey icon, no notifications); pair it with TRAY=0. `check` warns when the tray still starts at sign-in.
- In an LXC container the unit's sandboxing needs nesting=1 (`status=226/NAMESPACE` otherwise), and the clock's sync state is the host's.

### Windows service

- Runs as its own virtual account `NT SERVICE\droptrace` (MSI `SERVICE_ACCOUNT` = `Service`, the default; `LocalService` and `LocalSystem` remain choices). SID type unrestricted, so the service SID (`serviceSID`) is in its token whatever the account; every SDDL grants that SID. `droptrace install` changes an existing service's account and path.
- Users read the logs unless `LOGS_READABLE_BY=admins`. A custom LOG_DIR gets the same protected ACL and must hold only DropTrace's files.
- Secret files are created with their SDDL already applied (CreateFile with SECURITY_ATTRIBUTES; elsewhere O_EXCL 0600).
- A non-MSI uninstall removes in-use files at the next restart (MoveFileEx). System32 tools and the non-KnownDLLs (wintrust, crypt32, iphlpapi, wlanapi) by full path.

### Docker

- The server packaged. Compose turns the web page on: HTTPS 443, redirect 80, a login whose password must be given.
- **Runs as root in the container by default** (Paul's choice): Docker gives a non-root user no capabilities (`cap_add` only reaches the bounding set; checked on Docker 29), and file capabilities are off under no-new-privileges. **As another user** (#110, Paul 2026-12-19): a commented `user:` in Compose; it pings and traces through ping sockets with their error queue (`netprobe/errqueue_linux.go`, IP_RECVERR: the kernel queues each "time exceeded" with the router that sent it), so nothing is lost, if the host's `net.ipv4.ping_group_range` includes the group; the page on 8443/8080; ./data owned by that user. Errors without ping sockets or on a port below 1024 say which. Compose drops every capability except NET_RAW and NET_BIND_SERVICE, sets no-new-privileges and a read-only filesystem, and limits memory 256m, cpus 1, pids 200. The program reads the container's memory limit (cgroup v2 or v1) and gives Go a soft limit of 40% of it, for the monitor and a `docker exec` command each (#141, `platform/memlimit_linux.go`; `GOMEMLIMIT` wins). In Known limitations.
- The web password is typed with `read -rsp` into a 0600 `.env` (Compose) or the environment (`docker run -e DT_WEB_PASSWORD`), never on a command line.
- The build image is pinned by digest (Dependabot refreshes it). Images carry an SBOM, signed provenance, /LICENSE and /NOTICE.
- Profiles under two roots, /config (mounted read-only) and /data, known from the build (`-X main.packaging=docker`, `platform.Docker()`), not by detecting a container (architecture.md, "Docker profiles"). The firewall is the host's business.
- **docker-compose.yml is written by the program** (`default-config compose`, the Configurator's `composeText` with the defaults): change the code, not the file.
- Image tags: the exact version, `X.Y` (not for pre-releases) and `latest` for every `v*` release.

## Desktop app (GUI)

- Windows (Win32 + WebView2) and Linux (GTK3, WebKitGTK 4.1, Ayatana AppIndicator, `-tags gui`). The two should look as close to identical as possible (shared page).
- Admin prompts (UAC, pkexec) for system changes. pkexec is run by full path with policy `auth_admin` (a password every time); under it the program does only `pkexecCommands`, and only on a profile's droptrace.conf.
- Admin payloads never go on a command line: Linux sends them on stdin; Windows as `@<name>`, a file in `ProgramData\DropTrace\pending\` (5-minute expiry).
- The windows only ever show the app's own page; links open in the browser; Windows ignores bridge messages from other pages. `open-folder` opens only DropTrace's own folders (`openableFolder`), never a UNC path. The Linux single-instance socket accepts the same UID only.
- WebView2 COM handlers answer QueryInterface only for IUnknown and their own IID (`handlerIIDs`). Windows strings go through `utf16z`, COM calls through SyscallN (`comMethod`).
- Update checks: the tray checks 20 s after starting, then every 6 hours, and straight away when UPDATE_CHECK is saved on. With UPDATE_CHECK on the service checks the same way, web page or not (`backend/updates.go`, #81, #147), for the page's banner and EVENT_SECURITY_UPDATE. For a newer release a check also reads its release.json (releases.md) into memory: `ReleaseInfo.Fixes` are the security fixes for this install, `FixesUnknown` says why they couldn't be checked (then an ordinary update, and said so, never "no security fix"). The app leaves a security update's notification to the monitor's event when the service is running with UPDATE_CHECK on (`updatePopup`). Setup asks "Check for updates and warn about security fixes?", yes by default (Paul, 2027-01-01): the Welcome wizard, `droptrace install` at a terminal and install.ps1 on a new install; silent installs leave it off. The dashboard's update banner (`GET /app/update`, from the last check in that process, `update.Available`) shows while a newer release is out and can't be dismissed (Paul's choice); **More info** gives `update.HowToUpdate()`'s steps for the install (Docker, Flatpak, Linux, Windows: one source shared with `droptrace update`) and the release page (only a `github.com/PaulTizzone/droptrace/releases/` address is passed on), and **Install update** in the desktop app when it can run it (`App.UpdateReady`). The Viewer never checks. It downloads SHA256SUMS, checks its signature (SHA256SUMS.sig, the release key) and the MSI against it, then runs `install-update MSI SHA256SUMS SHA256SUMS.sig` elevated, which checks the signature itself with the embedded key, copies the MSI into the admin-only updates folder and checks the copy against SHA256SUMS (stageUpdate), then msiexec by full path; downgrades are refused by the MSI's MajorUpgrade (#16). The publisher is checked too once `releasePublisher` is set (#17). "Check for updates now" (tray menu; "Check now" in Settings, desktop apps only) asks whatever UPDATE_CHECK says and always answers (newer, newest, or why it failed, GitHub's rate limit named); a newer one goes straight to the install question. On Linux, Install update runs `pkexec droptrace-gui update --yes` (pkexec allows `update` only with `--yes`), which downloads and checks the release as root itself (the app hands it no file), then the app closes its single-instance socket, starts the new program and quits; the Flatpak opens the release page. The app installs nothing by itself (#11): that's the updater's (releases.md, Automatic updates). It offers no install when a package manager installed DropTrace (`update.InstalledByOther`).
- Dashboard features: an Events section in Settings (rules by severity, on/off switches, an edit dialog with dropdowns, Add rule); an Overview incident banner and baseline strip; Details insights and incidents list; the Welcome Wizard on first launch (welcome, service details, measure or standard settings, alerts; reopenable from Settings and offered for a new profile); Settings "Your service" (report.conf); Re-measure (old vs new, one admin prompt on Save); a speed test card and a Speed tests table; a profile button and dialog in the header; the Export tab with a Viewer export card.
- The route view shows private hops before the first ISP address as "Your side", the rest as "ISP router".

### Flatpak (user mode built; packaging is #23)

The desktop app standalone: the monitor runs inside the app as the user. Config `~/.config/droptrace/profiles/<profile>`, logs `~/.local/state/droptrace/<profile>`. Autostart via the portal. Unprivileged ICMP (SOCK_DGRAM; needs net.ipv4.ping_group_range). No pkexec or service control. Acts as a viewer if a system service is found. No traceroute, hop features or CGNAT check (ping sockets can't see time-exceeded replies). App ID io.github.paultizzone.DropTrace. User mode: FLATPAK_ID or DT_USER_MODE=1.

## Scripts and RMM scripts (removed until the rewrite, #20)

The standalone scripts (engines, their installers, RMM scripts), not the programs' install scripts (`install.sh`, `packaging/windows/install.ps1`). Removed from the repo on 2026-12-15 (agreed with Paul), with the MSI's RMM script `packaging/windows/DropTrace-RMM.ps1` and its `pin-rmm.sh`: they wrote log format 2, which the programs refuse, and couldn't be installed. The last commits with them are 2b3fe1b (`scripts/`) and fd60e25 (DropTrace-RMM.ps1; the Configurator's Scripts mode and `default-config scripts` went too). Rewritten from scratch near v1.0, written last: match the programs (the raw log, the config), put them back in release.yml and CI. Notices in README, scripts.md, editions.md and Known limitations #1.

What the old scripts did (for reference at the rewrite):
- bash and PowerShell, logging only, own config `droptrace-scripts.conf` with the programs' keys, syntax and defaults: TARGETS (they use the last entry; IPv4 or IPv6), PING_EVERY, PING_TIMEOUT (≤ PING_EVERY), TRACE_EVERY, TRACE_MAX_HOPS, INTERFACE, LOG_DIR, KEEP_DAYS, MAX_LOG_SIZE, DISK_MIN_FREE, LOGS_READABLE_BY, TRACE_PROTOCOL (scripts only), CONFIG_VERSION.
- Write only the shared logs, by default into the programs' `default` profile's log folder. Dropout = 3 missed in a row. No events, verdicts, alerts or profiles.
- One DropTrace per machine: the scripts refuse to install while a program is installed; a program installs over them.
- Windows: engine in Program Files, config and logs in ProgramData with the programs' ACLs (never following links; no `icacls /T`). After setting a log folder's ACL, `platform.InheritBelow` resets everything in it, through its own handle, to the folder's inherited entries (#108: SetNamedSecurityInfoW from the desktop session doesn't propagate); reparse points, files with more than one link and anything whose final path leaves the folder are skipped. Linux systemd unit: root but sandboxed (ProtectSystem=strict with only the log folder writable).
- `collect --viewer` / `-Viewer` makes a Viewer export.
- RMM scripts: suspended on 2026-12-06. Known problems for the rewrite are listed in managed-deployment.md.

## macOS

Out of scope for the programs; keep the seams.
