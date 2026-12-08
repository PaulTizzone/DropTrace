# Editions

DropTrace comes in several editions. The programs (CLI, server, desktop app, Docker and the Viewer) are one Go program built and installed in different ways, so they monitor, decide verdicts, write logs and make reports with exactly the same code; only the front end differs. The scripts are separate and deliberately basic. Every edition writes the same [daily log files](log-format.md), so you can move from one to another without losing the history.

The [feature table in the README](../README.md#features-by-edition) compares them side by side.

## Which one?

| You want | Use |
|---|---|
| Evidence for your ISP from a home PC or laptop, with a window to look at | [Desktop app](#desktop-app) |
| A small always-on box (Pi, VM, container) you check from any browser | [Server](#server) or [Docker](#docker) |
| The monitor on a machine with no desktop, driven by commands | [CLI](#cli) |
| A quick check, a machine you can't install a program on, or macOS | [Scripts](#scripts) |
| To look at someone else's logs, with nothing installed | [Viewer](#viewer) |
| Config files made in advance, e.g. to copy onto a server over SSH | [Configurator](#configurator) |
| Many managed machines (RMM, EDR, application control) | The Windows MSI or the Linux CLI, as in [Hardened and managed installs](hardening.md) |

Only one DropTrace runs on a machine: the scripts refuse to install over a program, and a program installs over the scripts.

## CLI

The monitor as a service (systemd, OpenRC, runit or SysV on Linux; a Windows service), controlled with the [`droptrace` command](commands.md).

- **Does:** everything the monitor does (several targets, your router and the ISP's hops, traceroutes, IPv6, DNS, TCP and public IP checks, baseline, event rules, incidents, verdicts, webhooks, speed test, profiles), and every export from the command line (`droptrace export pdf|zip|csv|txt|log|hits|viewer`).
- **Doesn't:** show a dashboard. The web page is built in but off; turning it on makes it the [server](#server).
- **Runs as:** its own `droptrace` user on Linux, with only the two capabilities it needs; the virtual account `NT SERVICE\droptrace` on Windows. No open ports.
- **Get it:** `install.sh` on Linux; `droptrace-windows-<cpu>.exe` (then `droptrace install`) or the MSI on Windows.
- **More:** [Commands](commands.md), [Configuration](configuration.md).

## Server

The CLI with its read-only web page turned on, over HTTPS (a self-signed certificate, or your own) with a login. It's meant for a small always-on machine on your network: you open its address in any browser for the dashboard and every download.

- **Does:** everything the CLI does, plus the [dashboard](dashboard.md) as a web page and optional [Prometheus metrics](dashboard.md). The page is read-only: settings are changed in the files or with `droptrace set`.
- **Opens:** port 443 (and 80, which only redirects to HTTPS), or 80 with `--http`. Keep it on a trusted network.
- **Get it:** `install.sh --server` on Linux; the MSI with `WEB_PORT=443` on Windows.
- **More:** [Server install](server.md).

## Docker

The server in a container (`ghcr.io/paultizzone/droptrace`, amd64, arm64 and armv7), on a Linux host with host networking.

- **Does:** what the server does. Settings come from `DT_` environment variables or a `/config` folder; there are no profiles.
- **Runs as:** root inside the container, with every capability dropped except the two it needs, no-new-privileges, a read-only filesystem and resource limits ([why](known-limitations.md)).
- **Doesn't run on:** Docker Desktop (Windows or macOS), which has no real host networking.
- **Get it:** the repository's `docker-compose.yml`, or one made by the [Configurator](#configurator).
- **More:** [Docker](docker.md).

## Desktop app

The service, plus a **tray icon** that shows the connection's state and sends notifications, a **dashboard window** (the same page as the server's), a **welcome wizard** on first launch and a **Settings page** that edits the config for you, asking for an administrator to save.

- **Does:** everything the CLI does, plus notifications, the Settings page and event rule editor, Re-measure, and speed test and profile buttons. No open ports unless you also turn on the web page.
- **Windows:** the MSI (`DropTrace-vX.Y.Z-x64.msi` or `-arm64.msi`), with options for silent installs (`TRAY=0` installs the service without the tray icon). A portable ZIP runs it without installing. Windows 10, 11 and Server 2016 or later; also watches network adapters and Wi-Fi. [Windows](windows.md).
- **Linux:** `install.sh --gui`, with GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator. Saving asks for an administrator's password through polkit. [Desktop app (Linux)](gui-linux.md).
- **Flatpak (planned, after v1.0):** the Linux app in **user mode**: the monitor runs inside the app as you, with your own folders and no service or admin prompts, but without traceroutes and hop pings (the sandbox can't see them). It can be tried now with `DT_USER_MODE=1` ([details](gui-linux.md#user-mode-for-the-flatpak)).

## Scripts

> [!WARNING]
> **On hold:** the scripts and the RMM scripts will be completely rewritten once the programs are finished, to match them. Until then they get no new features or fixes and aren't in releases after v0.2.0-alpha ([details](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite)).

Bash for Linux and macOS, PowerShell (Windows PowerShell 5.1) for Windows, with their own small config, `droptrace-scripts.conf`. They use the system's own `ping` and `traceroute`.

- **Does:** pings **one** target, runs traceroutes on a schedule and at every dropout and recovery, writes its logs in the earlier log format until its rewrite (every missed ping, a summary each minute, dropouts at 3 missed pings in a row) and cleans up old ones. `collect --viewer` makes a Viewer export.
- **Doesn't:** several targets, router or hop pings, DNS, TCP or public IP checks, events, verdicts, alerts, a dashboard or reports. The [Viewer](#viewer) shows their logs in the dashboard, and a program installed later carries on their history.
- **Modes:** on demand (`droptrace run`, no admin needed), from sign-in as you (Windows), or as a service from boot (systemd, launchd, or a SYSTEM scheduled task; needs root or an administrator).
- **More:** [Scripts](scripts.md).

### RMM scripts

Ready-made scripts for NinjaOne and other RMM tools that install the MSI or the scripts and report back. **Suspended, and on hold with the scripts**: they still run, but have known problems waiting on the rewrite, and releases after v0.2.0-alpha don't include them. See [Known limitations](known-limitations.md#the-rmm-scripts-are-suspended).

## Viewer

A portable, read-only copy of the dashboard for logs that came from somewhere else: a Viewer export from any edition, an evidence ZIP, or a folder or archive of the scripts' logs. Nothing is installed, no service runs, and it needs no admin rights.

- **Does:** the dashboard's Overview, Details, Logs and Export tabs for the file it opens, including the PDF report, and checks the export's files against its checksums. Settings, profiles and anything live are left out.
- **Windows:** `droptrace-viewer-windows-amd64.exe` (or `-arm64.exe`), in its own window (in the browser where WebView2 is missing). **Linux:** `DropTrace-Viewer-vX.Y.Z-amd64.AppImage` (or `-arm64`), in your browser, served on this computer only while it's open. Every edition also has `droptrace viewer`.
- **More:** [DropTrace Viewer](viewer.md).

## Configurator

Not an edition, but part of the set: a web page at <https://paultizzone.github.io/DropTrace/configurator/> with the desktop app's Settings page. It makes or updates `droptrace.conf`, `events.conf`, `report.conf`, a Docker Compose file, or the scripts' config, to copy onto a machine. It runs entirely in your browser (the program built as WebAssembly), and never handles passwords or other secrets.

- **More:** [Configurator](configurator.md).
