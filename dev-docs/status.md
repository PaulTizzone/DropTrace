# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.3.0-alpha (latest, immutable; the first with signed SHA256SUMS). v0.2.0-alpha is the last release with the scripts and RMM script. v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released (v0.4.0-alpha is skipped; these ship in v0.4.0-beta):** Linux `uninstall --purge` leaves nothing behind (#27); the install asks for the web login at a terminal (#28); the wrong-network warning and the tray's Profiles menu (#15); the desktop Settings' Web page section with its login (#29).
- **Focus:** v0.4.0-beta (#31): the code rebuilt as engine, analyser and front ends, with a new log format (dev-docs/design/architecture.md). Before v1.0 formats change freely (releases.md). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.3.0-alpha passed on the five machines (#14): installers, the MSI and tray updates from v0.2.0-alpha, Docker `latest`, the RHEL firewalld ports. The Full speed test retest (#10) is on hold until Paul says his connection is stable: don't check it or bring it up.

## Next

1. #31, v0.4.0-beta: the steps in the issue, in order. Steps 1 (the package split), 2 (the raw log, format 3, with the events and system logs), 3 (the analyser, live in the backend and a day at a time over files, with its cache), 4 (the front ends on the analyser; the Viewer's Overview as the logs end), 5 (the editions: one binary, the installed monitor named `server`; docs by edition), 6 (Docker profiles: `/config/profiles/<name>`, `/data/<name>`, `DT_PROFILE`; `DT_CONFIG` gone), 7 (swapping: `check` notes unused settings; `droptrace import`; reports name each computer from the logs) and 8 (the pre-1.0 cleanup: no upgrade code; config, state, export and layout files in another format are refused) are done; next is step 9, Paul's test pass on the test machines. The desktop Import… button is #32, for later. The new build and its cleanup land together.
2. #30 (root writes in the log folder follow planted links): later, before a production release; the handover is in the issue's comment.
3. Before the beta's release: Paul's test pass on the test machines (dev-docs/testing-machines.md: VMs, containers and the laptop), including "Untested on the test machines" below.
4. Then: #17 code signing, #20 the scripts' rewrite (writing the new raw log), v1.0.0. #10 is on hold (label `on hold`): wait for Paul.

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
- Settings → Web page (#29) saving through pkexec and UAC (only the Settings API and the save are tested).
- The server edition (#31, step 5): after reinstalling, each init system (systemd on the three Linux machines; OpenRC, runit and SysV untested) and Docker start the monitor with `service`, and the log's first line says `(server)`; the Windows service says the same.
- Docker profiles (#31, step 6): the image built and run (no Docker daemon in the session; only a binary built with the image's flag was tried). Logs in `./data/default/`, the certificate kept in `./data`, a second container with `DT_PROFILE` and its own port, and the start-up warning on Paul's v0.3.0-alpha Docker install, then the move in docs/docker.md.
- Import (#31, step 7): `sudo droptrace import` on Linux (the files owned by the service's user, readable by the `droptrace-logs` group) and as administrator on Windows (the log folder's permissions), then `profile use` and a report naming both computers.
- The pre-1.0 cleanup (#31, step 8): updating a v0.3.0-alpha install on each machine keeps its config (format 1, unchanged) and layout; the dashboard leaves out the older days (log format 2) and says from when to when, on the Overview and Details tabs, in the PDF and text reports and in `status` (#33).
- The analyser (#31): the events log and an alert for a real dropout; the dashboard's first load after a restart on the slowest machine (each day in the period is worked out again, 2 at a time: about 1 s a day of 1-second pings on a desktop CPU, under 100 MB); the cache folder on Windows (`%LOCALAPPDATA%\droptrace\analysis`); the Overview's live path, checks and sparklines on a running monitor (now read from the raw log, up to a second behind), and the Viewer's Overview "as at" the end of a real export.
