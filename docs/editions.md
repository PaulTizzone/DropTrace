# Editions

DropTrace's programs are one Go program, and each edition builds on the one before it: the **CLI** is the monitor and the analyser, the **server** is the CLI installed as a service (with alerts, and the web page if you want it), the **desktop app** is the server plus a window, tray icon and notifications, and the **Viewer** is the analyser and window without the monitor. So they all measure, work out verdicts, write logs and make reports with exactly the same code. Every edition writes the same [daily log files](log-format.md) and reads the same settings, so you can move from one to another without losing the history, and a Viewer export moves a profile to another computer (`droptrace import`; [Moving to another computer](configuration.md#moving-to-another-computer)).

| Edition | Built from | Packaged as |
|---|---|---|
| [CLI](#cli) | The monitor (engine) and the analyser | One portable file; in every install |
| [Server](#server) | The CLI, installed as a service, with alerts and the web page | A Linux service, a Windows service, [Docker](#docker) |
| [Desktop app](#desktop-app) | The server, plus the window, tray icon and notifications | The Windows MSI, the Linux desktop install; [Flatpak](#flatpak) planned |
| [Viewer](#viewer) | The analyser and the window, without the monitor | An MSI, .deb, .rpm, Arch package or Flatpak, or a portable `.exe` or AppImage; `droptrace viewer` in every edition |

`droptrace version` names the edition that's running, and so does the first line of each day's log: `cli` for a command, `server` for the installed monitor, `gui` for the desktop app (when it runs the monitor itself) and `viewer`. The [feature table in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Editions#features-by-edition) compares them side by side. What one packaging can't do (the Flatpak can't trace the route) is a limitation of that packaging, not another edition.

> **More detail:** the [Editions page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Editions) describes each edition's runtime account, ports, packaging and variants in full.

## Which one?

| You want | Use |
|---|---|
| Evidence for your ISP from a home PC or laptop, with a window to look at | [Desktop app](#desktop-app) |
| A small always-on box (Pi, VM, container) you check from any browser | [Server](#server), installed or in [Docker](#docker) |
| The monitor on a machine with no desktop, driven by commands | [Server](#server), with its web page off |
| To try it, or make a report, with nothing installed | [CLI](#cli) |
| A quick check, or a machine you can't install a program on | [CLI](#cli) (portable, nothing installed) |
| To look at someone else's logs, installed or portable | [Viewer](#viewer) |
| Config files made in advance, e.g. to copy onto a server over SSH | [Configurator](#configurator) |
| Many managed machines (RMM, EDR, application control) | The Windows MSI or the Linux server, as in [Hardened and managed installs](hardening.md) |

Only one DropTrace runs on a machine.

## CLI

The [`droptrace` command](commands.md): one file with no dependencies, part of every install. It does everything the monitor does while `droptrace run` is open in a window, changes settings (`droptrace set`), makes reports and runs every export. It doesn't record when nobody's running it: install it as the [server](#server) for that. Get it from a release (`droptrace-linux-<cpu>`, `droptrace-windows-<cpu>.exe`) or any install's `droptrace`. More: [Commands](commands.md), [Configuration](configuration.md).

## Server

The CLI installed as a service (systemd, OpenRC, runit or SysV on Linux; a Windows service), recording from boot, with [alerts](dashboard.md#alerts) to your phone or email and an optional web page (the [dashboard](dashboard.md), every download and, signed in, Settings) over HTTPS with a login. It runs as its own `droptrace` user on Linux, or `NT SERVICE\droptrace` on Windows, and opens nothing until the web page is turned on (then 443, and 80 only redirecting). Get it with `install.sh --server` on Linux, or the MSI with `TRAY=0` on Windows (`WEB_PORT=443` turns the page on). More: [Server install](server.md), [Windows](windows.md).

### Docker

The server in a container (`ghcr.io/paultizzone/droptrace`, amd64, arm64 and armv7) on a Linux host with host networking, with the web page on. Settings come from `DT_` environment variables or a read-only `/config` folder, and each container monitors one profile. It doesn't run on Docker Desktop (no real host networking). More: [Docker](docker.md), or [as an app on TrueNAS SCALE](truenas.md).

## Desktop app

The server, plus a **tray icon** that shows the connection's state and sends notifications, a **dashboard window** (the same page as the server's), a **welcome wizard** on first launch and a **Settings page** that edits the config for you, asking for an administrator to save.

- **Does:** everything the server does, plus notifications, the Settings page and event rule editor, Re-measure, and speed test and profile buttons. No open ports unless you also turn on the web page.
- **Windows:** the MSI (`DropTrace-vX.Y.Z-x64.msi` or `-arm64.msi`), with options for silent installs (`TRAY=0` installs the server without the tray icon). A portable ZIP runs it without installing. Windows 10, 11 and Server 2016 or later; also watches network adapters and Wi-Fi. [Windows](windows.md).
- **Linux:** `install.sh --gui`, with GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator. Saving asks for an administrator's password through polkit. [Desktop app (Linux)](gui-linux.md).

### Flatpak

Planned after v1.0: the Linux app in **user mode**, running the monitor as you with no service or admin prompts. Try it now with `DT_USER_MODE=1` ([details](gui-linux.md#user-mode-for-the-flatpak)).

## Scripts

> [!NOTE]
> **Planned, not available.** The scripts will be a lighter version of the app, for network stability monitoring only, written from scratch near v1.0. The RMM scripts will be designed last, to work with them ([Scripts](scripts.md)).

## Viewer

The analyser and the dashboard's window without the monitor: a read-only copy of the dashboard for logs that came from somewhere else: a Viewer export from any edition, an evidence ZIP, or a folder or archive of logs. Install it or run it portable; no service runs, and it needs no admin rights.

- **Does:** the dashboard's Overview, Details, Logs and Export tabs for the file it opens, including the PDF report, and checks the export's files against its checksums. Settings, profiles and anything live are left out.
- **Windows:** its MSI (`DropTrace-Viewer-vX.Y.Z-x64-setup.msi`, for you alone or everyone) or the portable `droptrace-viewer-windows-amd64.exe` (or `-arm64`), in its own window (in the browser where WebView2 is missing). **Linux:** a `.deb`, `.rpm` or Arch package, or the portable `DropTrace-Viewer-vX.Y.Z-amd64.AppImage` (or `-arm64`), in your browser, served on this computer only while it's open; or the Flatpak, in its own window. Every edition also has `droptrace viewer`.
- **More:** [DropTrace Viewer](viewer.md).

## Configurator

Not an edition, but part of the set: a web page at <https://paultizzone.github.io/DropTrace/configurator/> with the desktop app's Settings page. It makes or updates `droptrace.conf`, `events.conf`, `report.conf`, or a Docker Compose file, to copy onto a machine. It runs entirely in your browser (the program built as WebAssembly), and never handles passwords or other secrets.

- **More:** [Configurator](configurator.md).
