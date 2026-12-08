# Logs and reports

Full user-facing spec: docs/log-format.md.

## Log files

The shared files are identical in format whichever edition wrote them (programs or scripts). The programs put everything else in extra files of their own. Timestamps `[YYYY-MM-DD HH:MM:SS +ZZZZ]`.

- **Shared:**
  - `droptrace-YYYY-MM-DD.log`: MONITOR STARTED (`(DropTrace <ver>, app|scripts, log format 2; targets …)`) / STOPPED, every missed ping to a target, per-target minute SUMMARY lines (sent, replies, lost, %, rtt min/avg/max, jitter; one jitter formula), DROPOUT DETECTED / CONNECTION RESTORED, every traceroute in the hop-table format, CLEANUP lines.
  - `droptrace-YYYY-MM-DD.hits.log`: raw failures only: copies of the MISSED lines plus the traceroutes at dropouts and recoveries.
- **Programs only:**
  - `.details.log`: router and hop pings, combined internet and IPv6 summaries, DNS, TCP, public IP, CGNAT, routes, verdicts with evidence, adapters, Wi-Fi, sleep/resume, clock, baseline, degraded periods, warnings, gateway changes, other profiles' cleanup, web sign-ins, EVENT lines.
  - `.events.log` (EVENT lines and incidents) and `.jsonl` (machine data for the dashboard).
- "Dropout" in the shared files: the programs use EVENT_DROPOUT; the scripts, their one target missing 3 in a row. Same line format.
- Cleanup, exports, the evidence ZIP and `export log` cover every file. Log views show .log and .details.log together (`ReadLog`); the text export streams a day at a time (`EachLogDay`). Purge deletes a standard log folder whole, and only DropTrace's own files from a custom LOG_DIR. Compression writes a temp file then renames.
- A failed log write is never silent: the Store counts failures and the monitor reports them each minute (journal; Windows Application log).
- Logs are never rewritten; every reader keeps reading every log format (releases.md). Any change to the shared lines must keep `viewer_scripts.go` reading them. While the scripts are on hold, the programs define the shared format.

## ISP report (PDF) and evidence ZIP

PDF sections:
1. Service details (report.conf; left out of web-page reports without a login).
2. Test method: targets, interval, timeout, wired/Wi-Fi, time zone, clock sync, monitored vs unmonitored time. From logs without their settings (the Viewer), the unknown parts say "not recorded in these logs" (`ReportMethod.Partial`).
3. Baseline vs observed: latency, jitter and loss per target, router, ISP hop.
4. Fault summary: counts by severity and fault location (LAN, router to ISP, inside ISP, past your network), total downtime, longest outage, time-of-day pattern.
5. Every incident: start, end, duration, severity, verdict and evidence, failing probes, traceroute.
6. Supporting evidence: public IP changes, route changes, DNS/TCP failures, speed tests.
7. Appendix: per-hop stats, per-day table.

The evidence ZIP adds CSVs in tables/ (incidents, events, per-minute stats, speed tests) plus every log file. CSV text cells starting with = + - @ (also after leading spaces or a newline) get a leading '. PDF text drops control characters. Dashboard and PDF insights: severity breakdown, time-of-day heatmap, worst periods. Exports cover one profile. `droptrace export` makes every export from the command line.
