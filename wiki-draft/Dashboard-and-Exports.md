The web page (on when `WEB_PORT` is set, as a server install does) and the desktop apps' window are **the same dashboard**. The server serves it read-only over HTTP; the desktop apps show it in their own window, reading this computer's logs directly with nothing listening on the network, and add a **Settings** tab. It loads nothing from outside, so it works during a dropout. Light and dark themes follow your system, with a switch in the corner.

| Tab | What's on it |
|---|---|
| **Overview** | Whether the internet is up right now, today's dropouts, the last 24 hours at a glance (uptime, dropouts, time down, latency, loss, jitter), a live view of the path from this machine through your router and the ISP's hops to each target, the measured [baseline](Configuration#baseline) under it (with **Re-measure**), any open incident of medium or worse in the banner, the [speed test](#speed-test) card, latency and loss charts, recent events, the latest DNS / TCP checks, your public IP, and the monitor's own health (service, clock, disk, alerts, Wi-Fi on Windows and Linux). |
| **Details** | Any period from an hour to 90 days, or your own (**Custom**: a day and, if you like, a time at each end, such as 14:00 to 16:30 on one day, or 22:00 one night to 06:00 the next; in the logs' time zone, which the page names beside them; with no time, the whole day). Every number for that period, where the pings stopped, charts of latency, loss, jitter, downtime, DNS and TCP times, each probe on its own (with its pings sent, received and lost), a day-by-day table, **Insights** (incidents by severity, a day × hour map of when downtime and incidents happen, and the worst hours), **What was measured** (each dropout and event with its times and the replies counted, and no verdicts or causes), every **incident** with its severity, steps, verdict and traceroute (filter by severity), past **speed tests**, the full event log, and any time with no data, with the reason (monitor not running, computer asleep, or the log is in another format). Logs in another [log format](https://github.com/PaulTizzone/droptrace/blob/main/docs/log-format.md#log-format-versions) (such as the scripts' format 2) are left out, with a note saying from when to when (on the Overview too). |
| **Logs** | The raw, events and system logs together for any period (Custom as on Details), filtered by kind and searchable, with a button to download exactly what's shown. What happened: events, dropouts, missed pings, failures (what the earlier hits log held), alerts sent. Measurements: every ping round, traceroutes, DNS, TCP, public IP, router and route, speed tests, adapters, Wi-Fi and sleep. DropTrace itself (not in the [Viewer](Viewer), whose exports leave the system log behind): all its own lines, settings changes, updates and update checks, web page sign-ins. |
| **Export** | Every download below, for any period (Custom as on Details). A period that isn't whole days is in the file names to the minute, e.g. `droptrace-report-2026-12-10-1400-to-1630.pdf`. |
| **Settings** | Desktop apps only: see [Windows: Settings](Windows#settings). |

**Profiles** (desktop apps): the button at the top right names the [profile](Configuration#profiles) the window is showing and lists them all, to show, monitor, make, rename or delete one, or **Import…** a [Viewer export](Configuration#moving-to-another-computer) from another computer as a new profile. Showing another profile changes nothing that's monitored: every tab, export and Settings then belong to it, a banner says it isn't being monitored, and **Monitor** switches the service to it (with an administrator prompt). A new profile can go straight into the welcome wizard to fill in its service details. The tray icon always follows the profile being monitored, and names it once there's more than the default; its **Profiles** menu switches too. When the router isn't one of the monitored profile's networks, the banner says so (the [wrong-network warning](Configuration#profiles)), with **Switch to** and **Remember for** buttons.

## Downloads

| File | What's in it |
|---|---|
| **Fault report (PDF)** | A technical fault report for your ISP, in eight sections: 1 your [service details](Configuration#service-details); 2 how it was tested (targets, interval, timeout, wired or Wi-Fi, time zone, clock sync, time monitored); 3 the baseline against what was seen, per target, router and ISP hop, coloured against their limits; 4 the fault summary (incidents by severity and by where the pings stopped, total downtime, longest outage, time of day); 5 what was measured (each dropout and event with its times and the replies counted: facts only, no verdicts or causes); 6 every incident with its start, end, severity, verdict, failing probes and traceroute; 7 supporting evidence (public IP and route changes, DNS / TCP failures, speed tests); 8 an appendix of per-hop numbers (pings sent, received and lost too) and per-day numbers. Page 1 lists the sections with their pages, and each line, the bookmarks in the PDF viewer's sidebar and the counts in the fault summary jump to their place. It's tagged for screen readers: headings, tables with their headers, links, and each chart described in numbers (not PDF/UA: see [known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-fault-report-isnt-pdfua)). The one to send. |
| **Evidence pack (ZIP)** | The PDF, a text summary, the tables as CSV (`tables/`: incidents, events, per-minute numbers, speed tests), and each day's raw log and events log (not the system log, which has sign-ins and the router's MAC address). |
| **AI analysis export (ZIP)** | For a second opinion from an AI assistant: the data and logs, with a guide written for the AI. See [AI analysis export](#ai-analysis-export). |
| **DropTrace Viewer export (ZIP)** | Just the files the [DropTrace Viewer](Viewer) needs to show this dashboard on another computer: the logs, the settings (no passwords) and service details, the baseline and speed tests, with a SHA-256 for each. |
| **Summary (TXT)** | The report as plain text, easy to paste into an email or a support chat. |
| **Incidents (CSV)** | Every incident with its severity, where the pings stopped and the verdict, for a spreadsheet. (In every CSV, a text cell starting with `=`, `+`, `-` or `@` gets a leading `'`, so a spreadsheet can't run it as a formula.) |
| **Full log (.log)** | Every line logged in the period. |
| **Events log (.txt)** | Just the dropouts, verdicts and other events. |

Without the dashboard (CLI, Server Core, RMM), [`droptrace export`](https://github.com/PaulTizzone/droptrace/blob/main/docs/commands.md#exports) makes every one of these.

### AI analysis export

A ZIP to give an AI assistant (Claude, ChatGPT, Copilot, Gemini, Grok, DeepSeek and others) for a second opinion on the connection. Its guide, `README-AI.md`, tells the AI how DropTrace measures, what's in each file, and which parts are **measurements**, which are **calculated** from them, and which are **DropTrace's own conclusions** (dropouts, where the pings stopped, events and incidents) with the **assumptions** behind them, so it can check DropTrace's findings against the measurements and keep what was measured apart from what it infers. It also says how to line DropTrace's times up with other data you add, such as router or modem logs, SIEM events or an outage notice.

In it: the guide; `PROMPT.txt`, a request to paste in with the ZIP; `report.json` (every figure the report uses) and the text summary; the CSV tables; each day's raw and events logs, as stored; the settings in use, with their explanations; the baseline and speed tests; DropTrace's descriptions of its logs; and `manifest.json` with each file's SHA-256.

Left out: your name and service number (the ISP's name and connection type stay), passwords and the webhook address, the web page's settings, and the system log. The raw logs are as measured, so they hold your **public IP**, your router's and the route's addresses, and this computer's name: the AI service gets those. Check its terms for what it keeps.

It's about 1–2 MB a day, and the raw logs inside are about 13 MB a day unpacked. Some AIs take less, and some can't open a ZIP at all: pick a shorter period, or unpack it and upload `README-AI.md`, `report.json`, `summary.txt` and the `tables/` first. An AI that can run code reads the raw logs best that way, and the guide tells it so. What it says is its own reading, not DropTrace's: check it against the report.

The report's numbers are worked out from the raw logs by the analyser that writes the events log ([how](https://github.com/PaulTizzone/droptrace/blob/main/docs/logs.md#the-log-files)). Days logged by the [scripts](Scripts) are in the earlier log format until their rewrite, so they appear in the ZIP and the log views but not in the charts and totals.

## Welcome wizard

The desktop apps open a short wizard over the dashboard the first time each person starts them: **Welcome**, **Your service** (the details printed on the report), **Measure** (measure the connection for about 5 minutes to set the [baseline](Configuration#baseline), or use standard limits of 150 / 400 ms), and **Alerts** (which severities make desktop notifications, and a webhook with a **Test** button). Everything is saved once, at **Finish**, with one administrator prompt, into the profile the window is showing. **Skip setup** keeps the defaults. Reopen it any time from the top of the Settings tab.

**Re-measure**, on the Overview's baseline strip (**Measure now** when there's no baseline yet), measures again and shows the old and new numbers side by side, highlighting big changes, before you save.

## Speed test

On demand only: nothing runs by itself. The Overview's speed test card has two buttons (one for [Ookla](#ookla-speedtest)), and `droptrace speedtest` does the same from a terminal.

| | Uses at most | For |
|---|---|---|
| **Quick** (`--quick`) | 50 MB | 4G/5G or capped plans |
| **Full** | 250 MB | Accurate up to gigabit |

It uses Cloudflare's speed test servers (no account), or a [LibreSpeed](https://github.com/librespeed/speedtest) server you name (your own, perhaps on your network to test the local network alone): download, then upload, over six connections, stopping when the speed settles, after 8 seconds each, or at the cap. A result that stopped before settling, at the cap or because the server refused more partway through (it answered 403 or 429), keeps what it measured and is marked "capped: real speed may be higher". A test that fails says which one and how far it got. Each result shows latency idle and under load, the provider and server (Cloudflare's location, or the LibreSpeed server's name), and whether this machine is wired or on Wi-Fi. Cloudflare is always there. In Settings, Speed test, LibreSpeed and [Ookla](#ookla-speedtest) each have an on/off switch (`SPEEDTEST_LIBRESPEED`, `SPEEDTEST_OOKLA`; off by default), and each shows its own settings only while it's on: LibreSpeed its server (`SPEEDTEST_SERVER`), Ookla whether its CLI was found, its terms and its server. With one on, the card has a **Cloudflare | LibreSpeed | Ookla** choice above its buttons, of the ones that are on (**Default provider**, `SPEEDTEST_PROVIDER`, picks the first choice; `droptrace speedtest --provider librespeed` in a terminal). A provider that's off isn't offered, and a test asking for it is refused, from the card or a terminal; turning one off keeps its settings for when it's back on. A result from a second provider, on another network, helps tell whether a slowdown is on the line or with one provider. Results are saved to the logs and appear in the Details tab and the report.

From the desktop app, the monitor runs the test and saves it itself, so there's no administrator prompt: the app only asks it to. Anyone who may read the logs may ask (everyone on Windows, the `droptrace-logs` group on Linux; nobody but administrators with `LOGS_READABLE_BY=admins`), and only for Quick, Full or Stop, with Cloudflare, LibreSpeed or Ookla: never a different server or program (LibreSpeed's server and Ookla's come from the settings). One test runs at a time. Another within 5 minutes of the last asks you first, since it uses the data again. **Stop** ends it unsaved. The server's read-only web page shows past results but can't run one.

### Ookla Speedtest

Many ISPs know speedtest.net results, so DropTrace can run Ookla's official **Speedtest CLI** as a third provider: turn on **Ookla** in Settings, Speed test (`SPEEDTEST_OOKLA=on`). DropTrace never includes, downloads or installs it (Ookla's licence doesn't allow passing it on): you install it, and accept Ookla's terms, yourself. Ookla's licence is for **personal, non-commercial use on a personal computer**, so this provider isn't for businesses, MSPs or RMM deployments; on a server install, check you're covered. Cloudflare and LibreSpeed suit those.

Its test has no data limit and no Quick: Ookla decides how much to use (over a gigabyte on an 800 Mbps line). Each result also records jitter and packet loss (when the network lets the CLI measure it), and goes to Ookla, which gives it a result page: DropTrace saves the link, and shows it on the card, in Details, the PDF, the text summary and `speedtests.csv`, so your ISP can check the result. Ookla picks the nearest server unless you name one in Settings, Speed test (`SPEEDTEST_OOKLA_SERVER`; `speedtest --servers` lists nearby ones). A test that hasn't finished after 3 minutes is stopped.

DropTrace runs it only from these places, and only when nobody but administrators can change it or the folders above it (`droptrace check` says whether it was found, and its version):

| | Where DropTrace looks |
|---|---|
| Linux | `/usr/bin/speedtest`, `/usr/local/bin/speedtest` |
| Windows | `C:\Program Files\Ookla\Speedtest CLI\speedtest.exe`, winget's machine-wide `C:\Program Files\WinGet\Links\speedtest.exe` |

To install it (the steps are on [speedtest.net/apps/cli](https://www.speedtest.net/apps/cli); `droptrace check` shows the ones for your system):

- **Windows:** download it, then as an administrator put `speedtest.exe` in `C:\Program Files\Ookla\Speedtest CLI\`; or in an administrator's terminal, `winget install --id Ookla.Speedtest.CLI --scope machine`.
- **Debian, Ubuntu:** add Ookla's apt repository as the page shows, then `sudo apt install speedtest`.
- **Fedora, RHEL:** add Ookla's rpm repository as the page shows, then `sudo dnf install speedtest`.
- **Arch:** the AUR package `ookla-speedtest-bin`.
- **Other Linux:** download the Linux build, then `sudo install -m 755 speedtest /usr/local/bin/`.

Not the `speedtest-cli` package many distributions have: that's an unofficial Python program, and DropTrace refuses it. Only version 1 of Ookla's CLI is read.

Then accept Ookla's [EULA](https://www.speedtest.net/about/eula), [Terms of Use](https://www.speedtest.net/about/terms) and [Privacy Policy](https://www.speedtest.net/about/privacy):

- For tests you run in a terminal (`droptrace speedtest --provider ookla`), run `speedtest` once and answer its question. It remembers, for your account.
- The desktop app's tests run as the service's account, which nobody can answer for. If you accept the terms, turn on **I've read and accept Ookla's terms** in Settings, Speed test (`SPEEDTEST_OOKLA_ACCEPT=on`; off unless you turn it on), and DropTrace passes your acceptance to the CLI with each test. Without it, a test stops and says what to accept and where.

Not in the [Docker image](Docker) or the Flatpak: DropTrace can't include the CLI there.

## Alerts

Alerts come from the [event rules](Configuration#event-rules). Two settings in `events.conf` pick what alerts where, by severity (`info`, `low`, `medium`, `high`, `critical`, or `off`):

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


---
_The short version is in the repository: [docs/dashboard.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/dashboard.md)._
