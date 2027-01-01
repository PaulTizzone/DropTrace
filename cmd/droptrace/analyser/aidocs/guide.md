# DropTrace data for an AI's analysis

**Read this first.** The person who gave you this ZIP wants a second opinion on their internet connection. DropTrace, a program on their computer, measured the connection and wrote these files. This guide says what each file holds and how it was measured, and which parts are **measurements**, which are **calculated** from them, and which are **DropTrace's own conclusions**, with the **assumptions** behind them, so you can tell them apart and draw your own conclusions.

## This export

| | |
|---|---|
| Period | {{.Period}} |
| Time zone | {{.Zone}} |
| Made | {{.Made}}, by DropTrace {{.Version}} |
| Monitored from | the computer named `{{.Host}}`{{if .Profile}}, DropTrace profile `{{.Profile}}`{{end}} |
| Internet provider | {{if .ISP}}{{.ISP}} (as the person typed it){{else}}not given{{end}} |
| Connection type | {{if .Connection}}{{.Connection}} (as the person typed it){{else}}not given{{end}} |
| This computer's link | {{.Link}} |
| Internet targets | {{.Targets}} |

Left out on purpose: the account holder's name and service number, passwords and the webhook address, and DropTrace's system log (its own operations, such as sign-ins and updates). Kept as measured: public IP addresses, the router's and the route's addresses, and the computer's name.
{{range .Unread}}
Not in this data: {{.}}
{{end}}
## How to work through it

1. Start with `report.json` (`method`, `totals`, `bars`, `gaps`) and `summary.txt` for the overview.
2. `tables/minutes.csv` has one row per minute: the easiest way to see patterns over time.
3. The events logs, `tables/events.csv` and `tables/incidents.csv` list what DropTrace found, with times.
4. The raw logs (`logs/droptrace-YYYY-MM-DD.log`) are the evidence: every ping round, check and traceroute, about a line a second, megabytes a day. If you can run code, read them with code rather than whole, and look closely around the times that matter.
5. Say which kind of information (below) each point rests on, with its times and numbers.
6. Say what the data can't show. Don't state a cause as fact: the measurements show when, and where along the path, replies stopped, not why. If you suggest a likely cause, say it's your inference and what it rests on.

## Measurements, calculations, conclusions and assumptions

### 1. Measured

In the raw logs, one measurement per line, with the time it was made (see `docs/log-format.md` for every kind of line):

- `PING`: one round. Each internet target's reply time in milliseconds, or `*` for no reply within the timeout ({{.Timeout}}), or `!unreachable`, `!expired` or `!notsent`; then the router (`router`) and the route's first hops (`hop2`, `hop3`, …), each with its address. A round every {{.Every}}.
- `TRACEROUTE`, `DNS`, `TCP`, `PUBLIC IP`, `ROUTER`, `CLOCK`, `SLEEP` and `RESUME`, `ADAPTER` and `WIFI`, `SPEEDTEST`.
- `DROPTRACE`, `START`, `SETTINGS` and `STOP` say what was measured, how, and when the monitor ran.

Two kinds of raw log line aren't measurements: `*** DROPOUT DETECTED ***` and `*** CONNECTION RESTORED ***` are DropTrace's rule firing (every internet target missing {{.DropAfter}}, then the first reply). They start and stop the extra checks DropTrace makes during a dropout. The `PING` lines around them are the measurements. A `DIAGNOSTICS` line isn't a measurement either: it says only that the person added, edited, upgraded (to a newer layout) or deleted one of their own Diagnostics entries (part 5), and when.

