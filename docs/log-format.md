# Log files

DropTrace writes three logs a day in `LOG_DIR`. Past days are compressed (`.gz`).

| File | What's in it | Share it? |
|---|---|---|
| `droptrace-YYYY-MM-DD.log` | **The raw log**: everything DropTrace measured, line by line. This is the evidence. | Yes |
| `droptrace-YYYY-MM-DD.events.log` | What was concluded from the measurements: events, incidents and verdicts | If you like |
| `droptrace-YYYY-MM-DD.system.log` | DropTrace's own operations: starts and stops, settings changes, updates (automatic ones too) and update checks, cleanup, warnings, web page sign-ins and profile changes | No |

Beside them, `diagnostics.json` holds the Diagnostics tab's entries: your own account of what you tried and what was going on, in format 2 (format 1, from v0.9.0-beta and earlier, is read too; a newer one is refused and never written over). Each entry has its `layout`: 2 has the steps tried in `tried`, a device and an event each; an entry with no `layout`, or 1, is from v0.9.0-beta or earlier and stays as it was until you upgrade it, and the `diagnostics` folder their photos, each a JPEG named by its SHA-256 (`<sha256>.jpg`). The exports carry the file whole, and the evidence ZIP and the Viewer export the photos (`logs/diagnostics/`). `compare` is true on an entry ticked to show what was measured before and since it; the figures are worked out from the raw log each time, never stored.

This page describes the raw log, which is log format 3. Every line in it states what was measured, never a guess at why (a `DIAGNOSTICS` line says only that your own Diagnostics entries changed). The exports (the evidence ZIP, the Viewer export and the AI analysis export) carry the raw and events logs but never the system log. [Logs and evidence](logs.md) describes the events and system logs.

## Lines

Every line starts with the time in brackets, with its UTC offset, then what kind of line it is. A traceroute's hops follow on lines indented by four spaces.

```
[2026-12-08 21:22:41 +1100] KIND details
```

Reply times are milliseconds with one decimal place (`12.4`). Durations are `42s`, `3m 12s`, `2h 5m` or `1d 4h`. Lines are written in the order things finish, so a line can carry an earlier time than the one before it: a `PING` line has the time its round was sent (up to `PING_TIMEOUT` earlier), and a `TRACEROUTE`, `DNS`, `TCP`, `TLS` or `MTU` line the time it started. A line goes in its own day's file; once that day's files are compressed (5 minutes after midnight), a late line for it goes in today's file, with its own time.

A short dropout, with the default settings:

```
[2026-12-08 21:00:00 +1100] DROPTRACE log format 3; DropTrace v0.4.0-beta (cli); host office-pc; time zone Australia/Sydney (AEDT)
[2026-12-08 21:00:00 +1100] START DropTrace v0.4.0-beta (cli), log format 3
[2026-12-08 21:00:00 +1100] SETTINGS targets 8.8.8.8 (Google), 1.1.1.1 (Cloudflare), 9.9.9.9 (Quad9); IPv6 off; ping every 1s, timeout 2s; router auto; LAN off; hops auto; traceroute every 300s, 20 hops max; DNS every 30s: google.com via system, google.com via 1.1.1.1; TCP every 30s: 1.1.1.1:443, 8.8.8.8:443; TLS every 30s: 1.1.1.1:443, 8.8.8.8:443; path MTU every 3600s to 8.8.8.8; public IP every 300s; interface any; dropout after 3 rounds
[2026-12-08 21:00:00 +1100] ROUTER 192.168.1.1
[2026-12-08 21:00:00 +1100] CLOCK synchronised
[2026-12-08 21:22:40 +1100] PING 8.8.8.8 12.1 | 1.1.1.1 9.9 | 9.9.9.9 10.8 | router 192.168.1.1 0.4 | hop2 100.66.12.1 8.2 | hop3 203.0.113.1 9.0
[2026-12-08 21:22:41 +1100] PING 8.8.8.8 * | 1.1.1.1 * | 9.9.9.9 * | router 192.168.1.1 0.5 | hop2 100.66.12.1 * | hop3 203.0.113.1 *
[2026-12-08 21:22:42 +1100] PING 8.8.8.8 * | 1.1.1.1 * | 9.9.9.9 * | router 192.168.1.1 0.4 | hop2 100.66.12.1 * | hop3 203.0.113.1 *
[2026-12-08 21:22:43 +1100] PING 8.8.8.8 * | 1.1.1.1 * | 9.9.9.9 * | router 192.168.1.1 0.5 | hop2 100.66.12.1 * | hop3 203.0.113.1 *
[2026-12-08 21:22:43 +1100] *** DROPOUT DETECTED *** no internet target answered 3 rounds in a row (since 21:22:41); traceroute to 8.8.8.8 and TCP checks every 2s started
[2026-12-08 21:22:43 +1100] TRACEROUTE (dropout) to 8.8.8.8, 20 hops max: stopped after hop 1 (192.168.1.1)
     1  192.168.1.1      0.5 ms
     2  *
[2026-12-08 21:22:43 +1100] TCP (dropout) 1.1.1.1:443 failed (timed out) | 8.8.8.8:443 failed (timed out)
[2026-12-08 21:22:49 +1100] PING 8.8.8.8 13.0 | 1.1.1.1 10.2 | 9.9.9.9 * | router 192.168.1.1 0.4 | hop2 100.66.12.1 8.4 | hop3 203.0.113.1 9.1
[2026-12-08 21:22:49 +1100] *** CONNECTION RESTORED *** 8.8.8.8 and 1.1.1.1 answered again; traceroute to 8.8.8.8, DNS lookups and public IP check started, TCP checks every 2s stopped
[2026-12-08 21:22:49 +1100] PUBLIC IP 203.0.113.7
```

