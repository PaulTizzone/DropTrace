# Dashboard, exports and alerts

The server edition's web page and the desktop apps' window are **the same dashboard**. The server serves it read-only over HTTP; the desktop apps show it in their own window, reading this computer's logs directly with nothing listening on the network, and add a **Settings** tab. It loads nothing from outside, so it works during a dropout. Light and dark themes follow your system, with a switch in the corner.

| Tab | What's on it |
|---|---|
| **Overview** | Whether the internet is up right now, today's dropouts, the last 24 hours at a glance (uptime, dropouts, time down, latency, loss, jitter), a live view of the path from this machine through your router and the ISP's hops to each target, latency and loss charts, recent events, the latest DNS / TCP checks, your public IP, and the monitor's own health (service, clock, disk, alerts, Wi-Fi on Windows). |
| **Details** | Any period from an hour to 90 days, or your own dates. Every number for that period, where the dropouts happened, charts of latency, loss, jitter, downtime, DNS and TCP times, each probe on its own, a day-by-day table, every event with its verdict and traceroute, and any time with no data, with the reason (monitor not running, or computer asleep). |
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

## Alerts (webhooks)

Set `WEBHOOK_URL` (or Settings → Alerts in the desktop app) and it sends a message when something happens. Webhooks are outgoing requests, so they work behind CGNAT without any port forwarding.

| Service | Example `WEBHOOK_URL` |
|---|---|
| Discord | `https://discord.com/api/webhooks/123/abc` (Server Settings → Integrations → Webhooks) |
| Slack | `https://hooks.slack.com/services/...` |
| ntfy | `https://ntfy.sh/your-secret-topic`, or your own `http://ntfy.lan/topic` |
| Gotify | `http://gotify.lan/message?token=YOURTOKEN` |
| Anything else | Any URL that accepts a JSON POST, e.g. a Home Assistant webhook. It gets `event`, `title`, `message`, `start`, `end`, `duration_seconds`, `layer`, `verdict`, `host` and `source` (`droptrace`). |

While the internet is down, an alert to an internet service can't be delivered. Alerts wait in a queue and are retried, so you get the full story when the connection comes back: when it dropped, how long for, and where it broke. If a dropout ends before its "started" alert got out, you only get the one "dropout over" message. To get alerts **during** a dropout, point `WEBHOOK_URL` at something on your own network (a self-hosted ntfy or Gotify) and keep your phone on home Wi-Fi.

DNS and TCP problems that are just a side effect of a dropout don't send their own alerts. `WEBHOOK_SEVERITY` picks what to alert on ([Configuration](configuration.md#settings)). Test it with `droptrace test-webhook`, or the **Test** button in Settings.

## Prometheus metrics

Server edition only. With `METRICS="on"`, `http://<server>/metrics` serves the live numbers for [Prometheus](https://prometheus.io/) (and so Grafana): whether the internet is up (`droptrace_up`), each probe's latency and up/down state, ping and loss counters, dropout count and total seconds, degraded state, DNS and TCP results, clock sync, and disk use.

```yaml
scrape_configs:
  - job_name: droptrace
    static_configs:
      - targets: ["192.168.1.50:80"]
```
