# Windows: desktop app and CLI

> [!NOTE]
> **Releases aren't code-signed yet**, so Windows may show a SmartScreen warning for a downloaded installer: choose **More info → Run anyway**. Installs pushed by an RMM agent aren't affected ([Code signing](#code-signing-and-smartscreen)).

On Windows, DropTrace is a **service** (`droptrace`) that monitors from boot whether anyone's signed in or not, a **tray icon** that opens the **dashboard** (the same one as the server's web page, in its own window), a **Settings page** (saving asks for UAC) and an **MSI installer** with options for silent installs. No ports are open unless you turn on the [web page](server.md) (`WEB_PORT`).

It runs on Windows 10, Windows 11 and Windows Server 2016 or later, on x64 and ARM64.

> **More detail:** the [Windows page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Windows) has the full Settings tour, every permission, the Windows extras and a longer troubleshooting list.

## Install

**Desktop app (recommended):** run the MSI for your computer from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest): `DropTrace-vX.Y.Z-x64.msi` for most PCs and servers, or `-arm64.msi` for Windows on ARM. When it finishes, the dashboard opens; the service starts at boot and the tray icon at sign-in.

**Or in PowerShell, as administrator**, which picks the right MSI and checks it against the release's signed checksums:

```powershell
irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1 | iex
```

