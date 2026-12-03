# Scripts edition (Linux, macOS, Windows)

> [!CAUTION]
> The scripts, and especially the RMM scripts, haven't been run on a real system or in an RMM yet. Try them on one or two test machines first.

The scripts edition is DropTrace with nothing to download but a script: **bash** for Linux and macOS, **PowerShell** for Windows (the Windows PowerShell 5.1 every Windows has). It uses the system's own `ping` and `traceroute`.

It does less than the programs: it pings **one** target (the first address in `TARGETS`), logs every missed ping, a summary each minute, dropouts and recoveries, and a traceroute at each dropout and recovery. The programs add several targets, your router and ISP hops, verdicts, DNS / TCP / public IP checks, the dashboard and the PDF report. But the scripts read the **same `droptrace.conf`** (they skip the settings they don't use) and write the **same daily log files**, so you can switch to a program later and keep the history, and the programs' [exports](dashboard.md) include the scripts' logs.

They're the right choice for: machines you can't install a program on, quick one-off checks (`droptrace run`), macOS (until the programs support it), and RMM deployments where the script itself is all you want to push.

## Install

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

Download the scripts ZIP from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest) (`droptrace-scripts-vX.Y.Z.zip`) and unzip it, then in Terminal:

```bash
cd ~/Downloads/droptrace-scripts && bash install-macos.sh
```

### Windows

