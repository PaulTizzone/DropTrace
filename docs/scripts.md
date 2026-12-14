# Scripts edition (Linux, macOS, Windows)

> [!WARNING]
> **The scripts and the RMM scripts are on hold.** They'll be completely rewritten once the programs (CLI, server and desktop app) are finished, to match them. Until then they get no new features or fixes, and no release includes them: the earlier test releases that had them were withdrawn, so they can't be installed until the rewrite. This page describes them for machines already running them. For anything new, use the [programs](editions.md). See [Known limitations](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite). Don't install them on a machine that has a program edition: on Linux they [replace it](known-limitations.md#the-scripts-cant-share-a-machine-with-a-program).

> [!CAUTION]
> The scripts, and especially the RMM scripts, haven't been run on a real system or in an RMM yet. Try them on one or two test machines first.

> **More detail:** the [Scripts page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Scripts) has every setting's explanation, every file location, the RMM scripts and the Linux service's sandboxing.

The scripts edition is DropTrace with nothing to download but a script: **bash** for Linux and macOS, **PowerShell** for Windows (the Windows PowerShell 5.1 every Windows has). It uses the system's own `ping` and `traceroute`.

It's deliberately basic: it pings **one** target, runs a traceroute on a schedule and at each dropout and recovery, and cleans up old logs. It has no events, severities, alerts or verdicts; the programs add those, plus several targets, your router and ISP hops, DNS / TCP / public IP checks, the dashboard and the ISP report. The scripts have their own small config, **`droptrace-scripts.conf`**, whose settings are the programs' settings of the same names, with the same defaults and syntax.

It writes two logs a day in the earlier [log format](log-format.md#log-format-versions) (2), not the programs' own (3) until its rewrite ([Log files](logs.md#the-log-files)). A program's [evidence ZIP](dashboard.md) includes them, but its reports, charts and the Viewer read only format 3 ([Known limitations](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite)):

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

The scripts can't be installed until their rewrite ([#20](https://github.com/PaulTizzone/droptrace/issues/20)): no release includes them, and the earlier test releases that had them were withdrawn.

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
| `droptrace collect` | Print recent dropouts and minutes with loss, and save the logs to an archive. `--days 14 --out FILE`. Add `--viewer` (`-Viewer` on Windows) for a [DropTrace Viewer export](viewer.md), to see them in the dashboard on any computer (once the scripts are rewritten: until then they write log format 2, which the Viewer refuses) |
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

## Where files go

**Service mode, or run as root / administrator:** beside the programs' files ([Configuration: where files go](configuration.md#where-files-go)), with the config as `droptrace-scripts.conf` and the logs in the programs' `default` profile folder, so a program installed later carries on the history. **On-demand or start-at-logon, as a normal user:** the program, config and logs sit in your own folders (`~/.local/...` on Linux and macOS, `%LOCALAPPDATA%\DropTrace\` on Windows). Every path: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Scripts#where-files-go).

## RMM scripts

> [!WARNING]
> **The RMM scripts are suspended: don't use them until further notice.** Reviews found problems that aren't fixed yet (see [Known limitations](known-limitations.md#the-rmm-scripts-are-suspended)).

The `scripts/rmm` folder has self-contained scripts to paste into an RMM tool, to install or update, turn on and off, report status (optionally to a NinjaOne custom field), collect logs and uninstall. Exit codes: `0` done (or running), `1` failed (or not running), `2` not installed. Settings come from script parameters, then RMM variables, then the block at the top of each script. The table of scripts, setting names and notes: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Scripts#rmm-scripts). For the Windows desktop app there's one all-in-one script instead: [Windows: RMM script](windows.md#rmm-script-ninjaone-and-others).

**For managed fleets, use the program (MSI) instead.** Unsigned scripts can't run under application control: [Hardened and managed installs](hardening.md).

## Supported systems

| System | Versions | Needs |
|---|---|---|
| **Linux** | Debian, Ubuntu, Mint, Pop!_OS, Raspberry Pi OS, Fedora, RHEL, Rocky, AlmaLinux, Arch, Manjaro, EndeavourOS, CachyOS, openSUSE, SLES | `ping`, `traceroute`, `gzip`, `awk`. Setup installs any that are missing. Service mode needs systemd; elsewhere use on-demand mode. |
| **macOS** | 12 Monterey and newer | Nothing extra |
| **Windows** | Windows 10 and 11, Server 2016 and newer | Nothing extra |

Tested on Debian 13 (bash) and Windows 11 Pro (PowerShell) only; the rest, macOS included, should work but isn't tested. See [Testing status](testing.md).