(The `PING` lines for the seconds between are left out here.)

## Every line

| Line | When | What it says |
|---|---|---|
| `DROPTRACE` | The first line of each file, and before each `START` in a file that already has lines (so each run of the monitor says which computer recorded it: after a move to another computer, one day can name two) | The log format, the DropTrace version and edition that started the file (`server` for the installed monitor, `cli` for `droptrace run`, `gui` for the desktop app in user mode, `scripts`), the computer's name and its time zone |
| `START` | The monitor started | The version and edition, and the log format of the lines after it (after an update, one day's file can hold lines from two versions) |
| `SETTINGS` | After `START`, and after the `DROPTRACE` line of each new day, so each day's file stands alone | The settings that shape the measuring: the targets with their labels; the IPv6 targets, or `IPv6 off` when they aren't pinged; `PING_EVERY` and `PING_TIMEOUT`; `GATEWAY` (`router`); `LAN_ADDRESSES` with their labels (`LAN`, or `LAN off` when there are none); `HOP_COUNT` (`hops`); `TRACE_EVERY` and `TRACE_MAX_HOPS`; each DNS lookup, TCP check and TLS check and how often they run; the path MTU test (`path MTU every 3600s to 8.8.8.8`, or `off`); the public IP check; `INTERFACE` (`any` when it's empty); and how many rounds in a row with no target answering make a dropout (`EVENT_DROPOUT`) |
| `STOP` | The monitor stopped | How long it ran. A `START` with no `STOP` before it means the monitor was killed or the computer lost power |
| `PING` | Every round (`PING_EVERY`) | Each probe's reply: the targets first, then your router (`router`), each of `LAN_ADDRESSES` (`lan`; one that's also the router or a watched hop is pinged only as that) and the hops being watched. `hop2` is the address that was hop 2 in the last traceroute, pinged directly. Each reply is a time, or `*` (no reply within `PING_TIMEOUT`), `!unreachable` (a router said the target can't be reached), `!expired` (a router said the ping's hop limit ran out) or `!notsent` (the operating system didn't send it, for example with no network connection) |
| `TRACEROUTE` | At startup, every `TRACE_EVERY`, when a dropout is detected and when it ends, and to your public IP when it's first seen or changes | Why it ran (`startup`, `scheduled`, `dropout`, `restored` or `public IP`), where to, and how it ended (`reached the target`, `stopped after hop N (IP)` or `no hop answered`), then each hop: its number, IP and reply time, `*` when it didn't answer, and `!unreachable` when it said the target can't be reached |
| `DNS` | Every `DNS_EVERY`, and once when a dropout ends | Each lookup (`name via server`; `system` is this computer's own DNS server, asked directly): its time, or `failed (why)` |
| `TCP` | Every `TCP_EVERY`, and every 2 seconds during a dropout (`TCP (dropout)`). Each line is stamped when its checks started; a set can take up to 5 seconds, so the last of a dropout's can come after `CONNECTION RESTORED` | Each connection (`host:port`): its time, or `failed (why)` |
| `TLS` | Every `TLS_EVERY` | Each check (`host:port`): how long the connection took to open and then the TLS handshake, the certificate checked as a browser does (`connect 9.8, handshake 24.1`); or the connection opened but the handshake failed (`connect 9.8, handshake failed (timed out)`, `(connection reset)`, `(certificate not trusted)`, `(certificate for another name)`, `(certificate expired or not yet valid)`); or `failed (why)` when the connection didn't open |
| `MTU` | Shortly after the start, then every `MTU_EVERY`; put off while a dropout lasts | A path MTU test to the first target: IPv4 pings with don't-fragment set, from 1500 bytes down to 576, each size counted as the whole packet (the ping's data plus 28 bytes of headers), as an MTU is. The largest that got through, and what happened to the next size up: `1500 bytes got through (the most tried)`; `1492 bytes got through; 1493 refused by 100.66.12.1 (next-hop MTU 1492)` (a router said it was too big, with the size its next hop takes, when it gave one); `refused by this computer (too big for its adapter)`; or `got no reply`. `failed (no reply at 576 bytes)` when even the smallest got no reply |
| `PUBLIC IP` | Every `PUBLIC_IP_EVERY`, and straight after `CONNECTION RESTORED` (the regular checks then count from that one) | The public IPv4 address the connection uses, or `failed (why)` |
| `ROUTER` | When the router (the default gateway) is first found, and when its address changes | Its address, and the one before it |
| `CLOCK` | At the start, and when it changes | Whether the system clock is synchronised, and why not when it isn't |
| `SLEEP` / `RESUME` | Windows: the computer went to sleep and woke up | How long it slept. A round written between the two ran as the computer went to sleep or woke up. On Linux a sleep is only a gap between `PING` lines |
| `ADAPTER` / `WIFI` | Windows and Linux: the adapter carrying the internet went down or came back, its Wi-Fi connected or disconnected, or the Wi-Fi signal changed | The adapter's name, and the signal quality as a percentage. The Wi-Fi network's name isn't in the raw log |
| `ADAPTER` (health) | Windows and Linux, with `ADAPTER_HEALTH` on: a wired network card's link speed at the start and when it changes (`link 1000 Mbps full duplex (was 100 Mbps half duplex)`; Linux only says the duplex); the errors it counted, checked each minute and written when there were any (`errors in 60s: 12 receive (3 CRC), 0 send`; the CRC count is Linux only); and on Linux, its link dropping and coming back between two 3-second looks (`link dropped 2 times between checks`), from the system's count of link changes | The adapter's name and what it counted. Virtual adapters (in a container, say) have no link speed |
| `TRAFFIC` | Windows and Linux, with `TRAFFIC` on: every 10 seconds, for the adapter carrying the internet (stamped at the end of the 10 seconds) | The adapter, its average traffic in and out in Mbps over the 10 seconds, and the most in and the most out in any one second (`in 1.20 out 18.40 Mbps, busiest second in 3.10 out 41.00`). All of the computer's traffic through the adapter is counted, DropTrace's own included |
| `ADDRESS` | Windows and Linux, with `ADDRESS_CHANGES` on: the adapter's addresses at the start and when they change (held for two 3-second looks in a row, while the adapter is up) | The adapter, and its IPv4 addresses (`IPv4 192.168.1.40/24 (was 192.168.1.23/24)`) or the /64 prefixes of its global IPv6 addresses (`IPv6 prefix 2001:db8:1:5600::/64`; temporary addresses share their prefix). `none` when it has none; an IPv6 prefix only once there is one |
| `SPEEDTEST` | A speed test finished (stamped when it started), or a scheduled one gave no result (stamped when it was given up on) | The kind of test (`quick`, `full`, or `standard` for Ookla's), the time it was scheduled for when nobody asked for it (`quick test (scheduled 19:30)`), download and upload speeds (`capped` when the test stopped at its data limit before the speed settled), latency idle and under load (`?` when it wasn't measured: a test too quick to sample it), the data it used, how long it took (`took 23s`), the jitter and packet loss where the provider measured them (Ookla), the connection, the provider and its server (`server Cloudflare SYD`, `server LibreSpeed speed.example.com`, `server Ookla Example Hosting, Sydney (12345)`: the provider is one word, then the server), and Ookla's result page (`result https://www.speedtest.net/result/c/…`). With no result: `scheduled 19:30 not run: …` when it waited too long to start, `scheduled 19:30 not finished: …` when it started, and why |
| `DIAGNOSTICS` | An entry in the Diagnostics tab was added, edited, upgraded to the current layout or deleted | Which entry (`added entry 3`), where the change was made (`from the desktop app`, `from the web page` or `from the command line`), and after an add, an edit or an upgrade the SHA-256 of each photo the entry then has (`; photos sha256 9f86…, 6030…`), so a photo in an export can be matched to the log. The entry itself (the steps tried, the conditions, the notes, the captions) is in `diagnostics.json`, never in the raw log: the line shows only that the person's own record was changed, and when |
| `*** DROPOUT DETECTED ***` | No internet target answered for `EVENT_DROPOUT` rounds in a row. After the computer wakes, or after no rounds ran for 30 seconds or more, rounds aren't counted until a target answers, for up to a minute; a dropout going on before it has ended (with no `CONNECTION RESTORED`), and still down after it is a new one | When the first of those rounds was, and what DropTrace started measuring because of it |
| `*** CONNECTION RESTORED ***` | A target answered again after a dropout. There's none when the monitor stopped or paused first | Which targets answered, and what DropTrace started and stopped measuring |

The raw log never holds the Wi-Fi network's name (no log does), web page sign-ins, or anything else about DropTrace itself: those go in the system log.

## Log format versions

Logs are never rewritten: they're the evidence. Each file's `DROPTRACE` line, and each `START` line, says which format the lines after it use. Before v1.0 the format can change from one version to the next.

| Format | Written by |
|---|---|
| 1 | The first test release (withdrawn) |
| 2 | The test releases before v0.4.0-beta (withdrawn) and the old scripts: `MONITOR STARTED`, `MISSED`, `SUMMARY` and others, with a `.hits.log` beside it ([described here](https://github.com/PaulTizzone/droptrace/blob/eabcdb50aa52a58fc44ce6694b8b81278e91c529/docs/log-format.md)) |
| 3 | v0.4.0-beta and later. v0.7.1-beta added the `DIAGNOSTICS` line, which earlier versions skip; v0.10.0-beta added its `upgraded`. v0.11.0-beta added a scheduled speed test's `SPEEDTEST` lines, which earlier versions skip |
