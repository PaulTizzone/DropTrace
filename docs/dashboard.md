# Dashboard, exports and alerts

The server edition's web page and the desktop apps' window are **the same dashboard**. The server serves it read-only over HTTP; the desktop apps show it in their own window, reading this computer's logs directly with nothing listening on the network, and add a **Settings** tab. It loads nothing from outside, so it works during a dropout. Light and dark themes follow your system, with a switch in the corner.

| Tab | What's on it |
|---|---|
| **Overview** | Whether the internet is up right now, today's dropouts, the last 24 hours at a glance (uptime, dropouts, time down, latency, loss, jitter), a live view of the path from this machine through your router and the ISP's hops to each target, the measured [baseline](configuration.md#baseline) under it, any open incident of medium or worse in the banner, latency and loss charts, recent events, the latest DNS / TCP checks, your public IP, and the monitor's own health (service, clock, disk, alerts, Wi-Fi on Windows). |
| **Details** | Any period from an hour to 90 days, or your own dates. Every number for that period, where the dropouts happened, charts of latency, loss, jitter, downtime, DNS and TCP times, each probe on its own, a day-by-day table, **Insights** (incidents by severity, a day × hour map of when downtime and incidents happen, and the worst hours), every **incident** with its severity, steps, verdict and traceroute (filter by severity), the full event log, and any time with no data, with the reason (monitor not running, or computer asleep). |
| **Logs** | The log for any period, filtered by kind (events, dropouts, missed pings, traceroutes, summaries, DNS, TCP...) and searchable, with a button to download exactly what's shown. |
| **Export** | Every download below, for any period. |
| **Settings** | Desktop apps only: see [Windows: Settings](windows.md#settings). |

## Downloads

| File | What's in it |
|---|---|
| **Report (PDF)** | A printable report: headline numbers, where the dropouts happened, charts, a per-day table, each target and hop, every dropout with its verdict and traceroute, other events, and how it was measured. The one to send your ISP. |
| **Evidence pack (ZIP)** | The PDF, a text summary, and the full log and data file for each day. |
| **Summary (TXT)** | The report as plain text, easy to paste into an email or a support chat. |
| **Full log (.log)** | Every line logged in the period. |
| **Events log (.txt)** | Just the dropouts, verdicts and other events. |

Without the dashboard (CLI, Server Core, RMM), `droptrace collect --days 7` makes the same evidence ZIP.

The report's numbers come from the programs' data files (`.jsonl`). Days logged by the [scripts](scripts.md) have only the text log, so they appear in the ZIP and the log views but not in the charts and totals.

## Alerts

Alerts come from the [event rules](configuration.md#event-rules). Two settings in `events.conf` pick what alerts where, by severity (`info`, `low`, `medium`, `high`, `critical`, or `off`):

| Setting | Default | Alerts |
|---|---|---|
| `NOTIFY_SEVERITY` | `medium` | Desktop notifications from the tray app (Windows, and Linux with `notify-send`) |
| `WEBHOOK_SEVERITY` | `high` | Webhooks, below |

A rule with `alert=always` alerts whatever its severity, and `alert=never` never does. A repeat inside the rule's cooldown doesn't alert again. When an event that alerted ends, you get an "over" alert with how long it lasted (for a dropout, also where it broke). DNS, TCP and public IP problems during a dropout are side effects of it: they're logged and shown, but don't alert. A burst of more than three desktop notifications at once becomes one summary.

### Webhooks

Set `WEBHOOK_URL` (or Settings → Alerts in the desktop app). Webhooks are outgoing requests, so they work behind CGNAT without any port forwarding.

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

Server edition only. With `METRICS="on"`, `http://<server>/metrics` serves the live numbers for [Prometheus](https://prometheus.io/) (and so Grafana): whether the internet is up (`droptrace_up`), each probe's latency and up/down state, ping and loss counters, dropout count and total seconds, degraded state, DNS and TCP results, clock sync, and disk use.

```yaml
scrape_configs:
  - job_name: droptrace
    static_configs:
      - targets: ["192.168.1.50:80"]
```
