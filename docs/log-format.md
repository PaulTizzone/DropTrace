# Log files

Every edition of DropTrace (the scripts, the CLI, the server, Docker and the desktop apps) writes the same two log files in the same format. Logs from any edition can be read the same way, compared line by line, and fed to the same tools. The programs also write files of their own beside them for the extra things they check.

All files sit in `LOG_DIR`, one set per day. Past days are compressed (`.gz`).

| File | Written by | What's in it |
|---|---|---|
| `droptrace-YYYY-MM-DD.log` | every edition | The log: start and stop, every missed ping to a target, a summary per target each minute, dropouts, every traceroute, cleanup |
| `droptrace-YYYY-MM-DD.hits.log` | every edition | Just the failures: every missed ping to a target, and the traceroutes taken at dropouts and recoveries |
| `droptrace-YYYY-MM-DD.details.log` | the programs | Everything else the programs log: the router and hops, the internet as a whole, IPv6, DNS, TCP, public IP, routes, verdicts, network adapters and Wi-Fi, sleep, the clock, the baseline, warnings, and the events |
| `droptrace-YYYY-MM-DD.events.log` | the programs | Just the events and incidents (also in `.details.log`) |
| `droptrace-YYYY-MM-DD.jsonl` | the programs | The same data as JSON, one record per line, for the dashboard and reports |

The `.log` and `.hits.log` lines below are the whole list: neither file ever holds anything else. A line that changes format here changes in every edition at once.

## Lines

Every entry starts with the time in brackets. A traceroute's hops follow on lines indented by four spaces:

```
[2026-12-04 10:15:02 +1100] TEXT
```

A target is written as its IP, with its label in brackets when it has one: `8.8.8.8 (Google)`. Times in seconds are plain numbers (`2s`, `0.5s`). Durations are `42s`, `3m 12s`, `2h 5m` or `1d 4h`. Milliseconds have one decimal place below 100 (`12.4`) and none from 100 up (`143`).

### `.log`

```
[ts] MONITOR STARTED (DropTrace v1.0.0, app, log format 2; targets 8.8.8.8 (Google), 1.1.1.1 (Cloudflare); ping every 1s, timeout 2s; traceroute every 300s, 20 hops max; dropout after 2 missed in a row)
[ts] MONITOR STOPPED (ran for 2h 5m)
[ts] MISSED 8.8.8.8 (Google): no reply within 2s
[ts] SUMMARY 10:15 8.8.8.8 (Google) - sent 60, replies 59, lost 1 (1.7%), rtt min/avg/max 10.1/12.4/20.0 ms, jitter 1.2 ms
[ts] *** DROPOUT DETECTED *** (first missed ping at 10:15:02)
[ts] *** CONNECTION RESTORED *** (down for 42s)
[ts] TRACEROUTE (scheduled) to 8.8.8.8, 20 hops max: reached the target
     1  192.168.1.1      0.4 ms
     2  *
     3  100.64.0.1       8.2 ms
     4  8.8.8.8          11.9 ms
[ts] CLEANUP deleted 2026-09-01 (1.2 MB): older than KEEP_DAYS (90 days)
```

- **MONITOR STARTED**: the edition is `app` (the CLI, the server, Docker and the desktop apps) or `scripts`, then the log format (see [Log format versions](#log-format-versions)). The scripts have one target. A dropout is when every target misses that many pings in a row (`EVENT_DROPOUT` in the programs; 3 in the scripts).
- **MISSED**: one line for every lost ping to every target, including during a dropout. After the colon comes `no reply within <PING_TIMEOUT>s`, or the error the ping gave (e.g. `network is unreachable`).
- **SUMMARY**: one line per target for each minute that had pings, written just after it ends. The `rtt` and `jitter` part is left out when nothing replied. Jitter is the average change in reply time between consecutive replies in the minute (a lost ping breaks the chain), or 0.0 with fewer than two in a row.
- **DROPOUT DETECTED / CONNECTION RESTORED**: the time is when the first missed ping was sent. If the monitor stops during a dropout, the restored line ends with ` (the monitor stopped while it was down)`.
- **TRACEROUTE**: why it ran (`startup`, `scheduled`, `dropout` or `restored`), then how it ended: `reached the target`, `stopped after hop N (IP)` or `no hop answered`. Each hop is its number, IP and reply time, `*` when it didn't answer, and `  !unreachable` when it said the target can't be reached.
- **CLEANUP**: a day deleted, why, and how much space it used. Reasons: `older than KEEP_DAYS (N days)`, `logs over MAX_LOG_SIZE (size)` and `disk free space below DISK_MIN_FREE (limit)`.

### `.hits.log`

Copies of the `.log` lines for every **MISSED** ping and for the **TRACEROUTE**s taken at a `dropout` or `restored`, in the same format. The file only appears on a day with failures.

### The programs' own files

`.details.log` uses the same `[ts] TEXT` form with its own lines (router and hop misses, `SUMMARY` lines for the internet as a whole, the router and hops, `VERDICT`, `DNS FAIL`, `PUBLIC IP CHANGED`, `NETWORK`, `EVENT` and more). Those can change between versions. `.jsonl` and `.events.log` are described in [Logs and evidence](logs.md#the-log-files).

## Log format versions

Logs are never rewritten, even by an upgrade: they're the evidence. Instead, each `MONITOR STARTED` line says which format the lines after it use, and everything that reads logs (the dashboard, reports, `export`, and later the Viewer) reads every format below.

| Format | Written by | Difference |
|---|---|---|
| 1 | v0.1.0-alpha (first published as ALPHA-v0.1.0) | No `log format` in `MONITOR STARTED`: `(DropTrace v0.1.0-alpha, app; targets ...)` |
| 2 | every release after v0.1.0-alpha | `, log format 2` after the edition. Otherwise the same as format 1. |

A change to any line in this page gets a new format number, and the readers keep reading the old one.

