# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.4.0-beta (latest, 2026-12-09; #31's rebuild and the new log format, with Docker and the Configurator). v0.3.0-alpha is the last release that reads log format 2. v0.2.0-alpha is the last release with the scripts and RMM script. v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** #30 (root and administrator saves never write through a link in a log folder); #38 (the web page's firewall is opened only when asked: `WEB_FIREWALL` off by default, `install --firewall`; with only nftables or iptables, the commands are printed); install.ps1 prints the msiexec command and the WebView2 steps (#34, #35); #36 (the desktop app's speed test runs in the service, asked through a requests folder: no UAC or pkexec prompt); #40 (Linux log folders setgid, so files the service makes later stay readable by `droptrace-logs`); #41 (a warning when the zone is UTC only because nothing chose one); #32 (the desktop app's Import…); #39 (LibreSpeed as a second speed test provider, `SPEEDTEST_SERVER`); #42 ("Where the pings stopped", softer verdict wording, flags for possible packet loss); #43 (conclusions name the other possible causes); #44 (What was measured: facts only, in the PDF, text report and Details tab); #47 (the footer says HTTPS or plain HTTP); #45 (expanded events stay open across the live refreshes); #46 (the Probes table and PDF appendix show pings sent, received and lost); built with Go 1.27.5 (four standard-library vulnerabilities fixed); #48 (the system log's SETTINGS CHANGED, UPDATED and UPDATE CHECK); #21 (Linux watches adapters and Wi-Fi with Windows' loop); the Logs tab's grouped kinds (updates, settings changes, sign-ins, speed tests, network, alerts); #50 (`droptrace update`: `--check`, `--yes`, `--reinstall`, every edition; the Linux desktop app installs updates through pkexec; MSI upgrades keep `TRAY` and `SERVICE_ACCOUNT`); #51 (Connection type takes any text, with common types suggested).
- **Focus:** v0.5.0-beta, with what's in main, then testing the list below. #31 is done: the code rebuilt as engine, analyser and front ends, with a new log format (dev-docs/design/architecture.md). Before v1.0 formats change freely (releases.md). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.4.0-beta passed on fresh installs on the five machines (#31): the `(server)` edition, real dropouts and their verdicts, the Overview, Docker profiles, import, and the analyser (a cold week's first load peaked at 78 MB on the Debian container). Updates from v0.3.0-alpha weren't tested: out of scope, as the formats changed throughout. v0.3.0-alpha passed on the five machines (#14).

## Next

1. Release v0.5.0-beta with what's in main (Paul). New features, so a minor number. Later fixes take a patch number rather than `-beta.1`, so the MSI's version (the numbers before the dash) goes up too (v0.5.1-beta, not v0.5.0-beta.1).
2. Test it on the test machines (dev-docs/testing-machines.md): "Untested on the test machines" below, updating each v0.4.0-beta install.
3. Then: #17 code signing, #20 the scripts' rewrite (writing the new raw log), v1.0.0.

All open work: `gh issue list`.

## Open questions for Paul

- None.

## Untested on the test machines (try first)

