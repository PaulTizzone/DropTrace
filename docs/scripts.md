# Scripts edition (Linux, macOS, Windows)

> [!WARNING]
> **The scripts and the RMM scripts are on hold.** They'll be completely rewritten once the programs (CLI, server and desktop app) are finished, to match them. Until then they get no new features or fixes, and releases after v0.2.0-alpha don't include them: the installers below fetch them from [v0.2.0-alpha](https://github.com/PaulTizzone/droptrace/releases/tag/v0.2.0-alpha). For anything new, use the [programs](editions.md). See [Known limitations](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite). Don't install them on a machine that has a program edition: on Linux they [replace it](known-limitations.md#the-scripts-cant-share-a-machine-with-a-program).

> [!CAUTION]
> The scripts, and especially the RMM scripts, haven't been run on a real system or in an RMM yet. Try them on one or two test machines first.

The scripts edition is DropTrace with nothing to download but a script: **bash** for Linux and macOS, **PowerShell** for Windows (the Windows PowerShell 5.1 every Windows has). It uses the system's own `ping` and `traceroute`.

It's deliberately basic: it pings **one** target, runs a traceroute on a schedule and at each dropout and recovery, and cleans up old logs. It has no events, severities, alerts or verdicts; the programs add those, plus several targets, your router and ISP hops, DNS / TCP / public IP checks, the dashboard and the ISP report. The scripts have their own small config, **`droptrace-scripts.conf`**, whose settings are the programs' settings of the same names, with the same defaults and syntax.

It writes two logs a day, **identical in format to the programs' own** ([Log files](logs.md#the-log-files), [format](log-format.md)), so if you switch to a program later the history carries on, and the program's [evidence ZIP](dashboard.md) includes them:

| File | What's in it |
|---|---|
| `droptrace-YYYY-MM-DD.log` | Everything: a summary each minute (including jitter), every missed ping, `DROPOUT` / `RESTORED` lines (3 missed pings in a row), and every traceroute |
| `droptrace-YYYY-MM-DD.hits.log` | Just the failures: every missed ping, and the traceroutes taken at dropouts and recoveries |

```
[2026-01-15 21:22:41 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-01-15 21:22:42 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-01-15 21:22:43 +1100] MISSED 8.8.8.8 (Google): no reply within 1s
[2026-01-15 21:22:43 +1100] TRACEROUTE (dropout) to 8.8.8.8, 20 hops max: stopped after hop 1 (192.168.1.1)
     1  192.168.1.1      0.5 ms
     2  *
```

They're the right choice for: machines you can't install a program on, quick one-off checks (`droptrace run`), macOS (until the programs support it), and RMM deployments where the script itself is all you want to push.

## Install

**Prerequisites:** Linux needs bash and `curl` or `wget`; setup installs `ping`, `traceroute`, `gzip` and `awk` if they're missing (apt, dnf, yum, pacman or zypper), and service mode needs systemd. To install them yourself: `sudo pacman -S --needed iputils traceroute gzip gawk` (Arch, CachyOS), `sudo apt install iputils-ping traceroute gzip gawk` (Debian, Ubuntu), `sudo dnf install iputils traceroute gzip gawk` (Fedora). macOS 12+ and Windows (PowerShell 5.1) need nothing extra.

> [!NOTE]
> Run on their own (the one-liners below), the installers fetch the engine (`droptrace.sh` or `DropTrace.ps1`) from release v0.2.0-alpha and check it against the release's `SHA256SUMS`, stopping if it doesn't match (`--no-verify` / `-NoVerify` skips the check; not recommended).

### Linux

```bash
git clone https://github.com/PaulTizzone/droptrace.git
cd droptrace/scripts && ./install-linux.sh
```

or without cloning:

```bash
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/scripts/install-linux.sh | sudo bash -s -- --mode service
```

### macOS

Download the scripts ZIP from [release v0.2.0-alpha](https://github.com/PaulTizzone/droptrace/releases/tag/v0.2.0-alpha) (`droptrace-scripts-v0.2.0-alpha.zip`) and unzip it, then in Terminal:

```bash
cd ~/Downloads/droptrace-scripts && bash install-macos.sh
```

### Windows

Download and extract the scripts ZIP from [v0.2.0-alpha](https://github.com/PaulTizzone/droptrace/releases/tag/v0.2.0-alpha), then right-click **install-windows.ps1** and choose **Run with PowerShell**. Or, in PowerShell as administrator, without downloading anything first:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/PaulTizzone/droptrace/main/scripts/install-windows.ps1))) -Mode Service
```

Setup asks whether you want it running in the background or only when you start it, and which addresses to ping. Afterwards these work in a new terminal on every system:

```
droptrace status     is it running, and today's dropouts
droptrace off        stop it (and don't start it automatically)   (also: stop)
droptrace on         start it again                               (also: start)
droptrace run        log in this window until Ctrl+C
```

## Installing without questions

Every option is optional; with any of them, setup asks nothing.

```bash
# Linux
sudo ./install-linux.sh --mode service --target 1.1.1.1 --keep-days 30
# macOS
sudo bash install-macos.sh --mode service --target 1.1.1.1 --keep-days 30
```

```powershell
# Windows (PowerShell as administrator)
powershell -ExecutionPolicy Bypass -File .\install-windows.ps1 -Mode Service -Target '1.1.1.1 Cloudflare' -KeepDays 30
```

Options: one for each [setting](#settings), e.g. `--ping-every 1` / `-PingEvery 1` or `--disk-min-free 2G` / `-DiskMinFree 2G`, and `--mode` / `-Mode`. They're saved into the config. `--target` / `-Target` (or `--targets` / `-Targets`) sets `TARGETS`.

## Ways to run it

| Mode | What it does | Linux | macOS | Windows |
|---|---|---|---|---|
| **Service** | Runs in the background and starts with the computer. Needs root / administrator. | systemd service `droptrace` | launchd daemon `io.github.paultizzone.droptrace` | Scheduled task `\DropTrace\droptrace`, as SYSTEM |
| **Start at logon** | Runs in the background as you, from when you sign in. | | | Scheduled task for your account |
| **On-demand** | Runs only while `droptrace run` is open. No root or administrator needed. | Yes | Yes | Yes |

On Windows, a scheduled task is used rather than a service, because a PowerShell script can't be a service without an extra program to wrap it. The task behaves like a service: it starts at boot, never times out, and restarts if it stops.

**One DropTrace per machine.** The scripts and the programs use the same names and places on purpose (`/usr/local/bin/droptrace`, the `droptrace` service, the same log folder). Installing a program replaces the scripts, keeping their logs. The scripts refuse to install or start while a program is installed (on Linux, a compiled `/usr/local/bin/droptrace`; on Windows, the `droptrace` service): uninstall it first if you really want the scripts instead.

## Commands

On Windows, options use PowerShell style: `-Short` rather than `--short`.

| Command | What it does |
|---|---|
| `droptrace run` | Log in this window until Ctrl+C. Settings can be given for this run only, e.g. `--target "1.1.1.1 Cloudflare"` |
| `droptrace on` (or `start`) | Start background logging, and start it automatically from now on. Installs the service first if needed. |
| `droptrace off` (or `stop`) | Stop background logging, and don't start it automatically |
| `droptrace restart` | Off and on again, e.g. after editing the config |
| `droptrace status` | Whether it's running, today's dropouts and the last minute's summary. `--short` gives one line. Exit code 0 means running. |
| `droptrace check` | Check the config and show the settings in use |
| `droptrace collect` | Print recent dropouts and minutes with loss, and save the logs to an archive. `--days 14 --out FILE`. Add `--viewer` (`-Viewer` on Windows) for a [DropTrace Viewer export](viewer.md), to see them in the dashboard on any computer (with the v0.3.0-alpha Viewer, until the scripts are rewritten) |
| `droptrace install` / `uninstall` | What setup runs; `uninstall --purge` also deletes the config and logs |
| `droptrace cleanup` | Compress and prune old logs now (it also happens automatically) |
| `droptrace default-config` | Print the default `droptrace-scripts.conf` |

## Settings

In `droptrace-scripts.conf` (the [Configurator](configurator.md) makes one in your browser). Each means the same as the [setting](configuration.md) of the same name in `droptrace.conf`, with the same default and syntax. `DT_<KEY>` environment variables win over the file, as in the programs.

| Setting | Default | What it does |
|---|---|---|
| `TARGETS` | `8.8.8.8 Google` | The IP to ping, with an optional label, written as in `droptrace.conf`. Given a list, the last one is used. IPv4 by default; an IPv6 address works too (`ping6` / `traceroute6` on Linux and macOS, the same ping and trace on Windows) |
| `PING_EVERY` | `1` | Seconds between pings, 0.5 to 60 |
| `PING_TIMEOUT` | `1` | Seconds to wait for each reply, no more than `PING_EVERY` |
| `INTERFACE` | | Network interface to test from (Linux and macOS). Empty uses the default route |
| `TRACE_EVERY` | `300` | Seconds between scheduled traceroutes |
| `TRACE_MAX_HOPS` | `20` | Maximum hops per traceroute |
| `TRACE_PROTOCOL` | `icmp` | Scripts only. Linux and macOS: `icmp`, `udp` or `tcp`. `icmp` matches the programs' traceroutes; Linux needs root for it, so without root `udp` is used. Windows always uses ICMP |
| `LOG_DIR` | | Where the logs go. Empty uses the standard place (below). On Windows, a folder of your own must be empty or hold only droptrace's files: install gives it the same locked-down permissions as the standard one |
| `KEEP_DAYS` | `90` | Delete days older than this. `0` keeps them forever |
| `MAX_LOG_SIZE` | `0` | Most space the logs may use, e.g. `1G`. Oldest days go first. `0` means no limit |
| `DISK_MIN_FREE` | `10%` | Delete the oldest days while the disk has less free space than this (`10%`, `2G`). `0` turns it off |
| `LOGS_READABLE_BY` | `users` | Who can read the service's logs and config: `users` (every local user) or `admins` (only administrators or root, and the logger). Applied each time the service starts; a per-user install's folders are its own anyway |

Cleanup runs at startup, every hour and at midnight: past days are gzipped, then the three limits are applied, oldest days first. Today's logs are never deleted, and each deletion is noted in the log.

The file starts with a `CONFIG_VERSION` line, its format: installing again upgrades a file an older version wrote (see [Updating](updating.md#what-an-update-changes)).

**The Linux service** runs the logger as root (it uses the system's `ping` and `traceroute`, and sets its folders' owners), but systemd fences it in: everything except its log folder is read-only to it, it can't gain more privileges, and it gets no devices, kernel settings or namespaces. A new `LOG_DIR` takes effect after `sudo droptrace install` again, which updates that list. (macOS's launchd has nothing like it.)

## Where files go

**Service mode, or run as root / administrator:** beside the programs' files ([Configuration: where files go](configuration.md#where-files-go)): `/etc/droptrace/droptrace-scripts.conf` and `/var/log/droptrace/default/` on Linux, `/Library/Application Support/DropTrace/droptrace-scripts.conf` and `/Library/Logs/DropTrace/default/` on macOS, `C:\ProgramData\DropTrace\droptrace-scripts.conf` and `C:\ProgramData\DropTrace\logs\default\` on Windows. The logs go in the same folder as the programs' `default` profile, so a program installed later carries on the history (logs from before, straight in the folder above, are moved there by the next install). On Windows the program itself (`DropTrace.ps1` and the `droptrace` command) goes in `C:\Program Files\DropTrace\scripts\`, which only administrators can change, since the SYSTEM task runs it; `C:\ProgramData\DropTrace` is locked the same way as the programs' (administrators change it, everyone else reads it).

**On-demand or start-at-logon, as a normal user:**

| | Linux | macOS | Windows |
|---|---|---|---|
| Program | `~/.local/bin/droptrace` | `~/.local/bin/droptrace` | `%LOCALAPPDATA%\DropTrace\` |
| Config | `~/.config/droptrace/droptrace-scripts.conf` | `~/Library/Application Support/DropTrace/droptrace-scripts.conf` | `%LOCALAPPDATA%\DropTrace\droptrace-scripts.conf` |
| Logs | `~/.local/state/droptrace/default/` | `~/Library/Logs/DropTrace/default/` | `%LOCALAPPDATA%\DropTrace\logs\default\` |

## RMM scripts

> [!WARNING]
> **The RMM scripts are suspended: don't use them until further notice.** They're being reviewed and their requirements rewritten; reviews found problems in them that aren't fixed yet (see [Known limitations](known-limitations.md#the-rmm-scripts-are-suspended)). The setup commands above still work on each machine.

The `scripts/rmm` folder has scripts to paste into an RMM tool (NinjaOne, Datto RMM, ConnectWise Automate, N-able, Atera, Syncro, Action1, Intune, Jamf, Kandji and similar). They run silently and need nothing but what the operating system ships with.

| Task | Windows (`rmm/windows/`) | Linux and macOS (`rmm/linux-macos/`) |
|---|---|---|
| Install or update, and turn on | `Install-DropTrace.ps1` | `install.sh` |
| Turn on | `Enable-DropTrace.ps1` | `on.sh` |
| Turn off | `Disable-DropTrace.ps1` | `off.sh` |
| Status (optionally to a NinjaOne custom field) | `Get-DropTraceStatus.ps1` | `status.sh` |
| Collect logs | `Get-DropTraceLogs.ps1` | `collect-logs.sh` |
| Uninstall | `Uninstall-DropTrace.ps1` | `uninstall.sh` |

**The install scripts are self-contained:** the whole engine is embedded in them (by `scripts/tools/build-scripts.sh`), so nothing is downloaded from GitHub, which client networks often block. The other scripts use the installed copy.

**Settings**, first found wins: script parameters (`-Target 1.1.1.1` on Windows, `--target 1.1.1.1` on Linux/macOS); RMM script variables or environment variables with the same names (NinjaOne: `Target`, `PingEvery`, `KeepDays`, `MaxLogSize`, `DiskMinFree`, `LogsReadableBy`...; Linux/macOS: `target`, `ping_every`, `keep_days`, `max_log_size`, `disk_min_free`, `logs_readable_by`; the older `Targets` still works); the **Settings** block at the top of each script. A setting left empty there keeps what the device already has (the default on a new install, the same as `droptrace-scripts.conf`: one ping a second), so running the install script again to update never resets settings changed since.

**Exit codes:** `0` = done (status: running), `1` = failed (status: not running, so you can alert on it), `2` = not installed.

**NinjaOne custom field:** in the status script, set `$NinjaField` (Windows) or `NINJA_CUSTOM_FIELD` (Linux/macOS) to a text custom field, e.g. `dropTraceStatus`. Each run writes a one-line status to it.

For the Windows desktop app there's one all-in-one RMM script instead: see [Windows: RMM script](windows.md#rmm-script-ninjaone-and-others).

Notes: the scripts always start 64-bit PowerShell, even from a 32-bit agent. Run them as SYSTEM or root. The Windows RMM script stages the engine in `C:\Program Files\DropTrace\scripts\` (never `%TEMP%`, which application control blocks), and the SYSTEM task, `\DropTrace\droptrace`, is visible in Task Scheduler and runs `C:\Program Files\DropTrace\scripts\DropTrace.ps1` without a hidden window. It still uses `-ExecutionPolicy Bypass`, because the scripts aren't signed yet, so EDR products that watch for PowerShell tasks running as SYSTEM may need it allowed.

**For managed fleets, use the program (MSI) instead.** Unsigned scripts can't run under application control (WDAC, or AppLocker script rules): they're held to Constrained Language Mode, which blocks the .NET calls the engine needs. The scripts edition is for unmanaged or one-off machines. See [Hardened and managed installs](hardening.md).

## Supported systems

| System | Versions | Needs |
|---|---|---|
| **Linux** | Debian, Ubuntu, Mint, Pop!_OS, Raspberry Pi OS, Fedora, RHEL, Rocky, AlmaLinux, Arch, Manjaro, EndeavourOS, CachyOS, openSUSE, SLES | `ping`, `traceroute`, `gzip`, `awk`. Setup installs any that are missing. Service mode needs systemd; elsewhere use on-demand mode. |
| **macOS** | 12 Monterey and newer | Nothing extra |
| **Windows** | Windows 10 and 11, Server 2016 and newer | Nothing extra |

Tested on Debian 13 (bash) and Windows 11 Pro (PowerShell) only; the rest, macOS included, should work but isn't tested. See [Testing status](testing.md).
