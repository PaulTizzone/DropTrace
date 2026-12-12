> [!NOTE]
> **Releases aren't code-signed yet**, so Windows may show a SmartScreen warning for a downloaded installer: choose **More info → Run anyway**. Installs pushed by an RMM agent aren't affected. See [Code signing](#code-signing-and-smartscreen).

On Windows, DropTrace is:

- **A Windows service** (`droptrace`) that does the monitoring, all the time, from boot, whether anyone's signed in or not.
- **A tray icon** that shows how the connection is doing and opens the **dashboard**: graphs, every dropout with a verdict on **where** it happened, the logs, and exports to PDF, ZIP or text. It's the same dashboard as the server edition's web page, in its own window.
- **A Settings page** that changes everything in the same plain config file every edition and the scripts use. Saving asks for an administrator (UAC).
- **No web server, no open ports** unless you turn on the read-only [web page](Server) (`WEB_PORT`). The window reads the logs on this computer directly.
- **An MSI installer** that installs and removes cleanly through Windows, with options for silent installs, and **one copy-and-paste script** for NinjaOne and other RMM tools.

It runs on Windows 10, Windows 11 and Windows Server 2016 or later, on x64 and ARM64.

## Install

**Desktop app (recommended):** run the MSI for your computer from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest):

- `DropTrace-vX.Y.Z-x64.msi` for most PCs and servers
- `DropTrace-vX.Y.Z-arm64.msi` for Windows on ARM (Surface Pro X, Snapdragon laptops)

When it finishes, the dashboard opens. The service is running and starts by itself at boot, and the tray icon starts when anyone signs in.

**Or in PowerShell, as administrator**, which picks the right MSI and checks it against the release's signed checksums:

```powershell
irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1 | iex
```

It prints each step as it goes: the release's signature and checksum, where the WebView2 installer came from (with its version, signature, switches and result), and the exact `msiexec` command it runs. Secrets are named but their values are never shown.

