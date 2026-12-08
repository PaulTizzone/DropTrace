# Architecture (v0.4.0-beta)

The beta's design, agreed with Paul on 2026-12-08. It is being built in #31, and the other design files describe the code as it is until each step lands.

## Modules

One binary and one process: separate Go packages under `cmd/droptrace`, standard library only.

- **Engine:** measures, and writes the raw log. Its one piece of judgement is deciding when to measure more (rapid TCP checks, traceroutes at a dropout and its recovery, the CGNAT trace). That trigger is shared code, and the engine logs it in the raw log as a fact.
- **Analyser:** reads only log records, never the engine's internal state, so it gives the same results live and from files. It produces dropouts, verdicts, events, incidents, the baseline and reports. Everything it says states what was measured.
  - **Live** in the backend: events, incidents and alerts (webhooks included on headless installs). It replays the day's recent records on start to rebuild its state. A panic in the analyser is caught and logged, and the engine keeps recording.
  - **Batch:** the window, CLI, web page, reports and the Viewer run it over the log files. Results are cached per user (`~/.cache`, `%LOCALAPPDATA%`), stamped with the analyser's version and the size of the raw file. The cache can be deleted at any time and is never evidence.
  - Its version is stamped in every report and in `.events.log`.
- **Front ends:** the CLI, the web page and the window (with tray and notifications). They show what the analyser works out.

## Packages

Built in step 1. Each package is a folder of `cmd/droptrace` and uses only the ones before it: `about`, `human`, `platform`, `netprobe`, `config`, `logstore`, `trigger` (the dropout rule the engine and the analyser share), `system`, `update`, `analyser`, `engine`, `web`, `backend`, `window`, then `main` (the commands, services and installs). docs/building.md says what each holds. Until steps 3 and 4, the engine still feeds the analyser's rules engine directly, and the front ends read the monitor's state.

## Editions

Each edition builds on the one before it.

| Edition | Built from | Packaged as |
|---|---|---|
| Scripts | Their own engine (bash, PowerShell) writing the same raw log; no analyser | Linux, Windows, RMM (#20) |
| CLI | Engine + analyser | Portable binary; in every install |
| Server | CLI + web page + webhooks | Linux service, Windows service, Docker |
| GUI | Server + window, tray, notifications | MSI, Linux desktop install, Flatpak |
| Viewer | Analyser + window, no engine | A mode of GUI and CLI; portable exe, AppImage |

There's no AppImage of the full program. What a platform can't do (Flatpak: no traceroute, so no hop features, verdicts or CGNAT check) is a limitation of that packaging, not an edition.

## Log files

Per profile, per day:

| File | Contents | Written by | Shareable |
|---|---|---|---|
| `droptrace-DATE.log` | Raw capture only (below) | Engine, scripts | Yes: the evidence |
| `droptrace-DATE.events.log` | What the analyser concluded at the time (events, incidents, verdicts), plus every alert sent or failed | Analyser | Optional |
| `droptrace-DATE.system.log` | DropTrace's own operations: starts, config changes, web sign-ins, update checks, cleanup, write failures, warnings | All modules | No |

The raw log is line-based, readable by people, and simple for bash and PowerShell to write. It contains:
- a header in each file: log format, DropTrace version, edition, host, time zone;
- on every start, the settings that shape the measuring (targets, interval, timeout, interface, wired or Wi-Fi);
- one line per ping round, with every probe (targets, router, hops);
- traceroutes, DNS, TCP, public IP, routes, adapter and Wi-Fi changes, sleep and resume, clock state, and speed tests;
- the engine's triggers, as facts.

The raw log never holds the router's MAC address, sign-ins or anything else about the program; those go in the system log. `.hits.log` becomes an export, and `.details.log` and `.jsonl` go. The exact line formats are specified in docs/log-format.md (#31, step 2).

## Swapping between editions and machines

- The same config format, and the same folder layout below the root, in every edition (Docker included).
- Settings an edition can't use are kept, and `check` notes them.
- A Viewer export is the move format: `droptrace import` puts it into a new profile named after the original host, keeping its origin (host, edition, version).

## Docker profiles

The same profile layout under /config as the other editions. A `default` profile is used when none is set, and `DT_PROFILE` picks another. A second profile runs as a second container using the same volumes. Existing Docker installs aren't moved (before v1.0; releases.md).
