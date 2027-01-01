# Dashboard, exports and alerts

The web page (on when `WEB_PORT` is set) and the desktop apps' window are **the same dashboard**. The desktop apps show it in their own window, reading this computer's logs directly, with a **Settings** tab. The server's web page has Settings, Profiles, the speed test and Re-measure too, while `WEB_SETTINGS` is on ([server](server.md#settings-from-the-web-page)); otherwise it's read-only. It loads nothing from outside, so it works during a dropout. Light and dark themes follow your system.

> **More detail:** the [Dashboard and exports page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Dashboard-and-Exports) describes every tab, each download, the AI export's contents, the speed test limits, Ookla installation steps, alert behaviour and Prometheus.

| Tab | What's on it |
|---|---|
| **Overview** | Whether the internet is up now, the last 24 hours at a glance, a live view of the path through your router and the ISP's hops, the [baseline](configuration.md#baseline) (with **Re-measure**, and a note when [measuring again looks worthwhile](configuration.md#baseline)), open incidents, the [speed test](#speed-test) card, latency and loss charts, recent events and the monitor's own health. |
| **Details** | Any period from an hour to 90 days, or **Custom** (a day and optional time at each end): every number, charts per probe, time down **by hour, day, week or month** (whichever suits the period) as bars and a table, **Insights** (with **Patterns** in when dropouts happen, such as busy hours against the rest, once there are 3 or more), past speed tests, every **incident** with its severity, verdict and traceroute, the event log, **What was measured** (facts only, with events of the same kind in a row as one group to open), the traceroutes, and any time with no data, with the reason. The long lists show their newest 5 (traceroutes none) until **Show all**. |
| **Diagnostics** | Your own record: what you tried, what was going on, and notes, as a history ([below](#diagnostics)). |
| **Logs** | The raw, events and system logs for any period, filtered and searchable, with a download of what's shown. |
| **Export** | Every download below, for any period. |
| **Settings** | The desktop apps ([Windows: Settings](windows.md#settings)), and the web page while `WEB_SETTINGS` is on ([server](server.md#settings-from-the-web-page), [Docker](docker.md#speed-tests-and-settings-on-the-web-page)). |

**What a number counts:** each block at the top of Overview and Details has an **(i)**. Hover over the block, tap it, or reach the (i) with Tab for what's counted, what's left out, the limits it used and what it's useful for.

**Profiles** (desktop apps): the top-right button names the [profile](configuration.md#profiles) the window shows and lists them all, to show, monitor, make, rename or delete one, or **Import…** a [Viewer export](configuration.md#moving-to-another-computer). Showing another profile changes nothing that's monitored; **Monitor** switches the service to it (administrator prompt).

**Update banner:** with update checks on (`UPDATE_CHECK=on`), the Overview shows a banner while a newer release is out, until DropTrace is updated. **More info** says how to update this install (the package, the MSI, Docker or the Flatpak) and links to the release notes; in the desktop app it has **Install update** too. For a release that fixes a security issue the banner is red and says what it fixes. The web page's banner comes from the service's own check ([Update checks](updating.md#update-checks)).

## Graphs

Click any graph in Details, or the Overview's latency and packet loss, to open it full screen. Drag across it, scroll, pinch or use the buttons to zoom in: finer points are fetched as you go, down to one a minute, and **Reset** goes back. The dots along the top are dropouts, and incidents of medium severity or worse: click one to see it in Details. Click a name to hide its line. **Show this period in Details** sets everything in Details, and its PDF, to the period you've zoomed to, and **Save as image** saves a PNG to attach to an email or an ISP ticket. Keys and limits: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Dashboard-and-Exports#graphs).

## Diagnostics

The **Diagnostics** tab keeps your own account alongside the measurements: when (a moment or a period), who did it (you, or a technician), the steps tried or the work done, a row for each (a device, such as the router, a cable or every device; what was done to it or what happened to it, from the events that go with that device; or your own words for either; and an optional note), the conditions (rain, a storm, wind, heat, a power cut, work nearby, a technician's visit, or your own), whether you reported it to the ISP (with a reference number), a line test (who ran it and what it found), the indicator status (what the lights or screens showed), notes, and up to four photos (of the lights, a cable, the pit outside), each with an optional caption. Fill in only what applies; the history below the form lists every entry, newest first, with **Edit** and **Delete**.

**Entries from v0.9.0-beta and earlier** had a different layout. They stay as they are, in the reports too, until you upgrade them: a note in the tab counts them, and **Upgrade** goes through them one at a time, the old entry beside the new one filled in from it. Check it, change what you like, then save it, skip it or stop; nothing is upgraded without you. In a terminal: `droptrace diagnostics upgrade N`.

**Photos** are JPEG or PNG, up to 10 MB each and 500 MB for the profile. DropTrace keeps its own copy, without the location, camera details and other EXIF a phone adds, turned the right way up and at most 2048 pixels across; an iPhone's HEIC photo has to be shared as a JPEG first. The copies are in a `diagnostics` folder beside the logs, each named by its SHA-256, which the raw log's `DIAGNOSTICS` line records. Deleting an entry, or taking a photo off one, deletes the copy.

**Before and since.** Tick **Show what was measured before and since this** on an entry, for work on the line say, and the tab and the fault report show what was logged either side of it: how much was recorded, dropouts, time down, packet loss and average latency. Both sides are the same length, as long as the time since the entry in whole hours, from a day up to a week; until a day has passed it says when they start. An entry over a period is left out of both sides. The figures are only what was measured: DropTrace doesn't say whether anything was fixed, or what caused a difference. The fault report shows the newest five ticked entries. In a terminal: `droptrace diagnostics edit N --compare yes`.

The fault report shows the latest entry in full under the service details, its photos small with their captions, and each earlier one as a dated line (with how many photos it has), and an entry whose time overlaps an incident is shown beside it as "You noted: …", in the report and in Details: always as your note, never as a cause. A technician's work is headed as theirs, not as steps you tried. Every export carries all the entries (`diagnostics.json`); the evidence ZIP and the Viewer export carry the photos too (`logs/diagnostics/`), and the AI analysis export lists each entry's photos and captions without them. They're saved by the monitor, so the raw log gets a `DIAGNOSTICS` line for each change, without what it said ([log format](log-format.md)). The desktop app saves them for you (with `LOGS_READABLE_BY=admins`, a standard user can still add one, through the administrator prompt, but doesn't see them and can't add photos); the web page can while `WEB_SETTINGS` is on and you're signed in, and shows them read-only otherwise (without a login, not at all); in a terminal, [`droptrace diagnostics`](commands.md). The Viewer shows an export's entries read-only.

## Downloads

| File | What's in it |
|---|---|
| **Fault report (PDF)** | The technical fault report for your ISP, in eight sections: service details (with your latest [Diagnostics](#diagnostics) entry and the earlier ones), how it was tested, baseline against what was seen (each baseline, if it changed in the period), fault summary (with time down by hour, day, week or month, whichever suits the period, and the time of day over 3 days), every incident with its verdict and traceroute, what was measured (facts only), supporting evidence, and appendices per hop and by hour, day, week or month. Tagged for screen readers (not PDF/UA: [known limitations](known-limitations.md#the-fault-report-isnt-pdfua)). The one to send. |
| **Evidence pack (ZIP)** | The PDF, a text summary, the tables as CSV and each day's raw and events logs. |
| **AI analysis export (ZIP)** | For a second opinion from an AI assistant: [below](#ai-analysis-export). |
| **DropTrace Viewer export (ZIP)** | The files the [Viewer](viewer.md) needs to show this dashboard on another computer, each with a SHA-256. |
| **Summary (TXT)** | The report as plain text, to paste into an email or support chat. |
| **Incidents (CSV)** | Every incident with its severity, location and verdict. |
| **Full log (.log)** / **Events log (.txt)** | Every line logged in the period / just the dropouts, verdicts and events. |

Without the dashboard, [`droptrace export`](commands.md#exports) makes every one of these.

### AI analysis export

A ZIP to give an AI assistant for a second opinion. Its guide (`README-AI.md`) tells the AI how DropTrace measures, and separates **measurements** from what's **calculated** and from **DropTrace's own conclusions**, so it can check the findings against the data. It also says how to line times up with other data you add, such as router logs.

Left out: your name and service number, passwords, the alert channels, the web page's settings and the system log. The raw logs still hold your **public IP**, router and route addresses and this computer's name, so the AI service gets those: check its terms. It's about 1–2 MB a day; if an AI can't take it, pick a shorter period. What the AI says is its own reading, not DropTrace's. What's in the ZIP and how to use it: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Dashboard-and-Exports#ai-analysis-export).

## Welcome wizard

The desktop apps open a short wizard the first time each administrator starts them (an account in Administrators on Windows, or wheel, sudo or admin on Linux; anyone with a user-mode install): **Welcome**, **Your service** (the report's details), **Measure** (the [baseline](configuration.md#baseline), or standard limits of 150 / 400 ms) and **Alerts**. Everything is saved once at **Finish**, with one administrator prompt. **Skip setup** keeps the defaults; reopen it from the top of Settings. **Re-measure** on the Overview measures again and shows the old and new numbers before you save. Earlier days keep the baseline they had; Details and the reports say when it changed.

## Speed test

Nothing runs by itself unless you turn on [scheduled tests](#scheduled-tests). The Overview's card (or `droptrace speedtest`) offers **Quick** (up to 50 MB, for capped plans) and **Full** (up to 250 MB), through Cloudflare (no account), a [LibreSpeed](https://github.com/librespeed/speedtest) server you name (`SPEEDTEST_LIBRESPEED`, off by default), or [Ookla](#ookla-speedtest). Cloudflare needs nothing set up. LibreSpeed tests to a server you run or trust. Ookla is speedtest.net, whose results many ISPs know, but you install it and accept its licence. Each tests to its own servers, so results can differ: a second provider helps tell the line from one provider's route. Each result shows latency idle and under load, the provider and server, and whether this machine is wired or on Wi-Fi, and is saved to the logs and the report. A result stopped at the cap is marked "capped: real speed may be higher". A test the server cut short (Cloudflare limits how much one address can test in a while) isn't saved: it measured the server's limit, not your line. A test loads the line on purpose, so incidents it set off are marked "Measured during a DropTrace speed test" in the reports and not counted, and one during the first baseline makes it measure again. One test runs at a time; another within 5 minutes asks first. A read-only web page shows past results but can't run one. Limits, permissions and how the desktop app asks the service: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Dashboard-and-Exports#speed-test).

### Scheduled tests

For a speed complaint, ISPs want several tests at different times of day. **Settings → Speed test → Scheduled tests** (`SPEEDTEST_SCHEDULE`, off by default) runs one at each time you choose, by default 07:30, 13:00, 19:30 and 21:30, for as long as the monitor is running. Each starts at a random point in the 10 minutes after its time. **Quick** (up to 6 GB a month for 4 a day) or **Full** (up to 30 GB), on Cloudflare or your LibreSpeed server; never Ookla, whose test has no data limit.

A test due during a dropout, or while this computer is using the network, waits up to 30 minutes and is then skipped. The logs say why, and the report says how many didn't run. Times that pass while the monitor is off or the computer is asleep aren't counted.

With 3 or more tests in the period, the report also gives the slowest, middle and fastest speeds in the busy hours (7–11 pm) and at other times, beside your plan's speeds if you've given them (Settings → **Your service**). Figures only: it doesn't say whether they're good enough. More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Dashboard-and-Exports#scheduled-speed-tests).

### Ookla Speedtest

DropTrace can run Ookla's official **Speedtest CLI** as a third provider (`SPEEDTEST_OOKLA=on`). It never includes or installs it: you install it and accept Ookla's terms yourself. Ookla's licence is for **personal, non-commercial use on a personal computer**, so it isn't for businesses, MSPs or RMM deployments. Its tests have no data limit, and each result's page link goes in the report. DropTrace only runs it from `/usr/bin/speedtest` or `/usr/local/bin/speedtest` (Linux), or `C:\Program Files\Ookla\Speedtest CLI\speedtest.exe` (Windows; not winget's copy, whose permissions let the installing account change it), and only if administrators alone can change it. It refuses the unofficial `speedtest-cli` and other programs named `speedtest` (Fedora has one). For the desktop app's tests, accepting Ookla's terms is `SPEEDTEST_OOKLA_ACCEPT=on`. **To install it:** the Wiki's [Installing Ookla Speedtest CLI](https://github.com/PaulTizzone/droptrace/wiki/Installing-Ookla-Speedtest-CLI), with tested, dated steps for each system and links to Ookla's own pages. Installed while the app was open: **Check again** in Settings, Speed test. More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Dashboard-and-Exports#ookla-speedtest). Not in the [Docker image](docker.md) or the Flatpak.

## Alerts

Alerts come from the [event rules](configuration.md#event-rules). The desktop app shows notifications for events at `NOTIFY_SEVERITY` (`high`) or worse (Windows, and Linux with `notify-send`). For your phone or inbox, add up to five **alert channels** in Settings → Alerts (or the Welcome Wizard): each is ntfy, Discord, Slack, Gotify, a JSON webhook or email, with its own minimum severity (`high` unless you change it), and sends each alert as it happens or a **digest** every so often, daily or weekly. A digest lists what happened since the last one (nothing happened, nothing is sent); critical alerts still go straight away. **Send a test** in its dialog, or `sudo droptrace test-alert N`.

A rule's `alert=always` or `alert=never` overrides the severities, a repeat inside its cooldown doesn't alert again, and you get an "over" alert when an alerting event ends. Alerts are outgoing, so they work behind CGNAT. While the internet is down they wait in a queue and go when it's back, each channel on its own, so one that's failing holds up no other; for alerts **during** a dropout, use a channel on your own network (ntfy, Gotify or a mail server on the LAN). Each one sent or failed is an `ALERT` line in the events log, naming the channel, never its address.

| Type | What it needs |
|---|---|
| ntfy | The topic's URL, like `https://ntfy.sh/your-secret-topic` (or your own server), and an access token if the topic is protected |
| Discord | The channel's webhook URL, `https://discord.com/api/webhooks/…` |
| Slack | The app's incoming webhook URL, `https://hooks.slack.com/services/…` |
| Gotify | `https://gotify.example/message`, and the app's token |
| JSON webhook | A URL that takes a JSON POST ([fields](https://github.com/PaulTizzone/droptrace/wiki/Alerts#json-webhook)) |
| Email | The mail server, its security (STARTTLS on 587 or TLS on 465; plain text only to a server on your own network), a user name and password, From and To |

URLs, tokens and passwords are secrets: kept in `secrets.conf`, never shown by Settings, and never sent anywhere but the server they were saved for. Email works with servers that still take a password: **Gmail** with an [app password](https://myaccount.google.com/apppasswords) (it needs 2-Step Verification), and most others with an app password or their own; **Outlook.com and Hotmail** no longer take one, and **Microsoft 365** turns it off by default from late December 2026. The settings: [Alert channels](configuration.md#alert-channels). Each provider, step by step: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Alerts).

## Prometheus metrics

With `METRICS="on"` the web page serves live numbers at `/metrics` for [Prometheus](https://prometheus.io/) and Grafana, behind the login if there is one: give Prometheus the page's user name and password in its `basic_auth` setting. Metric list and a sample scrape config: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Dashboard-and-Exports#prometheus-metrics).
