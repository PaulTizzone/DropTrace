# Logs and evidence

## The log files

Each day gets its own files in the log folder ([where](configuration.md#where-files-go)):

| File | What's in it |
|---|---|
| `droptrace-YYYY-MM-DD.log` | **The raw log**: every ping round, traceroute and check, and when a dropout started and ended. This is the evidence, and it holds nothing else |
| `droptrace-YYYY-MM-DD.events.log` | What was concluded from it: the [events](#events-and-incidents) and incidents, verdicts, and the changes worth knowing about |
| `droptrace-YYYY-MM-DD.system.log` | DropTrace's own operations: starts and stops, settings changes, updates, the baseline, cleanup, warnings, web page sign-ins |

The dashboard's Logs tab shows the three logs together. Finished days are gzipped. With the default settings (a ping every second) the raw log is about 10 to 15 MB a day, depending on how many targets and hops are watched, and about 1 MB once compressed: around 100 MB for the 90 days `KEEP_DAYS` keeps. [Log file format](log-format.md) lists every line of the raw log, with an example of a dropout.

What the events log adds for that dropout:

```
[2026-12-08 21:22:43 +1100] EVENT high Dropout: none of the internet targets answered (3 lost in a row)
[2026-12-08 21:22:49 +1100] VERDICT internet dropout from 21:22:41, down for 8s: Your router (192.168.1.1) kept answering, but the ISP's first hop (hop 2, 100.66.12.1) answered 0 of 8 pings. The pings appear to have stopped between your premises and that hop. (evidence: router 192.168.1.1 8/8, hop 2 100.66.12.1 0/8, hop 3 203.0.113.1 0/8, internet targets 0/24, TCP 0/3 worked, replies counted over 8s)
[2026-12-08 21:22:49 +1100] EVENT END high Dropout: down for 8s, pings stopped: router to isp
```

Lines in the events log:

| Line | When |
|---|---|
| `EVENT`, `EVENT END`, `INCIDENT` | An [event rule](configuration.md#event-rules) fired or stopped, and an incident closed |
| `VERDICT` | A dropout ended: how long it lasted, where the pings stopped, and the replies it's based on |
| `TARGET DOWN` / `TARGET UP` | One target stopped answering while the others were fine |
| `*** IPV6 DROPOUT DETECTED ***` / `*** IPV6 RESTORED ***` | Every IPv6 target stopped answering |
| `*** GATEWAY DOWN ***` / `GATEWAY UP` | Your router stopped answering |
| `*** DEGRADED ***` / `DEGRADED END` | An internet quality rule (loss, latency or jitter) was active |
| `*** DNS OUTAGE ***`, `*** SYSTEM DNS FAILING ***`, `*** TCP FAILING ***`, `*** TLS FAILING ***` | DNS, TCP or TLS problems, and `ENDED` when they end. `TLS FAILING` is connections opening but no TLS handshake completing |
| `ROUTE CHANGED`, `PUBLIC IP CHANGED`, `PATH MTU CHANGED`, `CGNAT` / `NO CGNAT` (from the trace to your public IP) | Changes worth knowing about |
| `Network back after waking up` | A target answered after the computer woke up |
| `(monitoring paused while it was down)` | On the `VERDICT` line and others: the computer slept, or no pings ran for 30 seconds or more, with a dropout or another problem going on. It ends at the last ping before the pause, which isn't counted as up or down; still down up to a minute after it is a new dropout |
| `LOG ENDS` | The raw log ends with no `STOP` line (the monitor was killed, or the computer lost power): what was still going ends there |
| `ANALYSER` | The monitor started: the analyser's version, and the day it read the raw log back from |
| `ALERT sent` / `ALERT failed` | An alert or a digest went through an alert channel, or couldn't (with when it tries again): `ALERT sent (channel 2, Phone): …`, naming the channel by its number and name, never its address |

The events log is written by the analyser, which reads the raw log as the monitor writes it (within about a second) and concludes from that alone. When the monitor starts, the analyser reads the log back first, so a dropout or incident that was going on carries on; what the last run concluded isn't written or alerted again.

The dashboard, reports and exports are worked out from the raw log by the same analyser, a day at a time (each after reading the day before, so a dropout across midnight is whole), so they agree with the events log. What it works out for finished days is kept: by the monitor in memory, and by the desktop app, the CLI and the [Viewer](viewer.md) in your own cache folder (`~/.cache/droptrace/analysis` on Linux, `~/Library/Caches/droptrace/analysis` on macOS, `%LOCALAPPDATA%\droptrace\analysis` on Windows), deleted after 60 days unused. It isn't evidence, and deleting it does no harm.

Lines in the system log:

| Line | When |
|---|---|
| `MONITOR STARTED` / `MONITOR STOPPED` | The monitor itself |
| `SETTINGS CHANGED` | The monitor started with different settings from the last time: each one that changed, from what to what (or that it was set or removed, for one with no default, like an alert channel's), and how it was changed (the desktop app's Settings page, `droptrace set` or the installer, and by whom), that DropTrace's version changed (for a setting new in it, or no longer one), or that it wasn't saved through DropTrace (the files were edited or replaced, or Docker's environment changed). A secret (an alert channel's URL, token or password, the web page's password) only says set, changed or cleared, never its value. A `LOG_DIR` change saved through DropTrace is in both folders' system logs |
| `UPDATED` | The monitor started on a different version of DropTrace, and how it was installed when that's known (the desktop app's Install update, `droptrace update` or the installer, by whom and when, or "automatically") |
| `REINSTALLED` | The monitor started again after an update installed the same version again (`droptrace update --reinstall`) |
| `UPDATE CHECK` | The desktop app, `droptrace update` or the service checked for updates (automatically or because you asked) and what it found: a newer version, whether it's a security update, or that this couldn't be checked. With `UPDATE_CHECK` off, nothing checks by itself |
| `SECURITY UPDATE` | A newer release fixes a security issue, and what it is. Logged and alerted once for each such release (`EVENT_SECURITY_UPDATE`) |
| `UPDATE STARTED` | An update was started, and to which version: from the desktop app's Install update, with `droptrace update`, or automatically ([Automatic updates](automatic-updates.md)) |
| `UPDATE WAITING` | An automatic update is due but waits, and for what: an open incident, a speed test or a baseline measurement to end, or a monitor someone stopped. Logged once for each reason |
| `UPDATE HELD` | An automatic update won't be installed by itself, and why: the release changes a file format it can't upgrade from, or its `release.json` can't be checked. Logged and alerted once for each release (`EVENT_UPDATE_HELD`) |
| `UPDATE CANCELLED` | The administrator prompt for an update (UAC or the password prompt) was cancelled, so nothing was changed |
| `UPDATE FAILED` | An update didn't install, or an automatic one left the monitor not recording, and why: the download failed, it didn't pass its check against the release's signed `SHA256SUMS`, the downloaded program wouldn't run, or the installer didn't start or stopped. An update whose installer ran but didn't install is noted when the monitor next starts ("DropTrace started again on" the old version) |
| `BASELINE`, `WARNING`, `NOTE` | Measuring the baseline, and anything that needs your attention |
| `CLEANUP` | A day's logs were deleted, and why |
| `NETWORK` | Only in logs from v0.8.0-beta and earlier: the network a [profile](configuration.md#profiles) recognised, by its router (with the router's MAC address and the Wi-Fi name) |
| `PROFILES` | A profile was made, renamed, deleted or monitored from the web page, by whom and from where (in the monitored profile's system log; for Monitor, before the service restarts on the other) |
| `WEB LOGIN` | Someone signed in to the web page, and with two-step sign-in, how: the authenticator app, or a recovery code and how many are left. Prometheus signing in to `/metrics`, which it does with every scrape, is logged once per address an hour, and again after a wrong login |
| `WEB LOGIN FAILED` | A wrong login to the web page, and whether the user name, the password or two-step sign-in's code was wrong, or a code was used twice (none of them is logged) |
| `WEB LOGIN LOCKED OUT` | An address got the web page's login wrong too many times |

For example, after a change in the desktop app's Settings page:

```
[2026-12-11 14:05:12 +1100] MONITOR STARTED (DropTrace v0.5.0-beta, server)
[2026-12-11 14:05:12 +1100] SETTINGS CHANGED since the last start (saved from the desktop app's Settings page by paul at 2026-12-11 14:04):
  KEEP_DAYS: 90 → 60
  ALERT_1_URL: set (a secret: not shown)
```

Timestamps include the UTC offset, so logs can't be confused across time zones.

## Events and incidents

The programs check every ping and check result against the [event rules](configuration.md#event-rules) in `events.conf`. Every event is written to the day's events log, whatever its severity:

```
[2026-12-04 10:15:02 +1100] EVENT low Packet lost: 8.8.8.8 (Google), 1 ping lost
[2026-12-04 10:15:08 +1100] EVENT medium Consecutive loss: 8.8.8.8 (Google), 4 lost in a row (8s)
[2026-12-04 10:15:10 +1100] EVENT high Dropout: none of the internet targets answered (3 lost in a row)
[2026-12-04 10:16:08 +1100] EVENT critical Extended outage: internet, down for 1m 0s
[2026-12-04 10:16:20 +1100] EVENT END critical Extended outage: internet, answering again (down for 1m 12s)
[2026-12-04 10:16:31 +1100] EVENT END high Dropout: down for 1m 12s, pings stopped: router to isp
[2026-12-04 10:17:31 +1100] INCIDENT critical Extended outage: 6 events from 10:15:02 to 10:16:31 (1m 29s)
```

Events that belong together make one **incident**, from its first event until a minute after the last one ends, at the worst severity it reached. Rounds every target missed, but too few in a row to be a dropout (3, unless you change `EVENT_DROPOUT`), are packet loss, not time down. Low and info events join an open incident but don't start one (a lone lost ping isn't an incident): they wait two minutes, and become the opening steps if something medium or worse follows. Losses on single targets during a dropout are part of the dropout, not events of their own. DNS, TCP, public IP, route and adapter events join an open connection incident, or else start their own; the monitor's own events (clock, disk space, starting and stopping) are logged but make no incident.

A rule's **cooldown** (5 minutes unless the rule sets `cooldown=`) only stops a repeat from being shown again: on the dashboard, in the incident (it's counted on the step instead) and in alerts. It's still logged.

## Cleanup

Cleanup runs at startup, at midnight and every 10 minutes. All three rules work together, and each can be turned off with `0`:

- **Age**: days older than `KEEP_DAYS` are deleted.
- **Size**: if the logs use more than `MAX_LOG_SIZE`, the oldest days go first.
- **Disk space**: if the disk's free space drops below `DISK_MIN_FREE`, the oldest days go first until there's enough space again.

**Today's files are never deleted.** Every deletion is written to the system log, so a gap in the history is explained.

With [profiles](configuration.md#profiles), cleanup covers all of them: each keeps to its own `KEEP_DAYS`, and the active profile's `MAX_LOG_SIZE` and `DISK_MIN_FREE` count every profile's logs together, oldest day first. A day deleted from another profile is noted in the active one's system log.

## Getting evidence your ISP will accept

- **Use a wired connection.** On Wi-Fi, a wireless problem can look like an ISP problem. (DropTrace notices Wi-Fi drops on Windows and Linux and calls them "Local network", but wired evidence is cleaner.)
- **Make sure its traffic uses the connection you're blaming**: not a VPN, and not a router's backup 4G/5G link, which would keep the pings answered and hide the dropouts.
- **Keep it awake and running.** A sleeping computer isn't monitored, and its sleep isn't counted as up or down. For round-the-clock evidence use an always-on machine: a small server, container or VM with the server edition is ideal.
- **Keep the clock right.** The dashboard warns you if the clock isn't synced.
- **Let it run for a few days** so the pattern is clear.
- **Send the PDF report.** It lists every dropout and where the pings stopped, with the traceroute taken during it, which is what a technician needs.
