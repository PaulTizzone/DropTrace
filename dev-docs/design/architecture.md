# Architecture (v0.4.0-beta)

The beta's design, agreed with Paul on 2026-12-08. It is being built in #31, and the other design files describe the code as it is until each step lands.

## Modules

One binary and one process: separate Go packages under `cmd/droptrace`, standard library only.

- **Engine:** measures, and writes the raw log. Its one piece of judgement is deciding when to measure more (rapid TCP checks, traceroutes at a dropout and its recovery, the CGNAT trace). That trigger is shared code, and the engine logs it in the raw log as a fact.
- **Analyser:** reads only log records, never the engine's internal state, so it gives the same results live and from files. It produces dropouts, verdicts, events, incidents, the baseline and reports. Everything it says states what was measured.
  - **Live** in the backend (`analyser/live.go`): events, incidents and alerts (the alert channels included on headless installs), and the status's picture of the connection (`analyser/now.go`): internet up or down, each probe's latest pings and sparkline, silent hops, the latest DNS and TCP checks, traceroute, public IP and clock. The Viewer gets the same picture as at the end of its logs (`StateAt`). It reads the raw log file as it grows, about once a second, with the same code that reads old files. Before the engine writes its START it reads back today's file and the days the batch analysis warms today up on, quietly (nothing written or alerted), to rebuild its state; this replaces `.state.json`. Low disk space, a web login lockout and the wrong network aren't in the raw log: the engine passes them straight to its rules. A panic is caught and logged (system log and the OS log): the entry that caused it is skipped and the analyser is rebuilt by reading the log again. After 3 in an hour it stops until the monitor restarts, and the status says so. The engine keeps recording throughout.
  - **Batch** (`analyser/batch.go`): reports, exports, the web page and the Viewer read `Records`, which runs it over the log files a day at a time, in parallel. Each day is read after its warm-up days (the latest earlier day, and up to 7 before that while each starts in a dropout), keeping only what it gives while reading the day itself. A finished day (before today, and compressed or unchanged for 10 minutes) is cached, (in the Viewer, every day, as its copies never grow; in memory only until the 10 minutes are up) keyed by the analyser's version, the analysis settings (never secrets), the baselines in force on the day and its warm-up days (so measuring again leaves older days cached), the time zone, and each file read (name, size, first 64 KiB): in memory (64 MB, least recently used), and outside the running monitor in the person's cache folder (`os.UserCacheDir()/droptrace/analysis`, pruned after 60 days unused; not for dev builds, root, SYSTEM or service accounts: `platform.SystemAccount`). Today carries on from where it got to. Files are read as they go, 256 KB at a time, and a process that's recording (`StartMonitor`) works out at most 2 days at once (`BatchWorkers`), and `eachDay` hands each day over as it's done, so a period is in memory once (#141). The page keeps a report for 15 or 20 seconds only, and lets go of what it keeps before building a download (`web/app.go`, `dropOldReports`, `forDownload`). In Docker's 256 MB, 30 days with about 400 dropouts a day fit, cold; 90 such days don't, nor in 512 MB (about 390 MB of minutes and events; a peak of 655 MB in 1 GB). The cache can be deleted at any time and is never evidence.
  - Its version is stamped in every report and in `.events.log`.
- **Front ends:** the CLI, the web page and the window (with tray and notifications). They show what the analyser works out.

## Packages

Built in step 1. Each package is a folder of `cmd/droptrace` and uses only the ones before it: `about`, `human`, `platform`, `netprobe`, `config`, `logstore`, `trigger` (the dropout rule the engine and the analyser share), `system`, `update`, `analyser`, `engine`, `web`, `backend`, `window`, then `main` (the commands, services and installs). docs/building.md says what each holds. The engine concludes nothing: the status's connection, `/metrics` and the CLI's `status` come from the live analyser, and the engine adds only what isn't in the raw log (uptime, sleep, the baseline's measuring, cleanup, the Wi-Fi network's name, the settings).

## Editions

Each edition builds on the one before it.

| Edition | Built from | Packaged as |
|---|---|---|
| Scripts | Their own engine (bash, PowerShell) writing the same raw log; no analyser | Linux, Windows, RMM (#20) |
| CLI | Engine + analyser | Portable binary; in every install |
| Server | CLI + web page + alert channels | Linux service, Windows service, Docker |
| GUI | Server + window, tray, notifications | MSI, Linux desktop install, Flatpak |
| Viewer | Analyser + window, no engine | A mode of GUI and CLI; portable exe, AppImage; in the browser (WebAssembly, #164) |

They are one binary told apart by how it's started, not separate builds (step 5): `about.Edition()` says `server` for the `service` command every service definition and Docker use, and `cli` for anything else. There's no AppImage of the full program. What a platform can't do (Flatpak: no traceroute, so no hop features, verdicts or CGNAT check) is a limitation of that packaging, not an edition.

## Log files

Per profile, per day:

| File | Contents | Written by | Shareable |
|---|---|---|---|
| `droptrace-DATE.log` | Raw capture only (below) | Engine, scripts | Yes: the evidence |
| `droptrace-DATE.events.log` | What the analyser concluded at the time (events, incidents, verdicts), plus every alert sent or failed | Analyser | Optional |
| `droptrace-DATE.system.log` | DropTrace's own operations: starts, config changes, web sign-ins, update checks, cleanup, write failures, warnings | All modules | No |

The raw log is line-based, readable by people, and simple for bash and PowerShell to write. It contains:
- a header in each file, and before each start: log format, DropTrace version, edition, host, time zone (reports name the computers from it);
- on every start, the settings that shape the measuring (targets, interval, timeout, interface, wired or Wi-Fi);
- one line per ping round, with every probe (targets, router, hops);
- traceroutes, DNS, TCP, TLS, path MTU, public IP, routes, adapter and Wi-Fi changes, sleep and resume, clock state, and speed tests;
- the engine's triggers, as facts.

The raw log never holds sign-ins or anything else about the program; those go in the system log. `.hits.log` becomes an export, and `.details.log` and `.jsonl` go. The exact line formats are specified in docs/log-format.md (#31, step 2).

## Swapping between editions and machines

- The same config format, and the same folder layout below the root, in every edition (Docker included).
- Settings an edition can't use are kept, and `check` notes the ones changed from their defaults (`config.UnusedKeys`: desktop-only outside the desktop app, Docker, user mode, `--config`).
- A Viewer export is the move format: `droptrace import FILE [--name NAME]` (`analyser/import.go`, `system.ProfileImport`) makes a new profile named after the original host (made a valid name). The origin lives in the logs themselves: each run's `DROPTRACE` line names its computer, version and time zone.

Decided with Paul (2026-12-09, step 7):

- **Viewer exports only**, and every file must match the manifest, or nothing is imported (the Viewer only shows a mismatch; an import goes into the evidence folder). Never into an existing profile, or a log folder with files in it. The logs are copied byte for byte, the manifest kept as `imported.json` beside them, and the system log gets a `NOTE`. The active profile doesn't change. Needs profile admin rights; refused in Docker (`/config` is read-only: unzip on the host) and with `--config`.
- **Reports name the computers from the logs:** the engine writes a `DROPTRACE` line before each `START` in a file that already has lines, the batch analysis collects them per day (`DayResult.Hosts`), and `Records` returns those in the period: "office-pc until 4 Dec 2026 09:12, then laptop". Without one, the Viewer's origin or this computer.
- **Time zone:** when the export's settings leave `TIMEZONE` empty and its zone isn't this computer's, the import sets `TIMEZONE` to it.
- **The desktop apps** (#32): **Import…** in the Profiles dialog picks a ZIP in the Open box, opens it as the user (so a file that isn't an export is refused before any prompt) and shows its summary and a name, then runs `droptrace import FILE --name NAME` through the administrator prompt (directly in user mode). The page never sends a path: the import takes only the file picked (`web/import.go`, shared with the command).

## Docker profiles

The same profile layout as the other editions, under two roots: config `/config/profiles/<name>/`, logs `/data/<name>/`. A `default` profile is used when none is set, and `DT_PROFILE` picks another. A second profile runs as a second container using the same volumes. Existing Docker installs aren't moved (before v1.0; releases.md).

Decided with Paul (2026-12-09, step 6):

- **The image's build says it's Docker** (`-X main.packaging=docker` in the Dockerfile, `platform.Docker()`), not a container check: it works under Podman and Kubernetes, and the ordinary Linux binary in some other container isn't mistaken for it.
- **DT_PROFILE is Docker's alone.** It fixes the container's profile; the `profile` file isn't used, so containers sharing /config don't switch together. A Docker profile is any with a config folder, a log folder or the container's DT_PROFILE: settings files are optional. A DT_PROFILE that isn't a valid name stops the program.
- **/config is read-only.** `profile new/use/rename/delete` are refused in a container (`ErrDockerProfiles`); profiles are made on the host. The self-signed certificate stays in /data (one for every profile, where it was before).
- **DT_CONFIG is removed**; `--config` stays for the CLI. Files left at the top of /config and /data by an install from before profiles are named in a start-up warning (`OldDockerFiles`) and docs/docker.md says how to move them.
