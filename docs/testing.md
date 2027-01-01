# Testing status

> [!IMPORTANT]
> **DropTrace is tested on five systems only:** Debian 13, Arch Linux (CachyOS), Red Hat Enterprise Linux 10, Windows 11 Pro and Windows Server 2022, all on x64. Everything else in the supported-systems lists ([Linux](server.md#supported-systems), [Windows](windows.md#supported-systems)) is built to work and should, but **isn't tested**. Try it somewhere that doesn't matter first, and please [open an issue](https://github.com/PaulTizzone/droptrace/issues) if something breaks.
>
> **The checklists below are only partly done.** A ticked box passed on that system, in the version shown. Each release is installed and updated on every test system and its dropouts, exports and web page are tried ([status](../dev-docs/status.md)), but not every box below has been ticked. Anything unticked has only run in the development container and in CI ([below](#what-ci-and-the-sandbox-check)).

## The test systems

DropTrace is free and tested by one person in his spare time, so each test system stands in for its family. Arch runs on a real laptop on a real home connection; Debian 13 (and the Docker image) run in Proxmox containers; the rest are Proxmox virtual machines.

| Test system | Stands in for | What's tested there |
|---|---|---|
| **Arch Linux / CachyOS** (KDE Plasma, a real laptop and a VM) | Arch, CachyOS, Manjaro, EndeavourOS | Everything on Linux: the desktop app, the service, real dropouts and verdicts, the report |
| **Debian 13** (Proxmox container, no desktop) | Debian, Ubuntu, Mint, Pop!_OS, Raspberry Pi OS | The server edition, the CLI, Docker |
| **Red Hat Enterprise Linux 10** (VM, no desktop) | RHEL, Rocky, AlmaLinux, Oracle Linux, Fedora | The server edition and CLI under SELinux enforcing |
| **Windows 11 Pro** (VM) | Windows 10 and 11, every edition | Everything on Windows: the MSI, tray app and window, the service, application control |
| **Windows Server 2022**, Desktop Experience (VM) | Windows Server 2016–2025, Server Core | A managed install: silent MSI, the service, the web page |

Tick a box only when it has passed on that system, and add the version it passed in.

### Every release

Once it's published, before the release counts as done:

- [x] The release's files: every edition's programs, the MSIs and ZIPs, `install.sh`, `install.ps1`, `SHA256SUMS` and `SHA256SUMS.sig`, the SBOM and the provenance (v0.5.1-beta)
- [x] `openssl dgst -sha256 -verify cmd/droptrace/release-key.pem -signature SHA256SUMS.sig SHA256SUMS` says Verified OK (v0.5.1-beta)
- [x] The Docker image: `latest` and the version's tag are the same image; `docker compose pull && docker compose up -d` runs it (v0.5.1-beta)
- [x] The Configurator page is live for the new version (v0.5.1-beta)
- [x] `install.sh` (Debian and RHEL) and `install.ps1` (Windows 11) install the new version (v0.5.1-beta)
- [x] Upgrades with `droptrace update` on all six test machines (Windows run elevated; Docker with `docker compose pull`) (v0.6.0-beta to v0.7.0-beta)
- [x] [Automatic updates](automatic-updates.md) with test releases, before v0.13.0-beta: an update by itself on the Debian container, RHEL 10, CachyOS, Windows 11 and Server 2022; on Windows 11 and a Linux container, an installer that fails, a monitor that doesn't start afterwards, and the alerts; the guide's timers on the Docker host, Alpine (OpenRC) and Windows
- [ ] Automatic updates from a real release
- [ ] Upgrades the other ways: Windows by running the new MSI (double-clicked, as most people do) and through the tray's **Install update**; Linux through the desktop app's **Install update** and by running `install.sh` again

### Arch Linux / CachyOS

- [ ] Install from a release (`install.sh --gui`) and from source (`--from-source --gui`); uninstall with `--purge` leaves no `/etc/droptrace`, `/var/lib/droptrace` or `droptrace-logs` group
- [ ] The systemd service as the `droptrace` user, with its sandboxing and two capabilities
- [ ] Desktop app on KDE: tray icon and notifications, the window, welcome wizard, Re-measure, speed test card (Quick and Full, against Cloudflare, with no password prompt: the service runs it; Stop; a second test within 5 minutes asks first; a user not in `droptrace-logs` is told they can't ask)
- [ ] Overview and Details: hovering over a summary block, and Tab to its (i), opens what it counts; it stays open as the numbers refresh; on a phone (the web page) a tap opens and closes it
- [ ] Saving settings through pkexec (a password every time; only the app's own commands); `secrets.conf` shown as set / not set; **Test the saved one**
- [ ] Profiles: new, switch with the service running (also from the tray's **Profiles** menu), rename, delete
- [ ] Settings → **Web page**: turn it on with a user name and password (one pkexec prompt), the address and **Open** work from another machine, ufw/firewalld ports opened; turning it off closes them
- [ ] The baseline measured on a real connection
- [ ] A real dropout for each verdict (Wi-Fi off, router unplugged, the modem's WAN cable pulled), with `HOP_COUNT=auto`, the TCP checks every 2 s in the raw log, and the verdict with its evidence in the events log and the report
- [ ] `LAN_ADDRESSES` set to a device of your own on the LAN: `check` saying whether it answers, and its box on the dashboard's path
- [ ] On Wi-Fi: the baseline, report and speed tests say Wi-Fi; leaving the access point's range logs `WIFI … disconnected` (and `connected` on return) and gives a Local network verdict; the Wi-Fi network's name and signal show on the dashboard (Windows and Linux)
- [ ] The raw log has `TRAFFIC` every 10 seconds (a download shows in it), a wired card's `ADAPTER … link … Mbps` at the start, and `ADDRESS … IPv4 …` at the start; renewing the address (`ipconfig /renew`, or a new DHCP lease) logs the change. On Linux, unplugging and replugging the cable within 3 seconds logs `link dropped 1 time between checks`, and a dropout around it gets the Local network verdict (Windows and Linux)
- [ ] The CGNAT check reads "No" behind pfSense with a static IP
- [ ] Web page over HTTPS in Firefox and Chrome: login, lockout, the redirect on port 80, behind HAProxy (`WEB_TRUSTED_PROXY`); sign-in lines in the journal
- [ ] `droptrace web-password` at a terminal
- [ ] Alert channels: Discord and ntfy, each alert and a digest; email through Gmail (an app password) and to a mail server on the LAN with `none`
- [ ] The PDF report and evidence ZIP from real data, opened in a PDF viewer and a spreadsheet
- [ ] `LOGS_READABLE_BY=admins` (the window says only administrators can read the logs) and a custom `LOG_DIR`
- [ ] `INTERFACE` set to one adapter
- [ ] The [Configurator](configurator.md) in Firefox and Chrome: open this machine's config files, change some, the files back on the machine pass `droptrace check`, only the changed lines differ. Copy as shell command pasted into an SSH session
- [ ] The Viewer AppImage on KDE: double-click, pick a Viewer export from the Debian server in the file dialog, the dashboard in Firefox; Open another file; it stops a few minutes after the tab closes; its temp folder is gone afterwards

### Debian 13

- [ ] Server edition: `install.sh --server` asking for the login (and, skipped with Enter, the closing line saying the page is off until it has one; not asked again on a reinstall), `web-password --user`, the systemd service, the page over HTTPS from another machine; uninstall with `--purge` leaves no `/etc/droptrace`, `/var/log/droptrace` or `droptrace-logs` group (`getent group droptrace-logs` prints nothing)
- [x] CLI: `check`, `set --stdin`, `profile`, every `export` format (v0.5.1-beta)
- [x] `export viewer` from the server and the CLI, opened in the Viewer on another machine: same numbers, checksums all match (v0.5.1-beta)
- [ ] Docker with a Compose file from the Configurator (a few settings changed, an alert channel with its URL in `.env`): it starts and uses them
- [ ] Docker with `DT_WEB_SETTINGS: "on"`: a speed test and Re-measure from the page, Settings' Test buttons, and the lines from **Show the lines to copy** pasted into `docker-compose.yml` give the settings chosen; without it, or with no login, the page is read-only
- [ ] Docker with Compose: every capability dropped but two, read-only filesystem, a long PDF and ZIP export within the 256 MB limit, logs in `./data/default/`, a second container with `DT_PROFILE`, and the start-up warning for files from before profiles

### Red Hat Enterprise Linux 10

- [ ] `install.sh --server` after a purge asks for the login at the terminal; through `ssh host 'curl ... | sudo sh -s -- --server'` (no terminal) it doesn't ask and says how
- [x] Server edition under SELinux enforcing: the service starts with its capabilities, binds ports 443 and 80, writes its logs; no denials in `ausearch -m avc` (v0.5.1-beta)
- [ ] The install opens 443 and 80 in firewalld and the page is reachable from another machine; `set WEB_PORT=8443` moves it; `uninstall` closes them; without `--firewall` firewalld is left alone; a port opened by hand beforehand (as a port or as the `http`/`https` services) stays open, and nothing is recorded in `/etc/droptrace/firewall`
- [ ] CLI: `check`, `status`, `export pdf`; uninstall with `--purge` leaves no `/etc/droptrace` or `droptrace-logs` group

### Windows 11 Pro

- [ ] MSI: install, upgrade from the previous release's MSI by double-clicking it, repair, uninstall, uninstall with `PURGE=1` (from your own session: the Welcome Wizard shows again on reinstall)
- [ ] The service as `NT SERVICE\droptrace`; folder permissions by its SID; `secrets.conf` and the web key locked down
- [ ] The window (WebView2) opens and works (test this early: its handlers answer only their own interfaces); tray icon, notifications, the welcome wizard, the speed test with no UAC prompt (the service runs it, through `ProgramData\DropTrace\requests\`), as a standard user too
- [ ] Saving settings through UAC, with the settings passed through `ProgramData\DropTrace\pending\`, as a standard user and as an administrator
- [ ] Profiles, including the firewall rule following the profile switched to, and switching from the tray's **Profiles** menu
- [ ] Settings → **Web page**: on with a login through UAC (the password through `pending\`, never on a command line), the firewall rule, the page from another machine; turning it off
- [ ] Web page over HTTPS with its firewall rule; sign-ins in the Application log (event IDs 10–12)
- [ ] `LOGS_READABLE_BY=admins`: the ACLs, and the tray and window as a standard user
- [ ] A real dropout through the VM's network (the host's Wi-Fi off) gives a sensible verdict
- [ ] Without the MSI: `install.ps1`, the Start menu and sign-in shortcuts, uninstall finishing at the next restart
- [ ] `droptrace web-password` in a console
- [ ] The Viewer exe: double-click and pick a file, drag a ZIP onto it, the window, Save As for each export, Open another file; under WDAC and SmartScreen
- [x] Updating from the tray from the previous release (downloaded, checked against the signed SHA256SUMS, installed through the admin-only folder, where the administrator step checks the signature itself: #16) (v0.4.0-beta to v0.5.0-beta)
- [ ] With an App Control for Business (WDAC) policy enforced and Defender's ASR rules in block mode, using the hash rules in [Hardened and managed installs](hardening.md)

### Windows Server 2022

- [ ] Silent MSI install with `TRAY=0` as SYSTEM (the way an RMM tool runs it), and a silent upgrade from the previous release
- [ ] Upgrade from the previous release by double-clicking the new MSI
- [ ] `droptrace.exe install --server` (no MSI) at an administrator's console asks for the login and makes the service as `NT SERVICE\droptrace`; through `ssh host 'droptrace.exe install --server'` it doesn't ask and says how (#84)
- [ ] The service, its pings and traceroutes, `w32tm` clock check, folder permissions
- [x] Web page with `WEB_PORT=443` and its firewall rule, reached from another machine (v0.5.1-beta)

## Supported in theory, not tested

These are built for, and checked by CI or reasoning where they can be, but nobody has run them:

- **Linux:** openSUSE and SLES, Alpine (OpenRC), Void (runit), Devuan and other SysV systems (on all three, only installing, starting and recording have been tried, in containers), Proxmox LXC containers, the desktop app on GNOME, XFCE and Cinnamon, ARM boards (Raspberry Pi), user mode and Flatpak (no Flatpak built yet).
- **Windows:** Windows 10, Server 2016, 2019 and 2025, Server Core, ARM64; Huntress and Defender for Endpoint alongside it (the MSP pilot's lab, not ours).
- **macOS:** the programs aren't supported yet ([below](#macos)).

## What CI and the sandbox check

- **On every push (CI):** the Go tests on Linux and Windows (config, rules, dropouts and verdicts, cleanup, the PDF, alert channels (webhooks, digests and email against a test mail server), other formats refused, profiles, secrets, the Viewer and its exports, fuzz seeds), every edition built (the GTK app against the real libraries, the MSI, the Viewer's exe and AppImages, the AppImage started and serving, the Configurator's WebAssembly checked in Node), govulncheck, staticcheck, gosec and PSScriptAnalyzer. Daily govulncheck and weekly fuzzing run on a schedule.
- **In the development container (Linux, no desktop of its own):** the server installed and uninstalled as a SysV service and as the `droptrace` user, the page served over HTTPS and its login answered (curl only), the dashboard and wizard in a headless browser with simulated data, the Viewer in a headless browser on a Viewer export of that data, the Configurator in a headless browser (opening, pasting, both modes, making the files), ping replies on loopback. The desktop app builds there against the real GTK libraries and runs on a virtual display, where it is screenshotted.

## macOS

The programs build for macOS, and `droptrace run` should work there as root, but installing them as a service, the interface option, and a desktop app aren't done yet. The plan when it's picked up: a launchd service in `platform_darwin.go`, and the same dashboard window through WebKit.
