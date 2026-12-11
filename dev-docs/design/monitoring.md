# Monitoring: verdicts, CGNAT, events, alerts, speed test

## Verdicts (where the pings stopped during a dropout)

From what kept answering; hops must have answered reliably in the 10 minutes before.
- Private hops past the router and **before** the first public or CGNAT-range (100.64.0.0/10) hop (ISP modem, a second router) are the customer's side: one going quiet = **Local network**.
- The first public or CGNAT-range hop is the ISP, and so is every hop after it, private addresses included (ISPs often number core routers privately).
- Router side up but the first ISP hop down = **Router to ISP**; a later ISP hop down, or all up = **Inside the ISP or beyond**; your side up but no ISP hop answering reliably beforehand = **Past your network** (layer `beyond`: could be the line or the ISP).
- Layer keys: lan, line, isp, beyond, icmp, unknown (plus ongoing in reports); names in `layerNames` and the dashboard's LAYERS.
- TCP checks run every 2 s during a dropout; "Pings only" needs ≥2 checks and a majority working.
- Every verdict carries its evidence (replies per probe during the dropout, TCP x/y, window) in the events log, dashboard, PDF, text summary and CSVs. Texts state replies per probe and where the pings appear to have stopped, nothing more. Each probe's pings are separate packets, so the verdict text says when the probe that placed it answered some of its pings, or a later hop kept answering: possible packet loss or rate limiting, not an outage (#42). The evidence stays numbers only (replies per probe, the targets' total, TCP), as What was measured shows it (#44). The dashboard card, PDF and text report head this "Where the pings stopped" with the same note (`PingNote`, `PING_NOTE`).
- A hop whose address changes keeps its reply history. Verdicts already in the logs keep their old wording.
- Wi-Fi and adapter events (#21 for Linux): one loop for both (engine/linkwatch.go: every 3 s, adapters that have carried a default route, `INTERFACE` respected; Wi-Fi every 10 s), so both write the same ADAPTER and WIFI lines. Windows reads GetAdaptersAddresses and the WLAN API; Linux reads /sys/class/net (type 1 only: no loopback or tunnels; VPN-named adapters skipped on both; operstate, or carrier when it's unknown), /proc/net/route and ipv6_route, and nl80211 over generic netlink (standard library: the SSID from GET_INTERFACE, the access point's signal from a GET_STATION dump), no rights needed. Signal as a percentage on Windows' scale (-100 dBm 0%, -50 dBm 100%). macOS has none.
- Ping replies count only from the address pinged; ICMP errors must quote a packet sent to it; random echo ID.

## CGNAT check

- A hop in 100.64.0.0/10 proves nothing (ISPs use it internally for public-IP customers too): labelled "shared range", never called CGNAT.
- When the public IP is first seen or changes (and hourly while unknown), trace the route to that public IP (≤8 hops, raw ICMP; not in user mode; off with PUBLIC_IP_CHECK=off). The public IP answering before any ISP address = "no" (on your own equipment). An ISP address first = "yes" (CGNAT, or a VPN on the machine). Nothing past your network answering = unknown.
- Status `cgnat` + `cgnat_detail`; Overview "CGNAT: Looks like it/No"; logs `CGNAT:` / `NO CGNAT:`; event "Public IP past your equipment (looks like CGNAT)" only on yes (a VPN or a proxy in front of the IP service looks the same: #43). No claim about incoming connections.

## Event rules (events.conf)

`EVENT_<NAME>="severity | watch | condition [| options]"`. The name becomes the title (CONSECUTIVE_LOSS → "Consecutive loss"). Users add their own with any name; severity `off` disables; custom rules are removed with `set EVENT_NAME=`. Rule sentences and checks come from Go.
- severity: info, low, medium, high, critical
- watch: any target, all targets, target <ip>, router, hop <n>, any hop, internet, ipv6, dns, tcp, public ip, route, adapter (Windows and Linux), system
- condition: `N lost [in a row | within Ts]`; `N replies over Xms|LATENCY_HIGH|LATENCY_SEVERE [in a row | within Ts]`; `loss over X% for T`; `latency over Xms|LATENCY_HIGH|LATENCY_SEVERE for T`; `jitter over Xms|JITTER_HIGH for T`; `down for T`; `N dropouts within T`; `fails`, `all lookups fail`, `system fails`, `any check fails`, `changes`, `goes down`, `clock not synced`, `disk below DISK_MIN_FREE`, `monitor starts or stops`, `web login locked out`
- options: `alert=always|never`, `cooldown=5m`
- EVENT_DROPOUT defines when the internet counts as down (uptime, reports, verdicts); it can't be off and must be `all targets | N lost in a row`.

The 23 defaults are written by `default-config events` (events.conf in the repo shows them).

Behaviour: incidents escalate (packet lost → consecutive loss → dropout → extended outage) and show as one incident at its highest severity with the steps listed. Low and info events don't open an incident: they join an open one, or are held 2 minutes and become its opening steps if something medium or worse follows. Incidents close 60 s after the last event. Target losses during a dropout aren't separate events. Every event is logged; the dashboard and alerts are throttled by cooldown (default 5 m). Event lines: `[2026-12-04 10:15:02 +1100] EVENT medium Consecutive loss: 8.8.8.8, 4 lost in a row (4s)` and `EVENT END high Dropout: down for 42s, verdict: router to isp`.

## Alerts

- Desktop notifications from the tray app: NOTIFY_SEVERITY="medium". More than 3 at once become one summary.
- Webhooks: WEBHOOK_SEVERITY="high" (Discord, Slack, ntfy, Gotify, JSON); queued during dropouts; HTTPS→HTTP redirects refused; the URL kept out of errors. "Test the saved one" in Settings goes through the admin prompt. `check` warns about an http:// webhook off the LAN. DNS, TCP and public IP events during a dropout never alert.
- Dashboard banner (open incidents of medium or worse) and incidents list. Notes kept in the status (last 50).

## Speed test

- Cloudflare's speed.cloudflare.com endpoints, no account; or LibreSpeed (#39) at `SPEEDTEST_SERVER`, a server the person names (their own or one they trust; no public list or automatic choice, so no new outbound call): GET `garbage.php?ckSize=N` (whole MiB, read no further than asked), POST and GET `empty.php`, each with a fresh `r=`; first request 1 MiB. `http://` allowed (`check` warns). `SPEEDTEST_PROVIDER` (cloudflare | librespeed) is the default; the card offers both when a server is set, and `--provider` picks in a terminal. Off by default, on demand only (`droptrace speedtest [--quick] [--provider P] [--json] [--no-save]`, desktop buttons; not the web page).
- Quick (cap 50 MB) and Full (cap 250 MB); the cap covers the whole run, 60% download. Adaptive: request sizes from 256 KB doubling to 8 MiB both ways (the public endpoint refused some larger downloads with 403, #10), 6 parallel connections, 1-second slices; stops when two slices agree within ~5%, at 8 s, or at the cap. A 403 or 429 after at least one slice stops the phase and keeps what was measured; any run that stops before settling is flagged "capped: real speed may be higher". A failure names the mode and how far it got. Latency under load and wired/Wi-Fi shown with each result.
- Uses the default route (ignores INTERFACE; agreed for v1).
- Results stored as info events and in speedtests.json; in the report. The SPEEDTEST line ends `server <Provider> <server>` (the provider one word).
- **From the desktop app (#36):** the app never runs the test or asks for UAC/pkexec. It writes a request file (random 32-hex name, `{"test":"quick|full|stop","provider":"cloudflare|librespeed"}`; no provider means `SPEEDTEST_PROVIDER`) to the requests folder; the service (`WatchSpeedRequests`, only in `droptrace service`) runs the test and records it itself, so only its own measurements go into the evidence. Requests: Windows `C:\ProgramData\DropTrace\requests` (Users add files, can't list; the service SID reads and deletes; none with `LOGS_READABLE_BY=admins`); Linux `/var/lib/droptrace/requests` (droptrace:droptrace-logs 1730, or 0700 with admins; made by `FixServiceOwnership`). The service opens requests with `OpenNoFollow`, reads 256 bytes, ignores anything but the test and the provider, deletes them, and ignores any older than a minute. Never a server address: those come from the program and config. One test at a time; a request while one runs is ignored. Another within 5 minutes isn't refused: the window warns and the person accepts or cancels. Progress goes to `.speedtest.json` in the log folder (state, phase, Mbps, fraction, error, result, saved), which `/app/speedtest` reads. In user mode the app's own monitor runs it in-process. Baselines still save through the admin prompt.
- **Update checks (#48)** go the same way: the desktop app's checks (`update.Check`, reported through `update.Reporter`) write `{"update":{"asked":bool,"result":"current|available|failed","latest":"vX.Y.Z[-pre]"}}`; the service checks every field (the version against a pattern, no free text), words the `UPDATE CHECK` line itself, and logs at most one a minute. In user mode the app's own monitor logs it directly.
- **#10:** requests capped at 8 MiB and refusals kept as capped; still to retest Full from a stable connection.
