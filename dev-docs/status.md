# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.4.0-beta (latest, 2026-12-09; #31's rebuild and the new log format, with Docker and the Configurator). v0.3.0-alpha is the last release that reads log format 2. v0.2.0-alpha is the last release with the scripts and RMM script. v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** #30 (root and administrator saves never write through a link in a log folder); #38 (the web page's firewall is opened only when asked: `WEB_FIREWALL` off by default, `install --firewall`; with only nftables or iptables, the commands are printed); install.ps1 prints the msiexec command and the WebView2 steps (#34, #35); #36 (the desktop app's speed test runs in the service, asked through a requests folder: no UAC or pkexec prompt); #40 (Linux log folders setgid, so files the service makes later stay readable by `droptrace-logs`); #41 (a warning when the zone is UTC only because nothing chose one); #32 (the desktop app's Import…); #39 (LibreSpeed as a second speed test provider, `SPEEDTEST_SERVER`); #42 ("Where the pings stopped", softer verdict wording, flags for possible packet loss); #43 (conclusions name the other possible causes); #44 (What was measured: facts only, in the PDF, text report and Details tab); #47 (the footer says HTTPS or plain HTTP); #45 (expanded events stay open across the live refreshes); #46 (the Probes table and PDF appendix show pings sent, received and lost).
- **Focus:** step 9 of #31, Paul's test pass of the released v0.4.0-beta: the code rebuilt as engine, analyser and front ends, with a new log format (dev-docs/design/architecture.md). Before v1.0 formats change freely (releases.md). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.3.0-alpha passed on the five machines (#14): installers, the MSI and tray updates from v0.2.0-alpha, Docker `latest`, the RHEL firewalld ports.

## Next

1. #31, v0.4.0-beta: the steps in the issue, in order. Steps 1 (the package split), 2 (the raw log, format 3, with the events and system logs), 3 (the analyser, live in the backend and a day at a time over files, with its cache), 4 (the front ends on the analyser; the Viewer's Overview as the logs end), 5 (the editions: one binary, the installed monitor named `server`; docs by edition), 6 (Docker profiles: `/config/profiles/<name>`, `/data/<name>`, `DT_PROFILE`; `DT_CONFIG` gone), 7 (swapping: `check` notes unused settings; `droptrace import`; reports name each computer from the logs) and 8 (the pre-1.0 cleanup: no upgrade code; config, state, export and layout files in another format are refused) are done; next is step 9, Paul's test pass of the released v0.4.0-beta on the test machines; fixes ship as v0.4.0-beta.1, .2 and so on (each sorts above the last, so update checks offer it).
2. The test pass (dev-docs/testing-machines.md: VMs, containers and the laptop) covers "Untested on the test machines" below: start with updating each v0.3.0-alpha install.
3. Then: #17 code signing, #20 the scripts' rewrite (writing the new raw log), v1.0.0.

All open work: `gh issue list`.

## Open questions for Paul

- None.

## Untested on the test machines (try first)

- Windows 11 Pro: Check for updates now (tray menu, and Check now in Settings → Updates; with UPDATE_CHECK off and on).
- Arch laptop: the same on the Linux desktop app.
- Debian container: `web-password --user` after `set WEB_USER=` alone (#9).
- Server 2022: the silent MSI upgrade (broke during the v0.2.0-alpha update; not pursued before 1.0); the Viewer falling back to the browser without WebView2.
- Windows 11 Pro: Install update from v0.3.0-alpha to the release after it (the first update through the new elevated signature check, #16).
- The install's login prompt (#28) at a real terminal, and its silence without one (only the prompt logic is tested, with a pipe).
- The wrong-network check (#15) on real networks: the router's MAC from the ARP table on Linux and Windows; the tray Profiles menu on KDE and Windows (built, never clicked).
- The speed test from the window (#36) on Windows 11 Pro (a standard user too, and `LOGS_READABLE_BY=admins` refusing it) and the Arch laptop: no prompt, progress, Stop, the 5-minute warning, the result in the report; `C:\ProgramData\DropTrace\requests` and `/var/lib/droptrace/requests` made by the install, with the permissions in docs/hardening.md.
- #40 on the Arch laptop: after updating, `/var/log/droptrace` and each profile's folder show `drwxr-s---` and group `droptrace-logs`; `.status.json` and the next day's logs have group `droptrace-logs`, and the desktop app's dashboard stays live past midnight.
- Settings → Web page (#29) saving through pkexec and UAC (only the Settings API and the save are tested); the firewall switch now off by default (#38).
- #30 on Windows: saving a baseline and a speed test from the window still works (the no-follow open is vetted, not run); on Linux, a `LOG_DIR` that's root's own link still works.
- The server edition (#31, step 5): after reinstalling, each init system (systemd on the three Linux machines; OpenRC, runit and SysV untested) and Docker start the monitor with `service`, and the log's first line says `(server)`; the Windows service says the same.
- Docker profiles (#31, step 6): the image built and run (no Docker daemon in the session; only a binary built with the image's flag was tried). Logs in `./data/default/`, the certificate kept in `./data`, a second container with `DT_PROFILE` and its own port, and the start-up warning on Paul's v0.3.0-alpha Docker install, then the move in docs/docker.md.
- Import (#31, step 7): `sudo droptrace import` on Linux (the files owned by the service's user, readable by the `droptrace-logs` group) and as administrator on Windows (the log folder's permissions), then `profile use` and a report naming both computers.
- The pre-1.0 cleanup (#31, step 8): updating a v0.3.0-alpha install on each machine keeps its config (format 1, unchanged) and layout; the dashboard leaves out the older days (log format 2) and says from when to when, on the Overview and Details tabs, in the PDF and text reports and in `status` (#33).
- #41: `droptrace check`, `status` and the install warn on a UTC machine with `TIMEZONE` empty (the Debian container; Windows set to UTC), and not with it set; a Docker container without `TZ` warns at start; Settings shows "Now: … (the system's)" beside Time zone for logs.
- #32: Import… in the Profiles dialog on Windows 11 Pro (UAC) and the Arch laptop (pkexec; kdialog or zenity): a non-export refused before the prompt, a taken name refused, the summary, then the new profile shown.
- #39: a LibreSpeed server (the LibreSpeed Docker image on the LAN is enough): `SPEEDTEST_SERVER` in Settings, the card's Cloudflare | LibreSpeed choice, a result naming the server in the report, `droptrace speedtest --provider librespeed`, and `check`'s http warning.
- #45 and #46 (no browser in the session: only the API's counts and the PDF's headers were checked): a traceroute or incident opened on the Overview stays open past its 5-second refresh, and on Details past the minute; the Probes table's three ping columns, on a phone too, and in the PDF appendix.
- #42–#44: the Details tab's "Where the pings stopped" card with its note, and the What was measured card (wrapping on a phone); the PDF's new section 5 and renumbered sections (no PDF viewer in the session: only the validity test ran); a real dropout's verdict and its loss flags.
- The analyser (#31): the events log and an alert for a real dropout; the dashboard's first load after a restart on the slowest machine (each day in the period is worked out again, 2 at a time: about 1 s a day of 1-second pings on a desktop CPU, under 100 MB); the cache folder on Windows (`%LOCALAPPDATA%\droptrace\analysis`); the Overview's live path, checks and sparklines on a running monitor (now read from the raw log, up to a second behind), and the Viewer's Overview "as at" the end of a real export.