**A particular version** (Windows won't put an older version over a newer one, so uninstall first: [an earlier version](updating.md#an-earlier-version)):

```powershell
& ([scriptblock]::Create((irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1))) -Version 0.4.0
```

**Silently, with your own settings** (any setting from [Configuration](configuration.md), plus the [installer options](#installer-options)):

```powershell
msiexec /i DropTrace-v1.0.0-x64.msi /qn TARGETS="1.1.1.1 Cloudflare, 8.8.8.8 Google" KEEP_DAYS=180
```

**Secrets** (the web page's password, an alert channel's URL, token or password) aren't installer settings, and neither are the alert channels, because anything on `msiexec`'s command line is recorded by EDR tools. Set them afterwards, as an administrator:

```powershell
"ALERT_1_TYPE=ntfy`nALERT_1_URL=https://ntfy.sh/your-topic" | & "$env:ProgramFiles\DropTrace\droptrace.exe" set --stdin
& "$env:ProgramFiles\DropTrace\droptrace.exe" web-password --user paul   # asks for the password; saved only as a hash
```

**CLI only:** download `droptrace-windows-amd64.exe` (or `-arm64.exe`), rename it `droptrace.exe` and run `.\droptrace.exe install` as administrator (no tray icon or window). **Portable:** `DropTrace-vX.Y.Z-x64.zip` runs without installing.

The dashboard window needs the **Microsoft Edge WebView2 Runtime** (in Windows 11 and current Windows 10). On Server 2016 and 2019, `install.ps1` installs it and the tray app offers to. The service doesn't need it.

## The tray icon and dashboard

The icon is a pulse line that changes **shape** as well as colour:

| Icon | Means |
|---|---|
| <img src="icons/up.svg" width="24" alt=""> | Green, a normal pulse: connected |
| <img src="icons/degraded.svg" width="24" alt=""> | Amber, a jagged pulse: degraded (high loss, latency or jitter) |
| <img src="icons/down.svg" width="24" alt=""> | Red, a flat line: the internet is down right now |
| <img src="icons/stopped.svg" width="24" alt=""> | Grey, dots: the service is stopped, the computer was asleep, or there's no data yet |

Hover for details. **Click** it to open the dashboard; **right-click** for Settings, Quick export, Open logs folder, Profiles, Start / Stop / Restart (administrator prompt), Check for updates, About and Exit (closes only the tray app). Events at `NOTIFY_SEVERITY` or worse show as Windows notifications ([Alerts](dashboard.md#alerts)). What's on the dashboard: [Dashboard, exports and alerts](dashboard.md).

## Settings

The Settings tab edits the config files one section at a time (Targets, Router & route, Checks, Timing & thresholds, Alerts, Event rules, Your service, Web page, Storage, Advanced, Updates). Changes are checked as you type, and every setting has **Reset to default**. **Anyone can look and try changes; saving needs an administrator** (UAC), and only the lines you changed are written: comments and order are kept. The **Web page** section turns on the dashboard for other computers (with Settings too, unless **Settings from the page** is off), with a login that's saved only as a hash; it can't be turned on without a login unless you choose that on purpose ([Hardening](hardening.md)). A section-by-section tour: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Windows#settings).

## Installer options

The MSI takes these on the `msiexec` command line (`NAME=value`, uppercase):

| Option | Default | What it does |
|---|---|---|
| Any setting in `droptrace.conf`, `events.conf` or `report.conf` (not the alert channels or the web password) | | Written to the config. **New installs only**: an existing config is never overwritten. |
| `CONFIG_FILE` | | A prepared config file to copy in, e.g. `\\server\share\droptrace.conf` (new installs only). |
| `TRAY` | `1` | `0` doesn't start the tray icon at sign-in (handy on servers). |
| `SERVICE_ACCOUNT` | `Service` | `Service` is the virtual account `NT SERVICE\droptrace`; `LocalService` or `LocalSystem` if something needs them. |
| `START_SERVICE` | `1` | `0` installs without starting the service. |
| `WEB_PORT` | `0` | `443` (or another port) turns on the [web page](server.md) over HTTPS. `WEB_SETTINGS=off` makes it read-only. `WEB_FIREWALL=on` also adds a Windows Firewall rule for private and domain networks. The page stays off until a password is set with `droptrace web-password`. |
| `UPDATE_AUTO` | `off` | `security` or `all` turns on [automatic updates](automatic-updates.md), with `UPDATE_WHEN`, `UPDATE_SECURITY_NOW` and `UPDATE_DELAY`. New installs only, like any other setting: `droptrace set` changes it later. |
| `INSTALLED_BY` | `msi` | For package managers: the name of what installed DropTrace and updates it. Automatic updates then stay off. |
| `DYNAMIC_SETUP` | `on` | `0` or `off` skips measuring the connection on first start ([Baseline](configuration.md#baseline)). |
| `PURGE` | | On uninstall, `PURGE=1` also deletes the config and logs and your Welcome Wizard marker. |

If the installer's settings have problems the install stops and rolls back; `msiexec /i ... /l*v install.log` says why.

```powershell
msiexec /i DropTrace-v1.0.0-x64.msi /qn TRAY=0 KEEP_DAYS=180                       # headless server
msiexec /i DropTrace-v1.0.0-x64.msi /qn CONFIG_FILE="\\fileserver\it\droptrace.conf"  # config from a share
msiexec /x DropTrace-v1.0.0-x64.msi /qn PURGE=1                                    # uninstall and delete everything
```

## Windows extras

It also records Wi-Fi and adapter drops (a dropout during one gets the **Local network** verdict, and the Wi-Fi signal is charted), the adapter's traffic, link speed, errors and addresses (shown beside each dropout), ignores time asleep, and writes start, stop, settings changes and web sign-ins to the Windows **Application** event log (source `droptrace`).

## Supported systems

| | |
|---|---|
| **Windows** | Windows 10 (1709 or later, 22H2 recommended), Windows 11, Windows Server 2016, 2019, 2022 and 2025 |
| **CPUs** | x64 and ARM64 |
| **Tested on** | Windows 11 Pro and Windows Server 2022, x64, only ([Testing status](testing.md)) |
| **Server Core** | The service and commands work; no tray icon or window. |

Windows 7, 8 and Server 2012 aren't supported: Go no longer supports them.

## Security and permissions

- **Nothing listens** unless you turn on the web page (`WEB_PORT`; [server security](server.md#security)).
- **The service runs as its own virtual account**, `NT SERVICE\droptrace`: low-privilege, not SYSTEM, shared with no other service.
- **Folder permissions** on `C:\ProgramData\DropTrace`: SYSTEM and Administrators change everything; the service reads the config and writes the logs; users read but change nothing (`LOGS_READABLE_BY=admins` stops even that). `secrets.conf` is readable only by administrators, SYSTEM and the service.
- **Only administrators can change settings**, through UAC to a short-lived helper. The tray app never has administrator rights.
- **Outgoing connections:** the public IP check (`PUBLIC_IP_CHECK="off"` stops it), your alert channels if set, a speed test only when someone runs one or on a schedule you turn on, and GitHub only if update checks are on (the tray app's and the service's: [update checks](updating.md#update-checks)) or automatic updates are.
- **Automatic updates** (off unless you turn them on) are a scheduled task run as SYSTEM, `DropTrace automatic updates`, not the service, which can't install anything ([how](automatic-updates.md)).

How permissions are applied, the pending/requests folders and system tools loaded by full path: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Windows#security-and-permissions).

## Code signing and SmartScreen

Releases aren't code-signed yet. For a browser download, choose **More info → Run anyway**, and check it against `SHA256SUMS` if you like. RMM installs aren't affected. Some antivirus and EDR tools may look twice at a new, unsigned service that sends pings. The plan for free signing: [SIGNING.md](SIGNING.md).

## Troubleshooting

- **The service won't start:** run `droptrace check`; the reason is also in **Event Viewer → Windows Logs → Application**, source `droptrace`.
- **The tray icon is grey:** hover for why (service stopped, just woke up, or no data yet).
- **"Needs WebView2":** let it install the runtime, or get the Evergreen Bootstrapper from [Microsoft](https://developer.microsoft.com/microsoft-edge/webview2/).
- **Saving says "cancelled":** the UAC prompt was closed or answered No.

More (no Wi-Fi signal, antivirus quarantine): [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Windows#troubleshooting) and the [server troubleshooting](server.md#troubleshooting).