**A particular version** instead of the latest (only the X.Y.Z counts, so `0.4.0` finds v0.4.0-beta; Windows won't put an older version over a newer one, so uninstall first: [an earlier version](Updating-and-Uninstalling#an-earlier-version)):

```powershell
& ([scriptblock]::Create((irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1))) -Version 0.4.0
```

**Silently, with your own settings** (any setting from [Configuration](Configuration), plus the [installer options](#installer-options)):

```powershell
msiexec /i DropTrace-v1.0.0-x64.msi /qn TARGETS="1.1.1.1 Cloudflare, 8.8.8.8 Google" KEEP_DAYS=180
```

The secrets (`WEBHOOK_URL`, the web page's password) aren't installer settings: anything on `msiexec`'s command line is recorded by EDR tools and process auditing. Set them after installing, as an administrator, so they never appear on a command line:

```powershell
"WEBHOOK_URL=https://ntfy.sh/your-topic" | & "$env:ProgramFiles\DropTrace\droptrace.exe" set --stdin
& "$env:ProgramFiles\DropTrace\droptrace.exe" web-password --user paul   # asks for the password; saved only as a hash
```

Once the login is set, `droptrace web-password` alone changes the password.

(`install.ps1 -Settings` and the [RMM script](#rmm-script-ninjaone-and-others) do this for you.)

**CLI only:** download `droptrace-windows-amd64.exe` (or `-arm64.exe`), rename it `droptrace.exe`, and in an administrator PowerShell run `.\droptrace.exe install`. That installs the service with no tray icon or window; everything else is the [`droptrace` command](https://github.com/PaulTizzone/droptrace/blob/main/docs/commands.md). The MSI is still the tidier way on most machines (use `TRAY=0` for no tray icon).

**Portable:** `DropTrace-vX.Y.Z-x64.zip` has both programs and the WebView2 loader, to run without installing.

The dashboard window uses the **Microsoft Edge WebView2 Runtime**, which comes with Windows 11 and up-to-date Windows 10. On Windows Server 2016 and 2019 it usually isn't there: `install.ps1` and the RMM script install it, and the tray app offers to if it's missing. The service doesn't need it.

## The tray icon and dashboard

The icon by the clock is a pulse line that changes **shape** as well as colour:

| Icon | Means |
|---|---|
| <img src="https://raw.githubusercontent.com/PaulTizzone/droptrace/main/docs/icons/up.svg" width="24" alt=""> | Green, a normal pulse: connected |
| <img src="https://raw.githubusercontent.com/PaulTizzone/droptrace/main/docs/icons/degraded.svg" width="24" alt=""> | Amber, a jagged pulse: degraded (high loss, latency or jitter) |
| <img src="https://raw.githubusercontent.com/PaulTizzone/droptrace/main/docs/icons/down.svg" width="24" alt=""> | Red, a flat line: the internet is down right now |
| <img src="https://raw.githubusercontent.com/PaulTizzone/droptrace/main/docs/icons/stopped.svg" width="24" alt=""> | Grey, dots: the service is stopped, the computer was asleep, or there's no data yet |

Hover for the details (latency, Wi-Fi signal, how long it's been down). Events at `NOTIFY_SEVERITY` or worse (medium unless changed) show as Windows notifications: see [Alerts](Dashboard-and-Exports#alerts).

**Click** the icon to open the dashboard. **Right-click** for: **Open dashboard**, **Settings**, **Quick export** (a PDF of the last 24 hours, or an evidence ZIP of the last 7 days), **Open logs folder**, **Profiles** (pick the one to monitor, with an administrator prompt; see [profiles](Configuration#profiles)), the **service** state with **Start / Stop / Restart** (these ask for an administrator), **Check for updates now**, or **Install update** once there's one ([updating](Updating-and-Uninstalling)), **About** and **Exit** (closes only the tray app; the service keeps monitoring).

What's on the dashboard: [Dashboard, exports and alerts](Dashboard-and-Exports). Light and dark follow Windows. Only one tray app runs per person: starting it again just brings up the dashboard.

## Settings

The Settings tab changes the config files one section at a time: **Targets**, **Router & route**, **Checks**, **Timing & thresholds**, **Alerts**, **Event rules**, **Your service** (the [details on the report](Configuration#service-details)), **Web page**, **Storage**, **Advanced** and **Updates**. The **Welcome wizard** link at the top reopens the [first-run wizard](Dashboard-and-Exports#welcome-wizard). **Event rules** lists every rule by severity, each in a sentence ("Medium when any internet target loses 4 pings in a row") with an on/off switch; **Edit** and **+ Add rule** open a dialog of dropdowns that writes the rule's line in `events.conf`, checked as you go. Only your own rules can be removed, and the dropout rule always stays on. Lists have **+ Add** and **×** buttons, on/off settings have switches, and most rows have a **Test** button: ping a target or your router, look a name up through a DNS server, open a TCP connection, ask a public IP service, or send a test alert. Every setting has **Reset to default**.

**Web page** turns on the same read-only dashboard in a browser, for other computers on your network ([web page](Server)): a switch, a **user name** and a **password** (typed twice; it shows only whether one is set, and it's saved only as a hash in `secrets.conf`, going to the administrator prompt the way the webhook does, never on a command line). It can't be turned on without a login unless **More → Login → None** is chosen on purpose. After saving, it shows the page's address with **Open**. **More** holds the port, HTTPS, the redirect port, opening the firewall, the address to listen on, the lockout and your own certificate. **More → Open the firewall** (off unless turned on) opens its ports in Windows Firewall (private and domain networks; a network Windows marks Public stays closed) or firewalld/ufw on Linux. Turning the page on lets anyone with the login see your public IP, router and route and download the reports: see [Hardening](Hardened-and-Managed-Installs). Not in the Flatpak, which has no service.

Changes are checked as you type, with the same rules the service uses, and every problem is shown next to the setting it's about. A bar at the bottom counts unsaved changes, with **Discard** and **Save**.

**Anyone can look and try changes; saving needs an administrator.** Save shows Windows' UAC prompt. A short-lived helper then writes the config and restarts the service. The tray app itself never has administrator rights.

**Saving only changes the lines for the settings you changed.** Comments, the order of settings, settings the page doesn't show and the line endings are all kept, so a config shared with a server or edited by a script stays the way it was. **View config file** opens it in Notepad. Nothing is kept in the registry.

## Installer options

The MSI takes these on the `msiexec` command line (as `NAME=value`, uppercase):

| Option | Default | What it does |
|---|---|---|
| Any setting in `droptrace.conf`, `events.conf` or `report.conf` (except event rules: use `CONFIG_FILE` for those), e.g. `TARGETS`, `KEEP_DAYS`, `LOG_DIR` | | Written to the config. Not `WEBHOOK_URL` or the web password: those are ignored here (see above). **New installs only**: an existing config is never overwritten (use the Settings page, `droptrace set`, or the RMM script's `SetConfig` to change it). |
| `CONFIG_FILE` | | A prepared config file to copy in, e.g. `\\server\share\droptrace.conf`. New installs only; settings on the command line are applied on top. |
| `TRAY` | `1` | `0` doesn't start the tray icon at sign-in (handy on servers). The Start menu shortcut is still there. |
| `SERVICE_ACCOUNT` | `Service` | `Service` runs the service as its own virtual account, `NT SERVICE\droptrace`: as unprivileged as LocalService, but no other service shares it. `LocalService` or `LocalSystem` (SYSTEM) instead, if something needs them. |
| `START_SERVICE` | `1` | `0` installs without starting the service. |
| `WEB_PORT` | `0` | `443` (or another port) turns on the read-only [web page](Server), over HTTPS with a self-signed certificate made at install (or `WEB_TLS=off` and `80` for plain HTTP), With `WEB_FIREWALL=on` it also adds a firewall rule for its ports (and the redirect on 80) on private and domain networks, which follows later changes and goes on uninstall; by default there's none. `WEB_USER` can go here; the page stays off until the password is set after installing with `droptrace web-password` (see above). The lockout settings and `WEB_TRUSTED_PROXY` work as well. |
| `DYNAMIC_SETUP` | `on` | `0` or `off` skips measuring the connection on first start (see [Baseline](Configuration#baseline)). |
| `PURGE` | | On uninstall, `PURGE=1` also deletes the config and logs, and the Welcome Wizard marker of the person uninstalling (none when run as SYSTEM). |

If the settings given to the installer have problems, the install stops and rolls back; the MSI log says why (`msiexec /i ... /l*v install.log`).

```powershell
# A headless server: no tray icon, keep 6 months of logs
msiexec /i DropTrace-v1.0.0-x64.msi /qn TRAY=0 KEEP_DAYS=180

# Use a standard config from a file share
msiexec /i DropTrace-v1.0.0-x64.msi /qn CONFIG_FILE="\\fileserver\it\droptrace.conf"

# Uninstall and delete everything
msiexec /x DropTrace-v1.0.0-x64.msi /qn PURGE=1
```

## RMM script (NinjaOne and others)

> [!WARNING]
> **The RMM scripts are suspended: don't use them until further notice.** This script and the ones in `scripts/rmm/` are being reviewed and their requirements rewritten; reviews found problems in them that aren't fixed yet (see [Known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-rmm-scripts-are-suspended)). Until then, deploy the MSI with your RMM's own software deployment (`msiexec /i ... /qn TRAY=0 ...`).

`DropTrace-RMM.ps1` ([on hold](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite), and in no release until its rewrite) is one self-contained script for the desktop app: paste the whole file in as a single script in your RMM. Choose what it does with `-Action`, or in NinjaOne with a script variable called **Action** (a drop-down works well). Every parameter can also be a NinjaOne script variable with the same name. It relaunches itself as 64-bit PowerShell when a 32-bit agent starts it.

| Action | What it does |
|---|---|
| `Install` / `Upgrade` | Downloads the MSI of the script's own release for the device, checks it against the SHA-256 written into the script, installs the WebView2 Runtime if the tray app will need it, and installs. `-Settings` apply to a new config only, except `WEBHOOK_URL` and `WEB_PASSWORD`, which are always saved (piped to `droptrace set --stdin`, never on a command line). |
| `Repair` | Reinstalls the installed version. |
| `Uninstall` | Removes it. `-Purge` also deletes the config and logs. |
| `Status` | Service state, the connection right now, today's dropouts. `-NinjaField` writes a one-line summary to a NinjaOne text custom field. |
| `HealthCheck` | Like Status, but exits 1 if anything's wrong: service not running, not recording, settings problems, clock not synced, low disk. Good for a NinjaOne condition. |
| `Start`, `Stop`, `Restart` | Control the service. |
| `DumpLogs` | Saves the last `-Days` days (default 7) as a ZIP (PDF report, tables and logs) to `-OutputPath` (default `C:\ProgramData\DropTrace\exports`). |
| `SetConfig` | Changes settings: `-Settings "KEY=value; KEY=value"`. Only those lines of the config change, and the service restarts. Secrets are piped in, not passed on a command line. |
| `GetConfig` | Shows every setting and where it came from. |
| `TestWebhook` | Sends a test alert. |
| `Version` | The installed version, the version this script installs, and the latest release. |

A value can't contain a double quote (`"`); the script stops with an error rather than changing it. In NinjaOne, keep secrets such as `WEBHOOK_URL` in a secure script variable or custom field rather than typed into the script.

Other parameters: `-NoTray`, `-ServiceAccount LocalSystem`, and `-MsiSource \\server\share\file.msi` (install from your own copy instead of GitHub).

**Each release's copy is pinned to that release.** The release build writes its version and the SHA-256 of its MSIs into the script, so the copy in your RMM installs exactly those files, even if the files on GitHub were later replaced (the `SHA256SUMS` beside them would be replaced too, so it can't catch that). To upgrade, paste in the newer release's copy. `-ReleaseTag v1.0.1` for another version, or the unpinned copy in the repository, only downloads with `-AllowUnpinned`, and is then checked against that release's `SHA256SUMS`.

**Exit codes:** `0` OK, `1` a problem was found (use it as an alert condition), `2` the action failed or DropTrace isn't installed.

```powershell
.\DropTrace-RMM.ps1 -Action Install -NoTray -Settings "WEBHOOK_URL=https://ntfy.sh/acme; KEEP_DAYS=180"
.\DropTrace-RMM.ps1 -Action HealthCheck -NinjaField dropTraceStatus
.\DropTrace-RMM.ps1 -Action DumpLogs -Days 30
.\DropTrace-RMM.ps1 -Action SetConfig -Settings "HOP_COUNT=4; LATENCY_HIGH=200"
```

For machines where you'd rather install nothing but a script, the [scripts edition](Scripts) has its own RMM scripts. Use one or the other on a machine, not both: the scripts refuse to start while the program's service is installed.

## Windows extras

The Windows edition also records things only Windows reports to it:

- **Wi-Fi and adapter drops**: when the adapter carrying the internet goes down, or the Wi-Fi disconnects, it's logged, and a dropout during it gets the **Local network** verdict. The Wi-Fi signal is charted.
- **Sleep**: time asleep isn't counted as up or down, and after waking it waits up to a minute for the network to come back before counting misses.
- **The Windows event log**: start, stop, settings changes and problems go to **Application**, source `droptrace`; so do the web page's sign-ins (event IDs 10 signed in, 11 failed, 12 locked out).

## Supported systems

| | |
|---|---|
| **Windows** | Windows 10 (1709 or later, 22H2 recommended), Windows 11, Windows Server 2016, 2019, 2022 and 2025 |
| **CPUs** | x64 and ARM64 |
| **Tested on** | Windows 11 Pro and Windows Server 2022, x64, only. The rest should work but isn't tested: see [Testing status](https://github.com/PaulTizzone/droptrace/blob/main/docs/testing.md). |
| **Server Core** | The service, commands and RMM script work; there's no tray icon or dashboard window. Use `droptrace collect` or the RMM script's `DumpLogs` for reports. |

Windows 7, 8 and Server 2012 aren't supported: Go no longer supports them.

## Security and permissions

- **Nothing listens on the network** unless you turn on the web page (`WEB_PORT`; HTTPS by default: see [server security](Server#security)); with `WEB_FIREWALL=on` the MSI then adds a firewall rule for private and domain networks only. Its key, `web-key.pem` in `C:\ProgramData\DropTrace`, is readable only by administrators, SYSTEM and the service.
- **The service runs as its own virtual account**, `NT SERVICE\droptrace`: as low-privilege as LocalService, not SYSTEM, and shared with no other service, so no other service can read its secrets or change its logs. Pinging through Windows' own ping API (the one `ping.exe` uses) needs no special rights. `SERVICE_ACCOUNT=LocalSystem` is there if something needs it (for example, if the Wi-Fi signal doesn't show up).
- **Folder permissions** on `C:\ProgramData\DropTrace`: SYSTEM and Administrators can change everything; the service can read the config and write the logs; users can read both but change nothing. With `LOGS_READABLE_BY=admins`, users can't read them at all (the tray app then only says so, so use `TRAY=0`). `secrets.conf` (the webhook URL and the web password's hash) is readable only by administrators, SYSTEM and the service, and is created with those permissions, never readable by users even for a moment. A custom `LOG_DIR` gets the same permissions, so it must be empty or hold only DropTrace's files. Saving in the tray app passes the changes to its UAC prompt through a file in `pending\`, where users can add files but not see anyone else's, so a typed webhook URL or password never appears on a command line. Asking for a speed test drops a request in `requests\`, which works the same way; the service reads it and runs the test, so it needs no UAC.
- **System tools and DLLs by full path**: the few Windows tools it runs (`w32tm`, `netsh`, `icacls`) are run from System32, never looked up on `PATH`, and the Windows libraries that aren't on Windows' own protected list (`wintrust`, `crypt32`, `iphlpapi`, `wlanapi`) are loaded from System32 by full path, never from beside the program.
- **Only administrators can change settings.** Anything that changes the system (saving settings, the service, cleanup, installing an update) goes through UAC to a short-lived helper.
- **Anyone who can sign in can see the connection history** in the dashboard, unless `LOGS_READABLE_BY=admins`. On a server, `TRAY=0` leaves the tray icon off.
- **Outgoing connections**: the public IP check (`PUBLIC_IP_CHECK="off"` stops it), your webhook if set, the speed test (`speed.cloudflare.com`, your `SPEEDTEST_SERVER`, or Ookla's servers through [Ookla's CLI](Dashboard-and-Exports#ookla-speedtest) if you've installed it) only when someone runs one, and GitHub only if update checks are on or you choose **Check for updates now**.

## Code signing and SmartScreen

Releases aren't code-signed yet. Downloaded in a browser, the installer may get a SmartScreen warning: choose **More info → Run anyway**, and check the download against `SHA256SUMS` if you like. RMM installs aren't affected, since SmartScreen only checks browser downloads. Some antivirus and EDR tools may look twice at a new, unsigned service that sends pings. The plan for free signing is in [SIGNING.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/SIGNING.md).

## Troubleshooting

**The service won't start.** Run `droptrace check`. The reason is also in **Event Viewer → Windows Logs → Application**, source `droptrace`.

**The tray icon is grey.** Hover over it for why: the service is stopped (right-click → Start service), the computer just woke up, or it's waiting for the service's first report.

**The dashboard says it needs WebView2.** Let it install the WebView2 Runtime, or get the "Evergreen Bootstrapper" from [Microsoft](https://developer.microsoft.com/microsoft-edge/webview2/).

**Saving settings says "cancelled".** The UAC prompt was closed or answered No.

**No Wi-Fi signal shows.** Some systems don't let a low-privilege service ask the Wi-Fi service for details. Wi-Fi drops are still caught. For the signal too, reinstall with `SERVICE_ACCOUNT=LocalSystem`.

**Antivirus or EDR quarantines it.** Check the file against `SHA256SUMS` and allow it, or build it yourself.

More in the [server troubleshooting](Server#troubleshooting), which applies to every edition.


---
_The short version is in the repository: [docs/windows.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/windows.md)._
