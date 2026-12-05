# Logs and evidence

## The log files

Each day gets its own files in the log folder ([where](configuration.md#where-files-go)). **Every edition writes the same two**, in exactly the same format, so logs from the scripts and the programs, on any system, read the same and can be mixed: copy a log folder from a Windows PC to a Linux server, or switch from the scripts to a program, and the history carries on.

| File | What's in it |
|---|---|
| `droptrace-YYYY-MM-DD.log` | Start and stop, every missed ping to a target, a summary per target each minute, dropouts, every traceroute, cleanup |
| `droptrace-YYYY-MM-DD.hits.log` | Just the failures: every missed ping, and the traceroutes taken at dropouts and recoveries |

The programs check much more (your router and ISP hops, DNS, TCP, your public IP, verdicts, events), and write that to files of their own beside them:

| File | What's in it |
|---|---|
| `droptrace-YYYY-MM-DD.details.log` | Everything else the programs log, events included |
| `droptrace-YYYY-MM-DD.events.log` | Just the [events](#events-and-incidents) and incidents |
| `droptrace-YYYY-MM-DD.jsonl` | One JSON record per minute and per event, which the dashboard and the PDF use |

The dashboard's log views show the `.log` and `.details.log` together. Finished days are gzipped. Together the files use roughly 1 to 3 MB a day before compression, depending on how many targets and hops are watched. [Log file format](log-format.md) lists every line of the shared files.

A short dropout, in a program's `.log` with the default settings (a ping every second, a 2 s timeout, a dropout after 2 missed in a row; the `MISSED` lines carry on each second until it's back, and are left out here). The scripts write the same lines for their one target, with a 1 s timeout and a dropout after 3 missed:

```
[2026-01-15 21:22:41 +1100] MISSED 8.8.8.8 (Google): no reply within 2s
[2026-01-15 21:22:41 +1100] MISSED 1.1.1.1 (Cloudflare): no reply within 2s
[2026-01-15 21:22:41 +1100] MISSED 9.9.9.9 (Quad9): no reply within 2s
[2026-01-15 21:22:42 +1100] MISSED 8.8.8.8 (Google): no reply within 2s
[2026-01-15 21:22:42 +1100] MISSED 1.1.1.1 (Cloudflare): no reply within 2s
[2026-01-15 21:22:42 +1100] MISSED 9.9.9.9 (Quad9): no reply within 2s
[2026-01-15 21:22:42 +1100] *** DROPOUT DETECTED *** (first missed ping at 21:22:41)
[2026-01-15 21:22:42 +1100] TRACEROUTE (dropout) to 8.8.8.8, 20 hops max: stopped after hop 1 (192.168.1.1)
     1  192.168.1.1      0.5 ms
     2  *
[2026-01-15 21:22:49 +1100] *** CONNECTION RESTORED *** (down for 8s)
[2026-01-15 21:23:00 +1100] SUMMARY 21:22 8.8.8.8 (Google) - sent 60, replies 52, lost 8 (13.3%), rtt min/avg/max 9.8/14.2/31.5 ms, jitter 1.2 ms
```

And what the programs add in `.details.log`:

```
[2026-01-15 21:22:42 +1100] *** DROPOUT DETECTED *** (first missed ping at 21:22:41; none of the internet targets answered)
[2026-01-15 21:22:49 +1100] *** CONNECTION RESTORED *** (down for 8s)
[2026-01-15 21:22:49 +1100] VERDICT Your router (192.168.1.1) kept answering, but the first ISP hop (hop 2, 100.66.12.1) didn't. The break was most likely between your premises and the ISP: usually the NBN connection, the line, or the ISP's access equipment. (evidence: router 192.168.1.1 8/8, hop 2 100.66.12.1 0/8, hop 3 203.0.113.1 0/8, TCP 0/4 worked, replies counted over 8s)
[2026-01-15 21:23:00 +1100] SUMMARY 21:22 internet (+8s with no target answering) - sent 156, replies 152, lost 4 (2.6%), rtt min/avg/max 9.8/14.2/31.5 ms, jitter 1.2 ms
```

(Traceroutes run alongside the pings, so one is written when it finishes and can appear a line or two after things that happened while it ran. The timestamps are always accurate.)

Lines in `.details.log`:

| Line | When |
|---|---|
| `SUMMARY` | Every minute: the internet as a whole, IPv6, your router and each hop |
| `MISSED` | Your router didn't reply within `PING_TIMEOUT` |
| `TARGET DOWN` / `TARGET UP` | One target stopped answering while the others were fine |
| `*** DROPOUT DETECTED ***` / `*** CONNECTION RESTORED ***`, `VERDICT` | A dropout, with where it happened |
| `*** IPV6 DROPOUT DETECTED ***` / `*** IPV6 RESTORED ***` | Every IPv6 target stopped answering |
| `*** GATEWAY DOWN ***` / `GATEWAY UP` | Your router stopped answering |
| `*** DEGRADED ***` / `DEGRADED END` | An internet quality rule (loss, latency or jitter) was active |
| `EVENT`, `EVENT END`, `INCIDENT` | An [event rule](configuration.md#event-rules) fired or stopped, and an incident closed (also in the events log) |
| `*** DNS OUTAGE ***`, `*** SYSTEM DNS FAILING ***`, `*** TCP FAILING ***` | DNS or TCP problems, and `ENDED` when they end |
| `*** WIFI DISCONNECTED ***` / `WIFI CONNECTED`, `*** ADAPTER DOWN ***` / `ADAPTER UP` | Windows: the Wi-Fi or adapter carrying the internet dropped |
| `SYSTEM SLEEP` / `SYSTEM RESUMED` | Windows: the computer slept; that time isn't counted as up or down |
| `ROUTE CHANGED`, `PUBLIC IP CHANGED`, `CGNAT likely` | Changes worth knowing about |
| `MONITOR STARTED` / `MONITOR STOPPED`, `BASELINE`, `WARNING`, `NOTE` | The monitor itself |
| `WEB LOGIN` | Someone signed in to the web page (once per address an hour, and again after a wrong login) |
| `WEB LOGIN FAILED` | A wrong login to the web page, and whether the user name or the password was wrong (neither is logged) |
| `WEB LOGIN LOCKED OUT` | An address got the web page's login wrong too many times |

Timestamps include the UTC offset, so logs can't be confused across time zones.

## Events and incidents

The programs check every ping and check result against the [event rules](configuration.md#event-rules) in `events.conf`. Every event is written to the day's log and its events log, whatever its severity:

```
[2026-12-04 10:15:02 +1100] EVENT low Packet lost: 8.8.8.8 (Google), 1 ping lost
[2026-12-04 10:15:08 +1100] EVENT medium Consecutive loss: 8.8.8.8 (Google), 4 lost in a row (8s)
[2026-12-04 10:15:10 +1100] EVENT high Dropout: none of the internet targets answered (2 lost in a row)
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

With [profiles](configuration.md#profiles), cleanup covers all of them: each keeps to its own `KEEP_DAYS`, and the active profile's `MAX_LOG_SIZE` and `DISK_MIN_FREE` count every profile's logs together, oldest day first. A day deleted from another profile is noted in the active one's `.details.log`.

## Getting evidence your ISP will accept

- **Use a wired connection.** On Wi-Fi, a wireless problem can look like an ISP problem. (The Windows edition does notice Wi-Fi drops and calls them "Local network", but wired evidence is cleaner.)
- **Make sure its traffic uses the connection you're blaming**: not a VPN, and not a router's backup 4G/5G link, which would keep the pings answered and hide the dropouts.
- **Keep it awake and running.** A sleeping computer isn't monitored. For round-the-clock evidence use an always-on machine: a small server, container or VM with the server edition is ideal.
- **Keep the clock right.** The dashboard warns you if the clock isn't synced.
- **Let it run for a few days** so the pattern is clear.
- **Send the PDF report.** It lists every dropout and where it happened, with the traceroute taken during it, which is what a technician needs. From the scripts, `droptrace collect` gathers the dropouts, traceroutes and matching summaries.
