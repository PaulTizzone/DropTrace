# Logs and evidence

## The log files

Each day gets its own file in the log folder ([where](configuration.md#where-files-go)): `droptrace-YYYY-MM-DD.log`, the human-readable log. The [scripts](scripts.md) also write `droptrace-YYYY-MM-DD.hits.log`, just the lost pings and the traceroutes taken at dropouts. The programs also write `droptrace-YYYY-MM-DD.events.log`, just the [events](#events-and-incidents), and `droptrace-YYYY-MM-DD.jsonl`, one JSON record per minute and per event, which the dashboard and the PDF use. Finished days are gzipped. Together they use roughly 1 to 3 MB a day before compression, depending on how many targets and hops are watched.

**The names and line format are the same in every edition** (scripts and programs, Linux, Windows and macOS), so logs can move between them: copy a log folder from a Windows PC to a Linux server, or switch from the scripts to a program, and the history carries on.

A short dropout, from a program (example addresses):

```
[2026-01-15 21:22:41 +1100] MISSED all internet targets (no reply within 1s)
[2026-01-15 21:22:43 +1100] MISSED all internet targets (no reply within 1s)
[2026-01-15 21:22:43 +1100] *** DROPOUT DETECTED *** (first missed ping at 21:22:41; none of the internet targets answered)
[2026-01-15 21:22:42 +1100] TRACEROUTE (dropout) to 8.8.8.8, 20 hops max: stopped after hop 1 (192.168.1.1)
     1  192.168.1.1      0.5 ms
     2  *
[2026-01-15 21:22:45 +1100] *** CONNECTION RESTORED *** (down for 4s)
[2026-01-15 21:22:45 +1100] VERDICT Your router (192.168.1.1) kept answering, but the first ISP hop (hop 2, 100.66.12.1) didn't. The break was between your router and the ISP: usually the NBN connection, the line, or the ISP's access equipment.
[2026-01-15 21:23:00 +1100] SUMMARY 21:22 internet (+4s with no target answering) - sent 168, replies 168, lost 0 (0.0%), rtt min/avg/max 9.8/14.2/31.5 ms, jitter 1.2 ms
```

The same from the scripts, which ping one target and leave out the verdict:

```
[2026-01-15 21:22:41 +1100] MISSED (no reply within 1s)
[2026-01-15 21:22:43 +1100] MISSED (no reply within 1s)
[2026-01-15 21:22:45 +1100] MISSED (no reply within 1s)
[2026-01-15 21:22:45 +1100] *** DROPOUT DETECTED *** (first missed ping at 21:22:41)
[2026-01-15 21:22:49 +1100] *** CONNECTION RESTORED *** (down for 8s)
[2026-01-15 21:22:45 +1100] TRACEROUTE (dropout)
     1  192.168.1.1  0.5 ms
     2  *
[2026-01-15 21:22:53 +1100] TRACEROUTE end
[2026-01-15 21:23:00 +1100] SUMMARY 21:22 - sent 30, replies 26, lost 4 (13.3%), rtt min/avg/max 9.8/14.2/31.5 ms
```

(The scripts' traceroutes run alongside the pings, so a traceroute block is written when it finishes and can appear a few lines after events that happened while it ran. The timestamps are always accurate.)

| Line | When |
|---|---|
| `SUMMARY` | Every minute: for the internet as a whole and for each target, your router and each hop (programs), or for the one target (scripts) |
| `MISSED`, `ERROR` | A target or your router didn't reply within `PING_TIMEOUT`, or the ping failed outright |
| `TARGET DOWN` / `TARGET UP` | One target stopped answering while the others were fine |
| `*** DROPOUT DETECTED ***` / `*** CONNECTION RESTORED ***` | Every internet target stopped answering, and when they came back |
| `VERDICT` | Where the dropout happened |
| `*** GATEWAY DOWN ***` / `GATEWAY UP` | Your router stopped answering |
| `*** DEGRADED ***` / `DEGRADED END` | An internet quality rule (loss, latency or jitter) was active |
| `EVENT`, `EVENT END`, `INCIDENT` | Programs: an [event rule](configuration.md#event-rules) fired or stopped, and an incident closed (also in the events log) |
| `*** DNS OUTAGE ***`, `*** SYSTEM DNS FAILING ***`, `*** TCP FAILING ***` | DNS or TCP problems, and `ENDED` when they end |
| `*** WIFI DISCONNECTED ***` / `WIFI CONNECTED`, `*** ADAPTER DOWN ***` / `ADAPTER UP` | Windows: the Wi-Fi or adapter carrying the internet dropped |
| `SYSTEM SLEEP` / `SYSTEM RESUMED` | Windows: the computer slept; that time isn't counted as up or down |
| `TRACEROUTE` | Scheduled, at startup, and at the start and end of every dropout |
| `ROUTE CHANGED`, `PUBLIC IP CHANGED`, `CGNAT likely` | Changes worth knowing about |
| `MONITOR STARTED` / `MONITOR STOPPED`, `Logging started` / `Logging stopped`, `CLEANUP`, `WARNING` | The monitor itself |

Timestamps include the UTC offset, so logs can't be confused across time zones.

## Events and incidents

The programs check every ping and check result against the [event rules](configuration.md#event-rules) in `events.conf`. Every event is written to the day's log and its events log, whatever its severity:

```
[2026-12-04 10:15:02 +1100] EVENT low Packet lost: 8.8.8.8 (Google), 1 ping lost
[2026-12-04 10:15:08 +1100] EVENT medium Consecutive loss: 8.8.8.8 (Google), 4 lost in a row (8s)
[2026-12-04 10:15:10 +1100] EVENT high Dropout: none of the internet targets answered (3 lost in a row)
[2026-12-04 10:16:08 +1100] EVENT critical Extended outage: internet, down for 1m 0s
[2026-12-04 10:16:20 +1100] EVENT END critical Extended outage: internet, answering again (down for 1m 12s)
[2026-12-04 10:16:31 +1100] EVENT END high Dropout: down for 1m 12s, verdict: router to isp
[2026-12-04 10:17:31 +1100] INCIDENT critical Extended outage: 6 events from 10:15:02 to 10:16:31 (1m 29s)
```

Events that belong together make one **incident**, from its first event until a minute after the last one ends, at the worst severity it reached. Low and info events join an open incident but don't start one (a lone lost ping isn't an incident): they wait two minutes, and become the opening steps if something medium or worse follows. Losses on single targets during a dropout are part of the dropout, not events of their own. DNS, TCP, public IP, route and adapter events join an open connection incident, or else start their own; the monitor's own events (clock, disk space, starting and stopping) are logged but make no incident.

A rule's **cooldown** (5 minutes unless the rule sets `cooldown=`) only stops a repeat from being shown again: on the dashboard, in the incident (it's counted on the step instead) and in alerts. It's still logged.

## Cleanup

Cleanup runs at startup, at midnight and every 10 minutes (programs) or every hour (scripts). All three rules work together, and each can be turned off with `0`:

- **Age**: days older than `KEEP_DAYS` are deleted.
- **Size**: if the logs use more than `MAX_LOG_SIZE`, the oldest days go first.
- **Disk space**: if the disk's free space drops below `DISK_MIN_FREE`, the oldest days go first until there's enough space again.

**Today's files are never deleted.** Every deletion is written to the log, so a gap in the history is explained.

## Getting evidence your ISP will accept

- **Use a wired connection.** On Wi-Fi, a wireless problem can look like an ISP problem. (The Windows edition does notice Wi-Fi drops and calls them "Local network", but wired evidence is cleaner.)
- **Make sure its traffic uses the connection you're blaming**: not a VPN, and not a router's backup 4G/5G link, which would keep the pings answered and hide the dropouts.
- **Keep it awake and running.** A sleeping computer isn't monitored. For round-the-clock evidence use an always-on machine: a small server, container or VM with the server edition is ideal.
- **Keep the clock right.** The dashboard warns you if the clock isn't synced.
- **Let it run for a few days** so the pattern is clear.
- **Send the PDF report.** It lists every dropout and where it happened, with the traceroute taken during it, which is what a technician needs. From the scripts, `droptrace collect` gathers the dropouts, traceroutes and matching summaries.
