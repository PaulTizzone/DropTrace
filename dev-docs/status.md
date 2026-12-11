# Status

Where things are now. Edit the lines that change; don't append history (that's git and the issues).

## Where we are

- **Released:** v0.5.0-beta (latest, 2026-12-11; everything below up to #51). v0.3.0-alpha is the last release that reads log format 2. v0.2.0-alpha is the last release with the scripts and RMM script. v0.1.0-alpha is marked pre-release by mistake (install it by file name).
- **In main, not released:** #55 (the system log records every update: UPDATE STARTED, UPDATE CANCELLED, UPDATE FAILED with why, and REINSTALLED; UPDATE CHECK says whether the app or the command line checked); `droptrace update` no longer suggests `--reinstall` in Docker; #53 (Custom ranges with times on Details, Logs and Export, in the logs' time zone); #56 (the PDF's contents on page 1, bookmarks and links; the tagged PDF is #59); #54 (Ookla's Speedtest CLI as a third speed test provider, when the person installs it).
- **Focus:** testing v0.5.0-beta (the list below), and v0.5.1-beta with #55 to test the update lines. Before v1.0 formats change freely (releases.md). The scripts and RMM scripts are on hold for a rewrite (#20).
- **Testing:** v0.5.0-beta updated from v0.4.0-beta on the five machines (Install update on Windows 11 Pro, the silent MSI on Server 2022, install.sh on the Debian container and RHEL, `docker compose pull` in Docker); `droptrace update --reinstall` worked on the Debian container, RHEL, Windows 11 Pro and Server 2022, and in Docker it prints how to update the container. v0.4.0-beta passed on fresh installs on the five machines (#31).

## Next

1. Test v0.5.0-beta on the test machines (dev-docs/testing-machines.md): "Untested on the test machines" below.
2. Release v0.5.1-beta with #55 (Paul; a patch number, so the MSI's version goes up), then update to it on each machine and check the system log: `UPDATE STARTED` then `UPDATED`. These come from the v0.5.1-beta service, but the update itself is run by v0.5.0-beta, which doesn't send `UPDATE STARTED`, so the full set shows only with `--reinstall` on v0.5.1-beta (`UPDATE STARTED reinstalling…`, then `REINSTALLED`) and from the update after.
3. Then: #17 code signing, v1.0.0. Last: #20 the scripts' rewrite (writing the new raw log); the RMM scripts become lite network stability monitors, their features decided with Paul then.

All open work: `gh issue list`.

## Open questions for Paul

- None.

## Untested on the test machines (try first)

- Windows 11 Pro: Check for updates now (tray menu, and Check now in Settings → Updates; with UPDATE_CHECK off and on).
- Arch laptop: the same on the Linux desktop app.
- Debian container: `web-password --user` after `set WEB_USER=` alone (#9).
- Server 2022: the Viewer falling back to the browser without WebView2.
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
- #48 on Windows 11 Pro and the Arch laptop: a save from the desktop app's Settings page, then `set`, then a hand edit of droptrace.conf (restart the service) each give a `SETTINGS CHANGED` line saying how and by whom, a secret only "set/changed/cleared"; on the Debian container the same with `sudo droptrace set`; in Docker a changed `DT_` variable says "not saved through DropTrace". `UPDATE CHECK` lines from the tray's Check for updates and the daily check (Windows service and Linux service: through the requests folder). `UPDATED` from the update to v0.5.1-beta (the first start on v0.5.0-beta had no record to compare with, so that update itself wasn't logged).
- #21 on the Arch laptop: turning Wi-Fi off and on logs `WIFI … disconnected` / `connected` and a Local network verdict for a dropout during it; the signal is logged and charted; the dashboard and the `NETWORK` lines show the Wi-Fi name; unplugging a cable on the Debian container's host (or a USB Ethernet adapter) logs `ADAPTER … down`. Settings → Interface lists wlp… as Wi-Fi.
- The Logs tab (no browser in the session: the filters were checked through the API): the grouped dropdown, each new kind, the colours; the Viewer has no "DropTrace itself" group.
- #50 (`--reinstall` passed on the Debian container, RHEL, Windows 11 Pro and Server 2022; Docker prints the instructions): `--check` as a standard user (an `UPDATE CHECK` line); no terminal without `--yes` refuses; an LXC on another init if one exists. The Arch laptop: Install update from the tray, Check for updates now and Settings (the pkexec prompt, a cancelled prompt changes nothing, the app reopens on the new version; with no network the message names why). Windows 11 Pro: `TRAY` kept after `droptrace update`, its log in `ProgramData\DropTrace\updates`; Server 2022: `TRAY=0` and `SERVICE_ACCOUNT=LocalService` kept; a `droptrace.exe install` (no MSI) with and without the tray app. The GTK build wasn't compiled in the session (no GTK there): CI's GTK job is its first build.
- #55 (no GTK or Windows in the session: the lines and requests are tested, not the apps' calls): on v0.5.1-beta, `UPDATE STARTED`/`REINSTALLED` from `droptrace update --reinstall` (Debian container, Windows 11 Pro); cancelling UAC (Windows 11 Pro) and pkexec (Arch laptop) at Install update gives `UPDATE CANCELLED`; with the network off after the check, `UPDATE FAILED … the download failed`; `UPDATE CHECK (asked, from the command line)`.
- #51 (no browser in the session): Connection type in the wizard, Settings → Your service and the Configurator shows the pop-out of common types on Windows 11 Pro (WebView2) and the Arch laptop (WebKitGTK; if it shows no pop-out, it's still a plain text box); typed text of your own saves and appears on the ISP report.
- #53 (checked in Chromium and WebKitGTK 2.54 in the session): Details, Logs and Export → Custom with times in the desktop app on Windows 11 Pro (WebView2) and the Arch laptop; the web page from a computer in another time zone (the pickers and the period above the tiles in the monitor's zone); a Viewer export from another zone; `droptrace export pdf --from "YYYY-MM-DD HH:MM"` with `TIMEZONE` set.
- #54 (the CLI was run only on the development machine, from a scratch folder; the admin-only check passed for cmd.exe and refused a user's file on the Windows development VM): install Ookla's CLI on Windows 11 Pro (winget `--scope machine`: check `C:\Program Files\WinGet\Links\speedtest.exe` is where it lands, and the download into `C:\Program Files\Ookla\Speedtest CLI\`), the Debian container (apt) and the Arch laptop (AUR); `droptrace check` finds it with its version; `droptrace speedtest --provider ookla` after running `speedtest` once; the card's Ookla test through the service, first with `SPEEDTEST_OOKLA_ACCEPT` off (the message naming the terms and the setting), then on (on Windows: where `NT SERVICE\droptrace` keeps the CLI's files, and that nothing fails there); Stop; the result page link on the card, in Details and the PDF; without the CLI, the install steps in `check`, the card (with Ookla the default) and Settings.
- #56 (only Ghostscript in the session: the contents, page numbers and links checked by tests, the pages rendered): the bookmarks in the sidebar and the contents' links in Edge, Chrome, Firefox, Acrobat Reader, Okular or Evince and a phone's viewer; the Incidents and Dropouts boxes jumping to sections 6 and 5; `report.pdf#incidents` opening at section 6.
- #42–#44: the Details tab's "Where the pings stopped" card with its note, and the What was measured card (wrapping on a phone); the PDF's new section 5 and renumbered sections (no PDF viewer in the session: only the validity test ran); a real dropout's verdict and its loss flags.