Also measured: `data/baseline.json` (the connection's normal latency and jitter, measured while it was healthy) and the speed tests (`data/speedtests.json`, `tables/speedtests.csv`). Cloudflare's and LibreSpeed's speed tests are DropTrace's own measurements; Ookla's are what Ookla's Speedtest CLI reported.

### 2. Calculated from the measurements

Arithmetic on the measurements, no judgement: `report.json`'s `totals`, `bars`, `series`, `probes` and `probe_series`, and `tables/minutes.csv`.

- Uptime is the time monitored, less the time in dropouts, as a share of the time monitored (minutes with data).
- Latency is the average reply time across the internet targets. Jitter is the average difference between one reply time and the next, for each target, averaged across them.
- `totals.avg_loss` is packet loss outside dropouts: a dropout is counted as downtime, not loss, and a round every target missed that didn't become a dropout is loss. Each probe's own loss (`probes`) includes dropouts.

### 3. DropTrace's conclusions

Made by fixed rules from the measurements. Check them against the measurements rather than taking them as given.

- **Dropouts**: every internet target missing {{.DropAfter}}; a dropout ends at the first reply.
- **Where the pings stopped** (`VERDICT` lines in the events logs; `location`, `verdict` and `evidence` in the tables; `layer` in `report.json`'s events): placed by which probes kept answering during the dropout, counting only hops that had been answering reliably in the 10 minutes before. The first public address, or one in 100.64.0.0/10, is taken as the ISP's first hop, and every hop after it as the ISP's.
{{range .Layers}}  - `{{.Key}}`, {{.Name}}: {{.Text}}
{{end}}  - Note: {{.PingNote}}
- **Events and incidents** (`EVENT`, `EVENT END` and `INCIDENT` lines, severities info, low, medium, high and critical): the rules in `config/events.conf`. An incident groups events close together and takes the highest severity among them.
- **Degraded** periods: an internet quality rule (loss, latency or jitter over its limit) was active. The latency and jitter limits are {{.Limits}}; `report.json`'s `thresholds` has the numbers, and `config/droptrace.conf` the settings (`LATENCY_HIGH`, `LATENCY_SEVERE`, `JITTER_HIGH`).
- **CGNAT** (`CGNAT` and `NO CGNAT` lines): from a traceroute to the public IP. A VPN or a proxy in front of the IP service looks the same.
- `report.json`'s `facts` list each dropout and event with only what was measured during it. The numbers are measurements; that an event happened is DropTrace's finding.

### 4. Assumptions and limits

- **One place.** Everything was measured from this one computer. Its own adapter, Wi-Fi, sleep and load, a VPN or a second internet connection all change what it sees. `ADAPTER`, `WIFI`, `SLEEP` and `RESUME` lines show some of these.
- **Pings stand in for the internet.** All the targets failing at once is taken as the internet being down. Something only some traffic uses could fail without the pings showing it, and the other way round.
- **Hops.** Routers answer pings to themselves at low priority, and some don't answer at all: loss at one hop while the hops after it answer isn't loss on the path. The router is the default route's gateway, and the hops come from a traceroute; their addresses can change (`ROUTER` lines, route changes in the events logs).
- **Time.** Times come from this computer's clock; `CLOCK` lines say whether it was synchronised. Every line carries its UTC offset. A `PING` line has the time its round was sent, so lines aren't always in time order.
- **No data isn't downtime.** While the monitor wasn't running or the computer slept, nothing was measured: `gaps` in `report.json`, and the `START`, `STOP`, `SLEEP` and `RESUME` lines.
- **Public IP changes** can mean the connection to the ISP was set up again; they can also come from the ISP reassigning the address, or a VPN or a backup connection.
- **Speed tests** ran from this computer, when the person asked or at a scheduled time (`scheduled` holds that time); its link and other traffic on the network change their results.
- **Not seen:** other devices on the network, the router's and modem's own logs and line statistics, the ISP's side, and anything outside the period.

### 5. The person's own account

`data/diagnostics.json` (and `diagnostics` in `report.json`, the entries from before the period's end, newest first) is what the person recorded in DropTrace's Diagnostics tab: the steps they tried, the conditions at the time (rain, a storm, a power cut, a technician's visit), whether they reported it to the ISP, a line test (who ran it and what it found, in their words), the indicator status (what the lights or screens on the NTD, NTU or modem showed), and notes. **None of it was measured**, and DropTrace doesn't link any of it to a dropout: an entry is shown beside the incidents its time overlaps only as "You noted: …". Treat it as the customer's report, keep it apart from the measurements, and say so if you weigh it. Each entry has `when` (and `until` for a period), `added` and `edited` (Unix seconds), and only the fields the person filled in. `by` is `technician` when a technician did the work in the entry; without it, the person did it themselves. `layout` 2 has the steps, or the technician's work, in `tried`: each a `device` and an `event` (what was done to it, or what happened to it; `tested_ok` and `tested_fault` are tests as the person reported them), `device_other` or `event_other` in the person's own words where either is `other`, and an optional `note`; and the indicator status in `indicators`. An entry with `layout` 1, or none, is from an older DropTrace and has `steps` (with `steps_other`), `affected` (what was affected) and `lights` instead, and its `line_test` was run by the ISP. `photos` lists the photos the person added (the SHA-256 of each and its caption): the photos themselves aren't in this export, only in the evidence ZIP; describe them only from their captions, and say you haven't seen them. The raw log's `DIAGNOSTICS` lines show when each was changed.

## Other data the person gives you

If you're also given router or modem logs, SIEM events, outage notices or anything else:

- Line the times up in UTC. DropTrace's times carry their UTC offset (`+1100` is 11 hours ahead of UTC); check each other source's time zone and clock.
- Useful times to match: dropouts' starts and ends, public IP changes, router and route changes, adapter and Wi-Fi changes, sleep and wake.
- Keep each source's measurements and conclusions apart, and say which source each point comes from.

## Files

| File | What's in it | Kind (the numbered parts above) |
|---|---|---|
| `README-AI.md` | This guide | |
| `PROMPT.txt` | A request the person can give you with this ZIP | |
| `manifest.json` | What made this export, the period, the time zone, and each file's size and SHA-256 | |
| `logs/droptrace-YYYY-MM-DD.log` | The raw log, one a day: every measurement (`docs/log-format.md`) | 1, and the two trigger lines 3 |
| `logs/droptrace-YYYY-MM-DD.events.log` | DropTrace's conclusions, one a day (`docs/logs.md`) | 3 |
| `logs/droptrace-YYYY-MM-DD.hits.log` | Only for days logged by DropTrace's scripts, in an older format that isn't read | 1 |
| `report.json` | Every figure DropTrace's reports use (below) | 2 and 3 |
| `summary.txt` | DropTrace's own text report | 2 and 3 |
| `tables/minutes.csv` | One row per minute (times with their UTC offset) | 2 |
| `tables/events.csv`, `tables/incidents.csv` | DropTrace's events and incidents | 3 |
| `tables/speedtests.csv` | Each speed test | 1 |
| `data/baseline.json` | The connection's normal latency and jitter, and the limits made from them: the current one, with those it replaced in `earlier`. `from` is when each came into force (none: the first, which covers the time before it too) | 1 and 2 |
| `data/speedtests.json` | Each speed test in full | 1 |
| `data/diagnostics.json` | The person's Diagnostics entries, in full (left out when the export came from a web page with no login) | 5 |
| `config/` | The settings in use, each with its explanation; no secrets | settings |
| `docs/log-format.md`, `docs/logs.md` | DropTrace's descriptions of its logs. Links in them point to its other pages, which aren't included. The system log they describe isn't in this export | |

## report.json

Times are Unix seconds. Durations are seconds (`_sec`), latency and jitter milliseconds, loss percent.

- `from`, `to`, `generated`; `tz`; `step` (seconds per `series` point); `targets`.
- `method`: how it was measured. `ping_every` and `ping_timeout` (seconds), `drop_after` (rounds, as the period ended; when the count changed during it, `drop_after_changes` has each count and `from` when), `gateway` (`auto`, `off` or an address), `hop_count` and `hop_auto`, `trace_every`, `dns_every`, `tcp_every`, `public_ip_every` (seconds; 0 is off), `connection` (this computer's link), `latency_limits`, `clock_warnings`.
- `totals`: `dropouts`, `down_sec`, `longest_sec`, `uptime_pct`, `monitored_sec`, `no_data_sec`; `avg_latency`, `min_latency`, `max_latency`, `p95_latency`, `avg_loss`, `avg_jitter`; `degraded` (periods) and `degraded_min`; counts of IPv6 dropouts, DNS and TCP outages, public IP and route changes, a target or the router going down; `verdicts` (dropouts by where the pings stopped).
- `bars`: the same for each hour, day, week (from Monday) or month, whichever `unit` says suits the period, in the log's time zone. `dropouts` counts those that began in it; `down_sec` is the part of each that fell in it. `partial`: the period has only part of it. `monitored_sec` 0 means no data, not no dropouts.
- `series`: a point per `step`. `t`; `lat`, `lmin`, `lmax` (latency average, lowest, highest); `loss`; `jit`; `down` (seconds without internet); `deg` (degraded); `dns` and `tcp` (ms) with `dnsf` and `tcpf` (failed, percent); `has` (any data); `lat6`, `loss6`, `down6` for IPv6.
- `probes`: each target, the router and each hop: `key`, `name`, `kind`, `avg`, `loss`, `jit`, `sent`, `recv`. `probe_series` has a point per `step` for each: `t`, `a` (average ms), `l` (loss percent), `h` (any data).
- `events`: DropTrace's events and incidents: `type`, `start`, `end`, `dur`, `title`, `detail`, `layer`, `verdict`, `evidence`, `hops` (a traceroute), `sev` and `steps` (incidents), `reason` (`during-dropout` for a check that failed during a dropout).
- `facts`: each dropout and event, with its `start` and `end` (none for a moment, or one still going), `what` happened and what was `measured`.
- `patterns`: when the dropouts happened, as sentences worked out from the per-minute figures and the dropouts' times (busy hours of 7–11 pm against the rest, dropouts at the same clock time on different days, the time between dropouts). Calculated, not measured; empty with fewer than 3 dropouts.
- `traces`: the latest traceroutes. `speed_tests`, `speed_ranges` (3 or more tests: `down` and `up` are the slowest, middle and fastest Mbps in the busy hours and at other times) and `speed_missed` (scheduled tests that gave no result, and why; times the monitor wasn't running aren't in it). The plan's speeds, when given, are `plan_down` and `plan_up` in `service`. `baseline` is the one in force as the period ended. `baselines` has each one in force in the period, `from` when `to` when, with what was `seen` then for each probe (`avg`, `loss`, `jit`, `sent`; `internet` is the targets together) and `minutes_before` (minutes it was used for from before it was measured); `baseline_notes` says in words when it changed. Events are judged by the baseline in force at the time, but limits set by hand (`latency_limits` in `method`) apply to the whole period. `thresholds` (the limits in use).
- `gaps`: times with no data. `why` is `asleep` (the computer slept), `unread` (a log in another format), or empty (the monitor wasn't running).
- `service`: the internet provider and connection type, if given.
- `diagnostics`: the person's own entries (part 5): not measured. `compare` true: the person asked for the figures either side of it.
- `before_since` (left out when there are none): for up to five of those entries, the newest first, the same totals for the same length of time (`seconds`) `before` the entry began and `since` it ended, each with `from`, `to`, `monitored_sec` (0 means no data, not no dropouts), `dropouts`, `down_sec`, `avg_loss`, `avg_latency` and `drop_after` (what counted as a dropout then). They can cover days outside the period, whose logs aren't in this export. Calculated from measurements; that the work caused a difference isn't measured and isn't DropTrace's finding.