Download and extract the scripts ZIP, then right-click **install-windows.ps1** and choose **Run with PowerShell**. Or, in PowerShell as administrator, without downloading anything first:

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
sudo ./install-linux.sh --mode service --targets "1.1.1.1 Cloudflare" --keep-days 30
# macOS
sudo bash install-macos.sh --mode service --targets "1.1.1.1 Cloudflare" --keep-days 30
```

```powershell
# Windows (PowerShell as administrator)
powershell -ExecutionPolicy Bypass -File .\install-windows.ps1 -Mode Service -Targets "1.1.1.1 Cloudflare" -KeepDays 30
```

Options: `--targets` / `-Targets`, `--interface`, `--trace-every` / `-TraceEvery`, `--trace-max-hops` / `-TraceMaxHops`, `--trace-protocol` / `-TraceProtocol`, `--drop-after` / `-DropAfter`, `--keep-days` / `-KeepDays`, `--log-dir` / `-LogDir`, and `--mode` / `-Mode`. They're saved into the config.

## Ways to run it

| Mode | What it does | Linux | macOS | Windows |
|---|---|---|---|---|
| **Service** | Runs in the background and starts with the computer. Needs root / administrator. | systemd service `droptrace` | launchd daemon `io.github.paultizzone.droptrace` | Scheduled task `\DropTrace\droptrace`, as SYSTEM |
| **Start at logon** | Runs in the background as you, from when you sign in. | | | Scheduled task for your account |
| **On-demand** | Runs only while `droptrace run` is open. No root or administrator needed. | Yes | Yes | Yes |

On Windows, a scheduled task is used rather than a service, because a PowerShell script can't be a service without an extra program to wrap it. The task behaves like a service: it starts at boot, never times out, and restarts if it stops.

**One DropTrace per machine.** The scripts and the programs use the same names and places on purpose. On Linux and macOS, installing a program replaces the scripts, and installing the scripts replaces a program (both are `/usr/local/bin/droptrace`, the `droptrace` service), with the config and logs kept. On Windows, the scripts refuse to start while the program's `droptrace` service is installed, since both would write to the same log folder.

## Commands

On Windows, options use PowerShell style: `-Short` rather than `--short`.

| Command | What it does |
|---|---|
| `droptrace run` | Log in this window until Ctrl+C. Settings can be given for this run only, e.g. `--targets 1.1.1.1` |
| `droptrace on` (or `start`) | Start background logging, and start it automatically from now on. Installs the service first if needed. |
| `droptrace off` (or `stop`) | Stop background logging, and don't start it automatically |
| `droptrace restart` | Off and on again, e.g. after editing the config |
| `droptrace status` | Whether it's running, today's dropouts and the last minute's summary. `--short` gives one line. Exit code 0 means running. |
| `droptrace check` | Check the config and show the settings in use |
| `droptrace collect` | Print recent dropouts and minutes with loss, and save the logs to an archive. `--days 14 --out FILE` |
| `droptrace install` / `uninstall` | What setup runs; `uninstall --purge` also deletes the config and logs |
| `droptrace cleanup` | Compress and prune old logs now (it also happens automatically) |
| `droptrace default-config` | Print the default config: the same `droptrace.conf` every edition writes |

## Settings the scripts use

From [`droptrace.conf`](configuration.md): `TARGETS` (the first address is pinged), `INTERFACE` (Linux and macOS only), `TRACE_EVERY`, `TRACE_MAX_HOPS`, `TRACE_PROTOCOL` (scripts only: `udp`, `icmp` or `tcp`; Windows always uses icmp), `DROP_AFTER`, `LOG_DIR` and `KEEP_DAYS`. Every other setting is valid and kept, just not used by the scripts. `DT_<KEY>` environment variables win over the file, as in the programs.

## Where files go

**Service mode, or run as root / administrator:** the same places as the programs ([Configuration: where files go](configuration.md#where-files-go)): `/etc/droptrace.conf` and `/var/log/droptrace/` on Linux, `/Library/Application Support/DropTrace/droptrace.conf` and `/Library/Logs/DropTrace/` on macOS, `C:\ProgramData\DropTrace\droptrace.conf` and `C:\ProgramData\DropTrace\logs\` on Windows.

**On-demand or start-at-logon, as a normal user:**

| | Linux | macOS | Windows |
|---|---|---|---|
| Program | `~/.local/bin/droptrace` | `~/.local/bin/droptrace` | `%LOCALAPPDATA%\DropTrace\` |
| Config | `~/.config/droptrace/droptrace.conf` | `~/Library/Application Support/DropTrace/droptrace.conf` | `%LOCALAPPDATA%\DropTrace\droptrace.conf` |
| Logs | `~/.local/state/droptrace/` | `~/Library/Logs/DropTrace/` | `%LOCALAPPDATA%\DropTrace\logs\` |

## RMM scripts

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

**Settings**, first found wins: script parameters (`-Targets "1.1.1.1"` on Windows, `--targets 1.1.1.1` on Linux/macOS); RMM script variables or environment variables with the same names (NinjaOne: `Targets`, `KeepDays`...; Linux/macOS: `targets`, `keep_days`; the old `Target` still works); the **Settings** block at the top of each script.

**Exit codes:** `0` = done (status: running), `1` = failed (status: not running, so you can alert on it), `2` = not installed.

**NinjaOne custom field:** in the status script, set `$NinjaField` (Windows) or `NINJA_CUSTOM_FIELD` (Linux/macOS) to a text custom field, e.g. `dropTraceStatus`. Each run writes a one-line status to it.

For the Windows desktop app there's one all-in-one RMM script instead: see [Windows: RMM script](windows.md#rmm-script-ninjaone-and-others).

Notes: the scripts always start 64-bit PowerShell, even from a 32-bit agent. Run them as SYSTEM or root. Some EDR products watch for hidden PowerShell scheduled tasks running as SYSTEM; the task has a clear name and lives in `C:\ProgramData\DropTrace`, but you may need to allow it.

## Supported systems

| System | Versions | Needs |
|---|---|---|
| **Linux** | Debian, Ubuntu, Mint, Pop!_OS, Raspberry Pi OS, Fedora, RHEL, Rocky, AlmaLinux, Arch, Manjaro, EndeavourOS, CachyOS, openSUSE, SLES | `ping`, `traceroute`, `gzip`, `awk`. Setup installs any that are missing. Service mode needs systemd; elsewhere use on-demand mode. |
| **macOS** | 12 Monterey and newer | Nothing extra |
| **Windows** | Windows 10 and 11, Server 2016 and newer | Nothing extra |
