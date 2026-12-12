This is everything DropTrace does, in full. The repository README has the short version.


### Monitoring
- **Pings every second** (configurable, 0.5 to 60 s) to several internet targets (Google, Cloudflare and Quad9 by default), your **router**, and the **ISP's first hops** along the route, found automatically by traceroute (up to the first ISP hop and one more). A dropout is only declared when **every** target stops answering, so one target having a bad day doesn't count.
- **IPv6** tested separately when this machine has a public IPv6 address, so an IPv6-only fault shows up on its own.
- **Traceroutes** every 5 minutes, and at the start and end of every dropout, so you have the route at the moment it broke and when it came back. A changed route is logged.
- **DNS checks**: lookups through your own DNS and public servers, so a DNS fault isn't mistaken for a dropout (and you can see whether only your usual DNS is failing).
- **TCP checks**: real connections to port 443, every 30 s and every 2 s during a dropout, to tell a real outage from a network that just drops pings.
- **Public IP**: every change is logged (a new public IP can mean the connection to the ISP was set up again, even if the pings barely blipped), and a trace to your own public IP shows whether it appears to be on your equipment or past it (CGNAT, or a VPN).
- **The monitor's own health**: clock sync (timestamps your ISP can trust), disk space, the computer sleeping or the monitor stopping (gaps are marked as "not monitored", never counted as downtime). On Windows and Linux also network adapters going down and **Wi-Fi** disconnects and signal, so a Wi-Fi fault isn't blamed on the ISP.
- **Interface choice**: test from one network adapter rather than the default route.

### Knowing what's normal for you
- **Baseline**: on first start it measures your connection for about 5 minutes (only while it's healthy) and sets latency and jitter limits for each target from it, so "slow" means slow **for your connection**, not some generic number. It never re-measures by itself; you choose when (`droptrace setup` or **Re-measure** in the app), and you see the old and new numbers first. Standard limits (150 / 400 ms latency, 30 ms jitter) are used if you'd rather not measure.

### Events, incidents and verdicts
- **Event rules**, one line each in [`events.conf`](https://github.com/PaulTizzone/droptrace/blob/main/events.conf), each with a severity (info, low, medium, high, critical). 22 come built in <!-- TODO(check against code): events.conf and Configuration list 23 shipped rules (EVENT_WRONG_NETWORK and EVENT_MONITOR). Confirm the number and the list. -->: a lost ping, losses in a row, latency spikes, severe latency, heavy packet loss, high jitter, dropouts, extended outages, repeated dropouts, router unreachable, IPv6 down, DNS outages, TCP failures, public IP and route changes, adapter down, clock not synced, low disk space, and a web page login lockout. Turn any of them off, change their thresholds, or write your own (in the file or with the editor in the desktop app's Settings).
- **Incidents**: related events roll up into one incident at its highest severity, with every step listed (a lost ping that became a dropout that became an extended outage is **one** incident). Minor events don't clutter the list on their own, and cooldowns stop repeats flooding you.
- **Verdicts**: every dropout is placed by where the pings stopped, from which probes kept answering: **Local network**, **Router to ISP**, **Inside the ISP or beyond**, **Past your network** (no ISP hop answered pings to narrow it down), or **Pings only** (pings failed but TCP connection checks still worked). Each verdict comes with the evidence behind it (replies from each probe, TCP checks that worked), so you, or your ISP, can check the reasoning. A second router or ISP modem behind yours (double NAT) counts as your side, not the ISP's; private addresses after the ISP's first public or CGNAT-range address count as the ISP's.

### Reports and exports
- **ISP fault report (PDF)**: your service details, how it was tested, your baseline against what was observed, a fault summary (counts by severity and location, total downtime, longest outage, time-of-day pattern), what was measured (facts only: times and replies, no verdicts), every incident with its verdict, evidence and traceroute, supporting evidence (public IP and route changes, DNS and TCP failures, speed tests), and per-hop and per-day appendices.
- **Evidence ZIP**: the report plus CSV tables (incidents, events, per-minute stats, speed tests) and every log file.
- **[AI analysis export](Dashboard-and-Exports#ai-analysis-export)**: the data and logs with a guide for an AI assistant (Claude, ChatGPT, Copilot, Gemini…), telling it what was measured and what DropTrace concluded, for a second opinion. Add your router's logs and it lines them up too. Leaves out your name, service number and secrets.
- **CSV, text summary and raw logs** for any period, from the dashboard or the command line (`droptrace export pdf|zip|ai|csv|txt|log`).
- **[DropTrace Viewer](Viewer)**: a **Viewer export** (`droptrace export viewer`) opens on any other computer in the same read-only dashboard, with nothing installed. The Viewer also opens evidence ZIPs and folders of logs.
- **Plain-text daily logs** in a [documented format](https://github.com/PaulTizzone/droptrace/blob/main/docs/log-format.md): every missed ping, every per-minute summary, every dropout and every traceroute, readable without DropTrace. Old days are cleaned up by age, total size or free disk space.

### Dashboard
- **Overview**: up or down right now, the last 24 hours at a glance, a live view of the path from this machine through your router and the ISP's hops to each target, open incidents, latency and loss charts, recent events and checks.
- **Details**: any period from an hour to 90 days, or your own days and times: every number, charts for each probe, a day-by-day table, **Insights** (incidents by severity, a day × hour map of when problems happen, the worst hours), every incident with its traceroute, and past speed tests.
- **Logs** filtered and searchable, and an **Export** page for every download.
- The same page in every edition: in the desktop app's window, or as a read-only web page (off unless you turn it on; HTTPS with a self-signed certificate or your own, and a login, required unless you say otherwise, that locks out repeated wrong passwords). It loads nothing from outside, so it still works during a dropout. Light and dark themes.

### Alerts
- **Desktop notifications** from the tray app (medium and worse by default).
- **Webhooks** to Discord, Slack, ntfy, Gotify or any service that takes a JSON POST (high and worse by default). Alerts raised during a dropout are queued and sent when the connection is back.
- Per-rule overrides (always or never alert), and optional **Prometheus metrics** at `/metrics` on the web page.

### Also
- **Speed test** on demand, through Cloudflare (no account) or a LibreSpeed server you name, for a second network: **Quick** (up to 50 MB, for capped or mobile plans) or **Full** (up to 250 MB, accurate to gigabit), with latency under load. Or through Ookla's Speedtest CLI, if you install it yourself (personal use only; its result page goes in the report). Results go into the logs and the report. It never runs by itself.
- **Profiles** for laptops used on several networks: separate settings, baseline, logs and reports for each, switched by hand.
- **Desktop app extras**: a tray icon that shows the connection's state, a welcome wizard on first launch, and a Settings page that edits the config for you (with an administrator prompt for system changes).
- **Settings in plain text files**, every one documented, or as `DT_` environment variables (handy for Docker). `droptrace check` checks them and shows where each came from.
- **[Configurator](https://github.com/PaulTizzone/droptrace/blob/main/docs/configurator.md)**: a web page with the desktop app's Settings page that makes (or updates) the config files and a Docker Compose file, running entirely in your browser: <https://paultizzone.github.io/DropTrace/configurator/>