- Windows 11 Pro: Check for updates now (tray menu, and Check now in Settings → Updates; with UPDATE_CHECK off and on).
- Arch laptop: the same on the Linux desktop app.
- Debian container: `web-password --user` after `set WEB_USER=` alone (#9).
- Server 2022: the silent MSI upgrade (broke during the v0.2.0-alpha update; not pursued before 1.0); the Viewer falling back to the browser without WebView2.
- Windows 11 Pro: Install update from v0.4.0-beta to v0.5.0-beta (the first update through the new elevated signature check, #16).
- The install's login prompt (#28) at a real terminal, and its silence without one (only the prompt logic is tested, with a pipe).
- The wrong-network check (#15) on real networks: the router's MAC from the ARP table on Linux and Windows; the tray Profiles menu on KDE and Windows (built, never clicked).
- The speed test from the window (#36) on Windows 11 Pro (a standard user too, and `LOGS_READABLE_BY=admins` refusing it) and the Arch laptop: no prompt, progress, Stop, the 5-minute warning, the result in the report; `C:\ProgramData\DropTrace\requests` and `/var/lib/droptrace/requests` made by the install, with the permissions in docs/hardening.md.
- #40 on the Arch laptop: after updating, `/var/log/droptrace` and each profile's folder show `drwxr-s---` and group `droptrace-logs`; `.status.json` and the next day's logs have group `droptrace-logs`, and the desktop app's dashboard stays live past midnight.
- Settings → Web page (#29) saving through pkexec and UAC (only the Settings API and the save are tested); the firewall switch now off by default (#38).
- #30 on Windows: saving a baseline and a speed test from the window still works (the no-follow open is vetted, not run); on Linux, a `LOG_DIR` that's root's own link still works.
- OpenRC, runit and SysV starting the monitor with `service` (no test machine has them).
- #33: the dashboard, reports and `status` saying from when to when they left out days in log format 2 (needs a v0.3.0-alpha log copied into a profile's folder).
- #41: `droptrace check`, `status` and the install warn on a UTC machine with `TIMEZONE` empty (the Debian container; Windows set to UTC), and not with it set; a Docker container without `TZ` warns at start; Settings shows "Now: … (the system's)" beside Time zone for logs.
- #32: Import… in the Profiles dialog on Windows 11 Pro (UAC) and the Arch laptop (pkexec; kdialog or zenity): a non-export refused before the prompt, a taken name refused, the summary, then the new profile shown.
- #39: a LibreSpeed server (the LibreSpeed Docker image on the LAN is enough): `SPEEDTEST_SERVER` in Settings, the card's Cloudflare | LibreSpeed choice, a result naming the server in the report, `droptrace speedtest --provider librespeed`, and `check`'s http warning.
- #45 and #46 (no browser in the session: only the API's counts and the PDF's headers were checked): a traceroute or incident opened on the Overview stays open past its 5-second refresh, and on Details past the minute; the Probes table's three ping columns, on a phone too, and in the PDF appendix.
- #48 on Windows 11 Pro and the Arch laptop: a save from the desktop app's Settings page, then `set`, then a hand edit of droptrace.conf (restart the service) each give a `SETTINGS CHANGED` line saying how and by whom, a secret only "set/changed/cleared"; on the Debian container the same with `sudo droptrace set`; in Docker a changed `DT_` variable says "not saved through DropTrace". `UPDATE CHECK` lines from the tray's Check for updates and the daily check (Windows service and Linux service: through the requests folder). `UPDATED` from the update after v0.5.0-beta (the first start on v0.5.0-beta has no record to compare with, so that update itself isn't logged).
- #21 on the Arch laptop: turning Wi-Fi off and on logs `WIFI … disconnected` / `connected` and a Local network verdict for a dropout during it; the signal is logged and charted; the dashboard and the `NETWORK` lines show the Wi-Fi name; unplugging a cable on the Debian container's host (or a USB Ethernet adapter) logs `ADAPTER … down`. Settings → Interface lists wlp… as Wi-Fi.
- The Logs tab (no browser in the session: the filters were checked through the API): the grouped dropdown, each new kind, the colours; the Viewer has no "DropTrace itself" group.
- #50, from v0.5.0-beta (`--reinstall` tests it before there's a newer release): `sudo droptrace update` on the Debian container (systemd; the service restarts, settings and logs kept, `UPDATED` in the system log) and an LXC on another init if one exists; `--check` as a standard user (an `UPDATE CHECK` line); no terminal without `--yes` refuses; Docker (`docker exec droptrace droptrace update`) prints the instructions. The Arch laptop: Install update from the tray, Check for updates now and Settings (the pkexec prompt, a cancelled prompt changes nothing, the app reopens on the new version; with no network the message names why). Windows 11 Pro: `droptrace update` in an administrator PowerShell on the MSI install (TRAY kept; the log in `ProgramData\DropTrace\updates`), then on Server 2022 with `TRAY=0` and `SERVICE_ACCOUNT=LocalService` (both kept), and on a `droptrace.exe install` (no MSI) with and without the tray app. The GTK build wasn't compiled in the session (no GTK there): CI's GTK job is its first build.
- #51 (no browser in the session): Connection type in the wizard, Settings → Your service and the Configurator shows the pop-out of common types on Windows 11 Pro (WebView2) and the Arch laptop (WebKitGTK; if it shows no pop-out, it's still a plain text box); typed text of your own saves and appears on the ISP report.
- #42–#44: the Details tab's "Where the pings stopped" card with its note, and the What was measured card (wrapping on a phone); the PDF's new section 5 and renumbered sections (no PDF viewer in the session: only the validity test ran); a real dropout's verdict and its loss flags.
