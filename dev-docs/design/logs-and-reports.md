# Logs and reports

Full user-facing spec: docs/log-format.md.

## Log files

Per profile, per day (architecture.md has the plan; step 2 of #31 built the files). Timestamps `[YYYY-MM-DD HH:MM:SS +ZZZZ]`.

- `droptrace-YYYY-MM-DD.log`, **the raw log** (format 3, docs/log-format.md): a DROPTRACE header line per file (format, version, edition, host, zone); START, SETTINGS and STOP; one PING line per round (targets, then `router` and `hopN`, each a time or `*`, `!unreachable`, `!expired`, `!notsent`); TRACEROUTE with hops; DNS and TCP (every check; the 2 s TCP checks during a dropout are `TCP (dropout)`); PUBLIC IP; ROUTER; CLOCK; SLEEP/RESUME; ADAPTER/WIFI; SPEEDTEST; the engine's two triggers, `*** DROPOUT DETECTED ***` and `*** CONNECTION RESTORED ***`, saying what they saw and what they started or stopped. No summaries, no conclusions, no router MAC, Wi-Fi name or sign-ins. Lines are made in `logstore/raw.go` and read back in `logstore/rawread.go` (round-trip tests, FuzzRawLine). A new day's file repeats SETTINGS after its header, so it stands alone.
- `.events.log`: the live analyser's conclusions: an ANALYSER line (its version) each start, EVENT/EVENT END/INCIDENT from the rules engine, VERDICT, target and gateway down/up, IPv6 dropouts, degraded periods, DNS/TCP outages, public IP and route changes, CGNAT, LOG ENDS (a run with no STOP line), and ALERT sent/failed.
- `.system.log`: DropTrace's operations: MONITOR STARTED/STOPPED, SETTINGS CHANGED and UPDATED (#48), UPDATE CHECK, BASELINE, CLEANUP (other profiles' days too), WARNING, NOTE, NETWORK (with the router's MAC), WEB LOGIN.
- Changes (#48, engine/changes.go): at each START the engine compares the settings (`Cfg.Raw`, environment included) and version with `.settings.json` beside the logs, and writes SETTINGS CHANGED (each setting `old → new`; secrets only set, cleared, or changed when a note names them, else `secrets.conf changed`) and UPDATED. How and by whom come from `.changes.json` beside droptrace.conf, which `apply-config` (`settings` from the desktop app, `command` from `set`), the installers (`install`, Linux `droptrace install` and the MSI's `msi-configure`) and Windows' `install-update` (`update`) write as root or an administrator (`platform.ChangedBy`: pkexec's or sudo's caller, else the account). Notes since the last START count; a change no note names says it wasn't saved through DropTrace. Never a secret's value, in the log or either file. The first start has nothing to compare with.
- No `.jsonl`: reports, the CSV tables and the dashboard read `analyser.Records`, the batch analysis of the raw logs (architecture.md). Cleanup and purge still remove earlier versions' `.jsonl`.
- The scripts still write format 2 (`.log` with MONITOR STARTED, MISSED, SUMMARY…, and `.hits.log`) until #20; the Viewer refuses it (the v0.3.0-alpha Viewer reads it). The analyser skips another format from its first line (DROPTRACE, START, or format 2's MONITOR STARTED) and notes each stretch skipped; the report's `unread` says from when to when, and in what format, in the dashboard's Details, the text and PDF reports, `report` and `status`. A gap mostly in such a stretch is "log in another format", not counted as no data.
- Cleanup and purge cover every day file (the earlier `.hits.log` and `.details.log` too). Exports (evidence ZIP, Viewer export) carry `logstore.ExportExts`: never the system log. Log views read the three logs together (`ReadLog`, `LogMatcher`); the text export streams a day at a time (`EachLogDay`). Purge deletes a standard log folder whole, and only DropTrace's own files from a custom LOG_DIR. Compression writes a temp file then renames, holding the Store's lock (that day's files closed first), from 5 minutes after midnight; a late line for a compressed day goes in today's file with its own time, so nothing is appended beside a `.gz` and lost.
- A failed log write is never silent: the Store counts failures and the monitor reports them each minute (system log; journal; Windows Application log).
- Logs are never rewritten. Before v1.0 the format changes freely (releases.md).

## ISP report (PDF) and evidence ZIP

PDF sections:
1. Service details (report.conf; left out of web-page reports without a login).
2. Test method: targets, interval, timeout, wired/Wi-Fi, time zone, clock sync, monitored vs unmonitored time. From logs without their settings (the Viewer), the unknown parts say "not recorded in these logs" (`ReportMethod.Partial`).
3. Baseline vs observed: latency, jitter and loss per target, router, ISP hop.
4. Fault summary: counts by severity and where the pings stopped (LAN, router to ISP, inside ISP, past your network), total downtime, longest outage, time-of-day pattern.
5. What was measured (#44): each dropout and event with its times and what was measured (a dropout's evidence, the numbers only), no verdicts, layers or causes (`Report.Facts`, `facts.go`). The dashboard's Details tab and the text report have the same list.
6. Every incident: start, end, duration, severity, verdict and evidence, failing probes, traceroute.
7. Supporting evidence: public IP changes, route changes, DNS/TCP failures, speed tests.
8. Appendix: per-hop stats, per-day table.

The evidence ZIP adds CSVs in tables/ (incidents, events, per-minute stats, speed tests) plus every log file. CSV text cells starting with = + - @ (also after leading spaces or a newline) get a leading '. PDF text drops control characters. Dashboard and PDF insights: severity breakdown, time-of-day heatmap, worst periods. Exports cover one profile. `droptrace export` makes every export from the command line.
