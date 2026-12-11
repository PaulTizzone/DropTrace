# Dashboard, exports and alerts

The web page (on when `WEB_PORT` is set, as a server install does) and the desktop apps' window are **the same dashboard**. The server serves it read-only over HTTP; the desktop apps show it in their own window, reading this computer's logs directly with nothing listening on the network, and add a **Settings** tab. It loads nothing from outside, so it works during a dropout. Light and dark themes follow your system, with a switch in the corner.

| Tab | What's on it |
|---|---|
| **Overview** | Whether the internet is up right now, today's dropouts, the last 24 hours at a glance (uptime, dropouts, time down, latency, loss, jitter), a live view of the path from this machine through your router and the ISP's hops to each target, the measured [baseline](configuration.md#baseline) under it (with **Re-measure**), any open incident of medium or worse in the banner, the [speed test](#speed-test) card, latency and loss charts, recent events, the latest DNS / TCP checks, your public IP, and the monitor's own health (service, clock, disk, alerts, Wi-Fi on Windows and Linux). |
| **Details** | Any period from an hour to 90 days, or your own (**Custom**: a day and, if you like, a time at each end, such as 14:00 to 16:30 on one day, or 22:00 one night to 06:00 the next; in the logs' time zone, which the page names beside them; with no time, the whole day). Every number for that period, where the pings stopped, charts of latency, loss, jitter, downtime, DNS and TCP times, each probe on its own (with its pings sent, received and lost), a day-by-day table, **Insights** (incidents by severity, a day × hour map of when downtime and incidents happen, and the worst hours), **What was measured** (each dropout and event with its times and the replies counted, and no verdicts or causes), every **incident** with its severity, steps, verdict and traceroute (filter by severity), past **speed tests**, the full event log, and any time with no data, with the reason (monitor not running, computer asleep, or the log is in another format). Logs in another [log format](log-format.md#log-format-versions) (from v0.3.0-alpha) are left out, with a note saying from when to when (on the Overview too). |
| **Logs** | The raw, events and system logs together for any period (Custom as on Details), filtered by kind and searchable, with a button to download exactly what's shown. What happened: events, dropouts, missed pings, failures (what the earlier hits log held), alerts sent. Measurements: every ping round, traceroutes, DNS, TCP, public IP, router and route, speed tests, adapters, Wi-Fi and sleep. DropTrace itself (not in the [Viewer](viewer.md), whose exports leave the system log behind): all its own lines, settings changes, updates and update checks, web page sign-ins. |
| **Export** | Every download below, for any period (Custom as on Details). A period that isn't whole days is in the file names to the minute, e.g. `droptrace-report-2026-12-10-1400-to-1630.pdf`. |
| **Settings** | Desktop apps only: see [Windows: Settings](windows.md#settings). |

**Profiles** (desktop apps): the button at the top right names the [profile](configuration.md#profiles) the window is showing and lists them all, to show, monitor, make, rename or delete one, or **Import…** a [Viewer export](configuration.md#moving-to-another-computer) from another computer as a new profile. Showing another profile changes nothing that's monitored: every tab, export and Settings then belong to it, a banner says it isn't being monitored, and **Monitor** switches the service to it (with an administrator prompt). A new profile can go straight into the welcome wizard to fill in its service details. The tray icon always follows the profile being monitored, and names it once there's more than the default; its **Profiles** menu switches too. When the router isn't one of the monitored profile's networks, the banner says so (the [wrong-network warning](configuration.md#profiles)), with **Switch to** and **Remember for** buttons.

## Downloads

| File | What's in it |
|---|---|
| **Fault report (PDF)** | A technical fault report for your ISP, in eight sections: 1 your [service details](configuration.md#service-details); 2 how it was tested (targets, interval, timeout, wired or Wi-Fi, time zone, clock sync, time monitored); 3 the baseline against what was seen, per target, router and ISP hop, coloured against their limits; 4 the fault summary (incidents by severity and by where the pings stopped, total downtime, longest outage, time of day); 5 what was measured (each dropout and event with its times and the replies counted: facts only, no verdicts or causes); 6 every incident with its start, end, severity, verdict, failing probes and traceroute; 7 supporting evidence (public IP and route changes, DNS / TCP failures, speed tests); 8 an appendix of per-hop numbers (pings sent, received and lost too) and per-day numbers. Page 1 lists the sections with their pages, and each line, the bookmarks in the PDF viewer's sidebar and the counts in the fault summary jump to their place. The one to send. |
| **Evidence pack (ZIP)** | The PDF, a text summary, the tables as CSV (`tables/`: incidents, events, per-minute numbers, speed tests), and each day's raw log and events log (not the system log, which has sign-ins and the router's MAC address). |
| **DropTrace Viewer export (ZIP)** | Just the files the [DropTrace Viewer](viewer.md) needs to show this dashboard on another computer: the logs, the settings (no passwords) and service details, the baseline and speed tests, with a SHA-256 for each. |
| **Summary (TXT)** | The report as plain text, easy to paste into an email or a support chat. |
| **Incidents (CSV)** | Every incident with its severity, where the pings stopped and the verdict, for a spreadsheet. (In every CSV, a text cell starting with `=`, `+`, `-` or `@` gets a leading `'`, so a spreadsheet can't run it as a formula.) |
| **Full log (.log)** | Every line logged in the period. |
| **Events log (.txt)** | Just the dropouts, verdicts and other events. |

Without the dashboard (CLI, Server Core, RMM), [`droptrace export`](commands.md#exports) makes every one of these.

The report's numbers are worked out from the raw logs by the analyser that writes the events log ([how](logs.md#the-log-files)). Days logged by the [scripts](scripts.md) are in the earlier log format until their rewrite, so they appear in the ZIP and the log views but not in the charts and totals.

## Welcome wizard

The desktop apps open a short wizard over the dashboard the first time each person starts them: **Welcome**, **Your service** (the details printed on the report), **Measure** (measure the connection for about 5 minutes to set the [baseline](configuration.md#baseline), or use standard limits of 150 / 400 ms), and **Alerts** (which severities make desktop notifications, and a webhook with a **Test** button). Everything is saved once, at **Finish**, with one administrator prompt, into the profile the window is showing. **Skip setup** keeps the defaults. Reopen it any time from the top of the Settings tab.

**Re-measure**, on the Overview's baseline strip (**Measure now** when there's no baseline yet), measures again and shows the old and new numbers side by side, highlighting big changes, before you save.

## Speed test

On demand only: nothing runs by itself. The Overview's speed test card has two buttons, and `droptrace speedtest` does the same from a terminal.

| | Uses at most | For |
|---|---|---|
| **Quick** (`--quick`) | 50 MB | 4G/5G or capped plans |
| **Full** | 250 MB | Accurate up to gigabit |

It uses Cloudflare's speed test servers (no account), or a [LibreSpeed](https://github.com/librespeed/speedtest) server you name in `SPEEDTEST_SERVER` (your own, perhaps on your network to test the local network alone): download, then upload, over six connections, stopping when the speed settles, after 8 seconds each, or at the cap. A result that stopped before settling, at the cap or because the server refused more partway through (it answered 403 or 429), keeps what it measured and is marked "capped: real speed may be higher". A test that fails says which one and how far it got. Each result shows latency idle and under load, the provider and server (Cloudflare's location, or the LibreSpeed server's name), and whether this machine is wired or on Wi-Fi. With a LibreSpeed server set, the card has a **Cloudflare | LibreSpeed** choice above its buttons (`SPEEDTEST_PROVIDER` picks the first choice; `droptrace speedtest --provider librespeed` in a terminal). A result from a second provider, on another network, helps tell whether a slowdown is on the line or with one provider. Results are saved to the logs and appear in the Details tab and the report.

From the desktop app, the monitor runs the test and saves it itself, so there's no administrator prompt: the app only asks it to. Anyone who may read the logs may ask (everyone on Windows, the `droptrace-logs` group on Linux; nobody but administrators with `LOGS_READABLE_BY=admins`), and only for Quick, Full or Stop, with Cloudflare or LibreSpeed: never a different server (LibreSpeed's comes from the settings). One test runs at a time. Another within 5 minutes of the last asks you first, since it uses the data again. **Stop** ends it unsaved. The server's read-only web page shows past results but can't run one.

## Alerts

Alerts come from the [event rules](configuration.md#event-rules). Two settings in `events.conf` pick what alerts where, by severity (`info`, `low`, `medium`, `high`, `critical`, or `off`):

| Setting | Default | Alerts |
|---|---|---|
| `NOTIFY_SEVERITY` | `medium` | Desktop notifications from the tray app (Windows, and Linux with `notify-send`) |
| `WEBHOOK_SEVERITY` | `high` | Webhooks, below |

A rule with `alert=always` alerts whatever its severity, and `alert=never` never does. A repeat inside the rule's cooldown doesn't alert again. When an event that alerted ends, you get an "over" alert with how long it lasted (for a dropout, also where it broke). DNS, TCP and public IP problems during a dropout are side effects of it: they're logged and shown, but don't alert. A burst of more than three desktop notifications at once becomes one summary.

### Webhooks

Set `WEBHOOK_URL` (or Settings → Alerts in the desktop app). It's kept in `secrets.conf`, which only administrators can read; the Settings page shows whether one is saved, never the URL itself, and **Test the saved one** sends a test through the administrator prompt. Webhooks are outgoing requests, so they work behind CGNAT without any port forwarding.

| Service | Example `WEBHOOK_URL` |
|---|---|
| Discord | `https://discord.com/api/webhooks/123/abc` (Server Settings → Integrations → Webhooks) |
| Slack | `https://hooks.slack.com/services/...` |
| ntfy | `https://ntfy.sh/your-secret-topic`, or your own `http://ntfy.lan/topic` (critical events and dropouts are sent at high priority) |
| Gotify | `http://gotify.lan/message?token=YOURTOKEN` |
| Anything else | Any URL that accepts a JSON POST, e.g. a Home Assistant webhook. It gets `rule`, `severity`, `title`, `message`, `detail`, `time` (Unix seconds), `end` (true for an "over" alert), `host` and `source` (`droptrace`). |

While the internet is down, an alert to an internet service can't be delivered. Alerts wait in a queue and are retried, so you get the full story when the connection comes back. If an event ends before its alert got out, you only get the one "over" message. To get alerts **during** a dropout, point `WEBHOOK_URL` at something on your own network (a self-hosted ntfy or Gotify) and keep your phone on home Wi-Fi.

Test it with `droptrace test-webhook`, or the **Test** button in Settings.

## Prometheus metrics

Wherever the web page is on. With `METRICS="on"`, `https://<server>/metrics` serves the live numbers for [Prometheus](https://prometheus.io/) (and so Grafana): whether the internet is up (`droptrace_up`), each probe's latency and up/down state, ping and loss counters, dropout count and total seconds, degraded state, DNS and TCP results, clock sync, and disk use.

```yaml
scrape_configs:
  - job_name: droptrace
    scheme: https
    tls_config: { insecure_skip_verify: true }   # the self-signed certificate; not needed with your own
    basic_auth: { username: paul, password: "..." }  # with a login; a wrong one counts towards the lockout
    static_configs:
      - targets: ["192.168.1.50:443"]
```
