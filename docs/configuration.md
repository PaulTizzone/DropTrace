# Configuration

The programs (CLI, server, Docker and the desktop apps) keep their settings in four files side by side, one `KEY="value"` per line, read as data and never run:

| File | What's in it |
|---|---|
| [`droptrace.conf`](../droptrace.conf) | The core: what to test, timing and thresholds, checks, the web page, logs |
| [`events.conf`](../events.conf) | The [event rules](#event-rules) and where alerts go |
| [`report.conf`](../report.conf) | Optional service details, printed on the ISP report |
| [`secrets.conf`](../secrets.conf) | The alert channels' URLs, tokens and passwords, and `WEB_PASSWORD_HASH` (the web page's password, hashed). Only root / administrators and the service can read it, so other people using the computer can't see them |

> **More detail:** the [Configuration page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Configuration) has the long explanations behind each setting, the baseline's arithmetic, every shipped event rule, the profile rules and everything in each log folder.

Commented copies with every default are in the repo, and every edition writes exactly those files. A setting an edition has no use for is skipped there and kept in the file, never an error. Each file starts with a `CONFIG_VERSION` line: leave it as it is ([Updating](updating.md#what-an-update-changes)). `droptrace check` shows every setting and where it came from. How the files relate and where secrets may live: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Configuration).

**Where settings come from**, last found wins:

1. the built-in default
2. the config files
3. an environment variable named `DT_` plus the setting, e.g. `DT_TARGETS`, `DT_WEB_PORT` or `DT_EVENT_DROPOUT` (the usual way in Docker, handy for a one-off test)

Each [profile](#profiles) has its own four files. `--config FILE` on any command points at a different `droptrace.conf` instead and turns profiles off; the others are read from the same folder. `DT_` variables apply to every profile.

**Changing settings:**

| Edition | How |
|---|---|
| Desktop app | The Settings page (asks for an administrator to save) |
| Any edition, before or after installing | The [Configurator](configurator.md): the same page in your browser, which hands you the files (and a Docker Compose file) to copy on |
| Any program | `sudo droptrace set KEY=value [KEY=value ...]` (Windows: an administrator prompt). Changes only those lines, in whichever file has them, then restarts the service. For secrets, pipe them in: `echo "ALERT_1_URL=..." \| sudo droptrace set --stdin`; for the web page's password, `sudo droptrace web-password`. |
| Anything | Edit the files, then `droptrace check` and `droptrace restart` |
| Docker | `DT_` environment variables in `docker-compose.yml`, then `docker compose up -d` |

Tools that change the files (the Configurator too) only touch the lines for the settings they change: comments, order and line endings are kept.

## Settings

**What to test**

| Setting | Default | What it does |
|---|---|---|
| `TARGETS` | `8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9` | Internet targets, comma-separated, each an IPv4 address with an optional label. A dropout needs **all** of them to fail (`EVENT_DROPOUT` says for how many pings). Use IPs, not hostnames, so a DNS fault can't look like a dropout. Up to 20. |
| `IPV6` | `auto` | `auto` tests IPv6 if this machine has a public IPv6 address. `on` or `off`. |
| `TARGETS6` | `2001:4860:4860::8888 Google, 2606:4700:4700::1111 Cloudflare` | IPv6 targets. An IPv6 dropout needs all of them to fail. |
| `GATEWAY` | `auto` | Your router: `auto` (the default gateway), an IP, or `off`. |
| `LAN_ADDRESSES` | (none) | Devices on your side that a traceroute never shows, to ping as well: up to 5 private IPv4 addresses, each with an optional label, such as a bridged modem (`"192.168.1.2 modem"`). They count as your side in the verdicts, so "the modem answered, the ISP's first hop didn't" is told apart. Not every router passes traffic to a modem's own address: `droptrace check` says when one doesn't answer ([Troubleshooting](troubleshooting.md#a-lan-address-never-answers)). |
| `HOP_COUNT` | `auto` | How many route hops to ping, found by traceroute. `auto` watches up to the first ISP hop (the first public or CGNAT address, past any modem or second router) and one more, at most 6. A number from 1 to 10 watches that many; `0` turns it off. |
| `INTERFACE` | *(empty)* | Interface to test from: `eth0` (Linux), or the adapter's name in Network Connections, like `Ethernet` (Windows). Empty uses the default route. The pings, traceroutes, path MTU test, and DNS, TCP, TLS and public IP checks all use it; the speed test always uses the default route. |
| `TRAFFIC` | `on` | Windows and Linux: this computer's own traffic through the adapter every 10 seconds (the average in and out, and the busiest second), shown beside each dropout. Not other devices on the network. |
| `ADAPTER_HEALTH` | `on` | Windows and Linux: a wired network card's link speed (and on Linux its duplex), the adapter's receive and send errors, and on Linux its link dropping between the 3-second checks. A short drop counts in a dropout's verdict like the adapter going down; errors and speed changes are shown beside the dropout. |
| `ADDRESS_CHANGES` | `on` | Windows and Linux: this computer's IPv4 addresses and IPv6 /64 prefix, and each change (DHCP, a new prefix from the ISP), shown beside a dropout. |

**Timing and thresholds**

| Setting | Default | What it does |
|---|---|---|
| `PING_EVERY` | `1` | Seconds between pings to each target, the router and each hop, from `0.5` to `60`. Rules that count pings count these. |
| `PING_TIMEOUT` | `2` | Seconds to wait for a reply before it counts as lost, `0.1` to `10`. It can be longer than `PING_EVERY` (pings overlap), so slow replies on a busy link aren't counted as lost. |
| `LATENCY_HIGH` | `auto` | Latency in ms that counts as high, for rules that say `LATENCY_HIGH`. `auto` works it out per target from the baseline, or uses 150 ms until there is one. A number always wins. |
| `LATENCY_SEVERE` | `auto` | The same for `LATENCY_SEVERE`; 400 ms until there's a baseline. |
| `JITTER_HIGH` | `auto` | Jitter in ms that counts as high, for rules that say `JITTER_HIGH`. `auto` works it out per target from the baseline, or uses 30 ms until there is one. A number always wins. |
| `DYNAMIC_SETUP` | `on` | Measure the connection for 5 minutes on first start (only while it's healthy) and save a [baseline](#baseline) for the `auto` thresholds. It never re-runs by itself: `droptrace setup` (or Re-measure in the app) does that. |

**Traceroute**

| Setting | Default | What it does |
|---|---|---|
| `TRACE_EVERY` | `300` | Seconds between scheduled traceroutes. One also runs at the start and end of every dropout. |
| `TRACE_MAX_HOPS` | `20` | Maximum hops per traceroute. |

**DNS, TCP and TLS checks**

| Setting | Default | What it does |
|---|---|---|
| `DNS_CHECK_NAMES` | `google.com, cloudflare.com` | Names to look up. A DNS outage needs **all** lookups to fail. |
| `DNS_SERVERS` | `system, 1.1.1.1, 8.8.8.8` | DNS servers to ask. `system` is this machine's own DNS servers. |
| `DNS_EVERY` | `30` | Seconds between DNS checks. `0` turns them off. |
| `TCP_CHECKS` | `1.1.1.1:443, 8.8.8.8:443` | `host:port` pairs to connect to. |
| `TCP_EVERY` | `30` | Seconds between TCP checks. `0` turns them off. |
| `TLS_CHECKS` | `1.1.1.1:443, 8.8.8.8:443` | `host:port` pairs to open a TLS (HTTPS) connection to, the certificate checked as a browser does. A connection that opens but whose handshake stalls or fails is how "some sites won't load" shows up. |
| `TLS_EVERY` | `30` | Seconds between TLS checks. `0` turns them off. |

**Path MTU**

| Setting | Default | What it does |
|---|---|---|
| `MTU_EVERY` | `3600` | Seconds between path MTU tests: IPv4 pings with don't-fragment set, finding the largest packet (576 to 1500 bytes) that gets through to the first target. One also runs shortly after the start; none while a dropout lasts. `0` turns it off. |

**Public IP**

| Setting | Default | What it does |
|---|---|---|
| `PUBLIC_IP_CHECK` | `on` | Ask an outside service for your public IP, log every change, and trace the route to it to see whether it's on your own equipment (CGNAT). `off` if you'd rather nothing contacts a third party (the CGNAT check is off too). |
| `PUBLIC_IP_URLS` | `https://api.ipify.org, https://icanhazip.com` | Services to ask, in order, over HTTPS (`https://` only). Each must reply with just the IP. |
| `PUBLIC_IP_EVERY` | `300` | Seconds between checks. It's also checked as soon as a dropout ends, so the dropout shows the public IP before and after it. |

**Speed test** *(when someone runs one, or on a schedule you turn on)*

| Setting | Default | What it does |
|---|---|---|
| `SPEEDTEST_LIBRESPEED` | `off` | `on` offers a [LibreSpeed](https://github.com/librespeed/speedtest) server for speed tests, beside Cloudflare's. |
| `SPEEDTEST_SERVER` | empty | The LibreSpeed server's address (the folder holding `garbage.php` and `empty.php`). Needed while `SPEEDTEST_LIBRESPEED` is on. |
| `SPEEDTEST_OOKLA` | `off` | `on` offers [Ookla's Speedtest CLI](dashboard.md#ookla-speedtest), which you install yourself, for speed tests. |
| `SPEEDTEST_OOKLA_ACCEPT` | `off` | `on` says you accept Ookla's EULA, Terms and Privacy Policy, so the service's tests can run ([details](dashboard.md#ookla-speedtest)). Personal, non-commercial use only. |
| `SPEEDTEST_OOKLA_SERVER` | empty | An Ookla server's ID to test against (`speedtest --servers` lists nearby ones). Empty lets Ookla pick the nearest. Checked while `SPEEDTEST_OOKLA` is on. |
| `SPEEDTEST_PROVIDER` | `cloudflare` | Whose servers a test uses unless another is picked: `cloudflare`, or `librespeed` or `ookla` while it's turned on. |
| `SPEEDTEST_SCHEDULE` | `off` | `on` runs a test by itself at each of `SPEEDTEST_TIMES` ([details](dashboard.md#scheduled-tests)). Uses data every day. |
| `SPEEDTEST_TIMES` | `07:30, 13:00, 19:30, 21:30` | When, in the logs' time zone: 1 to 8 times, at least 30 minutes apart. |
| `SPEEDTEST_SCHEDULE_TEST` | `quick` | `quick` (up to 50 MB a test: 4 a day is up to 6 GB a month) or `full` (up to 250 MB: up to 30 GB a month). |

**Web page** *(every edition; off unless installed as a server)*

| Setting | Default | What it does |
|---|---|---|
| `WEB_PORT` | `0` | Port for the web page, e.g. `443`. `0` turns it off. Installing with `--server` (or the MSI's `WEB_PORT=443`) sets 443; `--http` sets 80 with `WEB_TLS` off. |
| `WEB_TLS` | `on` | HTTPS, with a [self-signed certificate](server.md#https) unless `WEB_CERT` and `WEB_KEY` name your own. `off` is plain HTTP. |
| `WEB_CERT`, `WEB_KEY` | empty | Your own certificate and key (PEM files the service can read), instead of the self-signed one. Set both. |
| `WEB_REDIRECT_PORT` | `80` | With HTTPS, a plain HTTP port that only sends browsers on to the HTTPS page. `0` turns it off. |
| `WEB_FIREWALL` | `off` | `on` opens the page's ports in Windows Firewall, firewalld or ufw, moves them when they change and closes them on uninstall. `off` leaves the firewall to you. |
| `WEB_BIND` | `0.0.0.0` | Address to listen on. Set one IP to limit it to one network. |
| `WEB_USER`, `WEB_PASSWORD_HASH` | empty | The web page's login. Without both the page doesn't start, unless `WEB_NO_LOGIN` is `yes`. The password is kept only as a salted hash in `secrets.conf`: set both with `droptrace web-password --user NAME`. See [Security](server.md#security). |
| `WEB_TOTP_SECRET`, `WEB_RECOVERY_CODES` | empty | Two-step sign-in for the web page: the authenticator app's secret, and the recovery codes' hashes, in `secrets.conf`. Set up from the web page's Settings or with `droptrace web-mfa setup`, never typed in; `droptrace web-mfa off` empties both. See [Security](server.md#security). |
| `WEB_NO_LOGIN` | `no` | `yes` serves the web page without a login, to anyone who can reach it. Its reports then leave out your service details. |
| `WEB_SETTINGS` | `on` | Someone signed in to the web page can change the settings and profiles, run a speed test and re-measure. A few settings are changed only on the machine ([server](server.md#settings-from-the-web-page)). Needs the login, and systemd or Windows. In Docker, `DT_WEB_SETTINGS=on` has to be set, and Settings shows lines to copy instead of saving ([Docker](docker.md#speed-tests-and-settings-on-the-web-page)). `off`: the page is read-only. Never changed from the page. |
| `WEB_LOGIN_ATTEMPTS` | `5` | Wrong logins from one address before it's locked out. `0` turns the lockout off. |
| `WEB_LOGIN_LOCKOUT` | `1h` | How long it's locked out, and how long wrong logins are remembered (`15m`, `1h`, `1d`...). A right login clears them; restarting the service clears every lockout. |
| `WEB_SESSION_IDLE` | `15m` | Signs the page out after this long with nobody using it (its own refreshes don't count), from `1m` to `24h`. `0` never does, until the browser closes. Restarting the service (an update, or a save from Settings) signs everyone out. |
| `WEB_SESSION_REMEMBER` | `30d` | How long **Remember me** on the sign-in page keeps a browser signed in, used or not, up to `365d`; with two-step sign-in, it isn't asked for a code again until then. `0` takes Remember me off the sign-in page. |
| `WEB_TRUSTED_PROXY` | empty | Reverse proxies in front of the page (IPs or ranges like `192.168.1.0/24`). From them, the visitor's address comes from `X-Forwarded-For`, so the lockout locks out the visitor, not the proxy. |
| `METRICS` | `off` | `on` serves [Prometheus metrics](dashboard.md#prometheus-metrics) at `/metrics`, behind the login if there is one (Prometheus signs in with HTTP basic authentication: its `basic_auth` setting). |

**Logs and cleanup**

| Setting | Default | What it does |
|---|---|---|
| `LOG_DIR` | *(empty)* | Where logs go. Empty uses the standard place ([below](#where-files-go)). A folder of your own must be empty or hold only DropTrace's files, and gets the same locked-down permissions. |
| `KEEP_DAYS` | `90` | Delete days older than this. `0` keeps them forever. |
| `DISK_MIN_FREE` | `10%` | Delete the oldest days when the disk's free space drops below this: a percentage (`10%`) or a size (`500M`, `2G`). `0` turns it off. |
| `MAX_LOG_SIZE` | `0` | The most space the logs may use, e.g. `1G`. `0` means no limit. |
| `TIMEZONE` | *(empty)* | Time zone for timestamps, e.g. `Australia/Sydney`. Empty uses the system's. See [Time zone](#time-zone). |
| `LOGS_READABLE_BY` | `users` | Who can read the logs, live status and settings (they hold your public IP, router and route): `users` (every local user; on Linux the `droptrace-logs` group) or `admins` (only administrators and the service; pair with `TRAY=0`). |

**Updates**

| Setting | Default | What it does |
|---|---|---|
| `UPDATE_CHECK` | `off` | Check for updates and warn about security fixes. `on`: the service and the desktop app ask GitHub every six hours for the latest release. One that fixes a security issue raises the `EVENT_SECURITY_UPDATE` alert; any newer one shows on the dashboard's banner, and the desktop app offers to install it. Checking installs nothing. Setting up a new install asks. See [Updating](updating.md#update-checks). |
| `UPDATE_AUTO` | `off` | Install updates automatically: `security` (only releases that fix a security issue) or `all`. Only for installs made with `install.sh` on systemd or with the Windows MSI; anywhere else it can't be turned on, and DropTrace says why. See [Automatic updates](automatic-updates.md). |
| `UPDATE_WHEN` | `daily 03:00` | When to install: `now` (once found), `daily 03:00` or `weekly sun 03:00`, in the logs' time zone. |
| `UPDATE_SECURITY_NOW` | `on` | Install a security update once it's found, not at `UPDATE_WHEN`. |
| `UPDATE_DELAY` | `3d` | How long a release must have been out before it's installed, `0` to `30d`. Security updates don't wait. |

The four settings of automatic updates are changed only on the computer itself: the web page shows them but can't save them, an imported profile doesn't bring them, and a new profile takes them from the monitored one.

## Time zone

Every time in the logs and reports carries its UTC offset, in the zone the service uses: `TIMEZONE`, or the system's when empty (`TZ` in Docker). The web page and the Viewer show times in that zone too, wherever they're opened. Reports go to your ISP, so use the zone where the service is. Containers and cloud servers are often UTC, and `droptrace check` warns when the zone is UTC only because nothing chose one.

- Linux: `sudo droptrace set TIMEZONE=Australia/Sydney`. Windows: the same as administrator, or the Settings page. Docker: `TZ: "Australia/Sydney"` in `docker-compose.yml`.

Lines already written keep their times and offsets: logs are never rewritten.

## Baseline

With `DYNAMIC_SETUP="on"` (the default), the monitor measures the connection for its first 5 minutes, only while it's healthy (every target answering, under 2% loss), and saves it as `baseline.json` beside the logs. If it isn't healthy it logs `BASELINE postponed` and tries again an hour later. Once measured it **locks in** and never measures again by itself: `droptrace setup` (or Re-measure in the app) shows the old and new numbers and asks first.

**It tells you when measuring again looks worthwhile**, and leaves it to you. That's when a target's typical latency has been at least 50% and 10 ms above its baseline, or as far below it, on each of the last 7 whole days, or when a target has no baseline of its own (one added since). The Overview shows a note, `droptrace status` and `check` say the same, and `EVENT_REMEASURE_SUGGESTED` is raised once per change. If you've changed your plan or equipment, measure again. If you haven't, choose **Keep this baseline**: it shows the change, and the note stays away until the figures move again.

**Measuring again never changes earlier days.** Every baseline is kept with when it came into force, and each day is judged by the one in force at the time. The first also covers any days before it. Reports say when the baseline changed and compare what was seen with each. Up to v0.11.1-beta a replaced baseline wasn't kept, so the oldest one left covers those days.

`LATENCY_HIGH`, `LATENCY_SEVERE` and `JITTER_HIGH` set to `auto` use it per target, so "slow" means slow for that target; a number always wins, and isn't dated: changing it changes how reports judge every day, as changing an [event rule](#event-rules) does. High latency is the largest of 1.5 × the 95th percentile, the median + 30 ms, or 40 ms; severe is the larger of 2.5 × high or 100 ms; high jitter is the larger of 3 × the jitter or 10 ms. What else it records, and how to turn it off: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Configuration#baseline).

## Alerts

In `events.conf`. Every event is logged whatever its severity; these decide which ones tell you ([Alerts](dashboard.md#alerts)).

| Setting | Default | What it does |
|---|---|---|
| `NOTIFY_SEVERITY` | `high` | *Desktop apps:* notifications for events of this severity or worse: `info`, `low`, `medium`, `high`, `critical`, or `off`. |

### Alert channels

Up to five, numbered 1 to 5: Settings → Alerts writes them at the end of `events.conf`, and their secrets in `secrets.conf`. Setting `ALERT_n_TYPE` empty turns channel *n* off.

| Setting | Default | What it does |
|---|---|---|
| `ALERT_n_TYPE` | *(empty: off)* | `ntfy`, `discord`, `slack`, `gotify`, `json` or `email`. |
| `ALERT_n_NAME` | *(the type)* | A label (40 characters at most) for the logs and Settings, used instead of the address. |
| `ALERT_n_SEVERITY` | `high` | Alerts of this severity or worse, or `off` (kept, sends nothing). |
| `ALERT_n_SEND` | `each` | `each` as it happens, or a digest: `every 30m`, `every 2h` (5 minutes to a week), `daily 08:00`, `weekly mon 08:00`, in the logs' time zone. Critical alerts still go straight away. |
| `ALERT_n_URL` | | *Secret.* The webhook's address. |
| `ALERT_n_TOKEN` | | *Secret, optional.* An ntfy access token or a Gotify app token. |
| `ALERT_n_SMTP_HOST`, `ALERT_n_SMTP_PORT` | port 587, 465 or 25 | *Email:* the mail server, and its port when it isn't the usual one for `ALERT_n_SMTP_TLS`. |
| `ALERT_n_SMTP_TLS` | `starttls` | *Email:* `starttls`, `tls`, or `none`: only to a server on your own network, checked on the address it really is, and never with a password. The server's certificate is always checked. |
| `ALERT_n_SMTP_USER` | | *Email:* the sign-in, usually your address. Empty: no sign-in. |
| `ALERT_n_PASSWORD` | | *Secret. Email:* the mail server's password (Gmail: an app password). |
| `ALERT_n_FROM`, `ALERT_n_TO` | | *Email:* the address alerts come from, and up to 10 to send to, comma-separated. |

From the web page, changing a channel's server or type needs its saved password or token typed again, so a saved one only ever goes where it was saved for. In Docker, put each secret in `.env` (the top of `docker-compose.yml` says how).

## Event rules

Also in `events.conf`, one rule per line:

```
EVENT_<NAME>="severity | watch | condition [| options]"
```

The name becomes the title (`EVENT_CONSECUTIVE_LOSS` is "Consecutive loss"), so you can add your own with any name. Set a rule's severity to `off` to turn it off; to remove one of your own, delete its line (or `set EVENT_NAME=`).

| Part | Choices |
|---|---|
| severity | `info`, `low`, `medium`, `high`, `critical`, `off` |
| watch | `any target`, `all targets`, `target <ip>`, `router`, `lan <ip>`, `any lan`, `hop <n>`, `any hop`, `internet`, `ipv6`, `dns`, `tcp`, `tls`, `public ip`, `mtu`, `route`, `adapter`, `system` |
| condition | `N lost [in a row \| within T]`, `N replies over <ms \| LATENCY_HIGH \| LATENCY_SEVERE> [...]`, `loss over X% for T`, `latency over ... for T`, `jitter over ... for T`, `down for T`, `N dropouts within T`, `fails`, `all lookups fail`, `system fails`, `any check fails`, `changes`, `goes down`, `clock not synced`, `disk below DISK_MIN_FREE`, `monitor starts or stops`, `web login locked out`, `re-measure suggested`, `security update available`, `update installed`, `update failed`, `update held back`, `not this profile's network` |
| options | `alert=always` or `alert=never`, `cooldown=T` |

Times look like `30s`, `5m`, `1h`. 30 rules ship: lost pings, losses in a row, latency spikes, severe latency, heavy packet loss, high jitter, dropouts, extended outages, repeated dropouts, router unreachable, LAN address unreachable (`LAN_ADDRESSES`), IPv6 down, DNS outages, TCP and TLS failures, public IP, path MTU and route changes, adapter down, clock not synced, low disk space, monitor start/stop, web lockouts, a suggested re-measure, a security update, and an automatic update installed, failed or held back. The full list with each rule's default line: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Configuration#event-rules).

`EVENT_DROPOUT` is special: it decides when the internet counts as down (uptime, the report's dropout list, the verdicts), so it can't be turned off and must be `all targets | N lost in a row` (3 unless you change it). Only a logged dropout counts as time down: fewer lost in a row is packet loss.

## Service details

In `report.conf`, all optional, printed at the top of the ISP report: `CUSTOMER_NAME`, `ISP_NAME`, `SERVICE_ID` (service or account number), `CONNECTION_TYPE` (any text: FTTP / FTTH, VDSL, HFC / Cable, 5G home internet...), and `PLAN_DOWN` and `PLAN_UP` (your plan's speeds in Mbps, also printed beside the speed tests). The desktop apps ask for them in the [welcome wizard](dashboard.md#welcome-wizard) and under Settings → **Your service**, where Connection type suggests common types as you type and takes anything else too.

The steps you've tried (restarting the modem, another cable and so on), the conditions at the time and your notes go in the dashboard's [Diagnostics tab](dashboard.md#diagnostics), not in `report.conf`.

## Removed in v1.0

`DROP_AFTER` (now `EVENT_DROPOUT`), `DEGRADED_LOSS`, `DEGRADED_LATENCY`, `DEGRADED_JITTER` (now the quality rules, `LATENCY_HIGH` and `JITTER_HIGH`), `WEBHOOK_URL`, `WEBHOOK_SEVERITY`, `WEBHOOK_FORMAT` and `WEBHOOK_EVENTS` (now the [alert channels](#alert-channels): set channel 1 up in Settings → Alerts), `TARGET` (use `TARGETS`), `TRACE_PROTOCOL`, and `EVENT_WRONG_NETWORK` (the wrong-network warning is gone: [profiles](#profiles) are chosen by hand), and `STEP_RESTARTED`, `STEP_OTHER_CABLE`, `STEP_WIRED`, `STEP_NBN_LIGHTS`, `STEP_DEVICES_OFF` and `STEPS_OTHER` (now the [Diagnostics tab](dashboard.md#diagnostics)). They're ignored, and `check` says so. To take their lines out of the files, with the help DropTrace wrote above them: **Remove …** on the note at the top of Settings, or `sudo droptrace set --clear-removed` (Windows, as administrator: `droptrace.exe set --clear-removed`). Any that hold your own dates or notes are shown first, and it asks before removing them (`--yes` doesn't ask). Your own comments stay. Names DropTrace doesn't know at all (perhaps a typo) stay, with their note.

## Profiles

For separate tests on one computer, such as before and after a new modem, or another set of targets. Each profile has its own settings and logs, so one test's results never land in another's evidence.

DropTrace is made for a computer that stays in one place on one network. It doesn't check which network it's on: if the computer moves, results go on into the active profile's logs, so switch profiles first.

- One profile is **active** at a time, and the service monitors that one. `default` always exists and can't be renamed or deleted. Names use letters, numbers, `-` and `_` (at most 32).
- A new profile copies the active one's settings, except `LOG_DIR`. You choose the active one; switching restarts the service.
- Cleanup covers every profile's logs; deleting a profile keeps its logs unless you ask. More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Configuration#profiles).

```bash
droptrace profile list                        # * marks the active one
sudo droptrace profile new NewModem           # copies the active profile's settings (--blank: the standard ones)
sudo droptrace --profile NewModem set "TARGETS=1.1.1.1, 9.9.9.9"
sudo droptrace profile use NewModem           # monitor NewModem from now on (restarts the service)
droptrace --profile default export pdf --days 30
sudo droptrace profile rename NewModem Modem2
sudo droptrace profile delete Modem2          # --logs also deletes its logs
```

### Moving to another computer

Every edition uses the same files, so a profile moves with its history. On the old computer, make a [Viewer export](viewer.md#make-a-viewer-export) (`droptrace export viewer --days 90`). On the new one:

```bash
sudo droptrace import droptrace-viewer.zip    # a new profile named after the old computer (--name NAME for another)
droptrace --profile office-pc check
sudo droptrace profile use office-pc
```

In the desktop app, **Profiles → Import…** does the same. Logs are copied byte for byte, with the Diagnostics entries and their photos, and every file must match the export's manifest, or nothing is imported. Settings come too, except the web page's settings and login, the alert channels and `LOG_DIR`: set those again. In Docker, unzip on the host ([Docker profiles](docker.md#profiles)). Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Configuration#moving-to-another-computer).

## Where files go

| | Linux | Windows |
|---|---|---|
| Config | `/etc/droptrace/profiles/<profile>/` | `C:\ProgramData\DropTrace\profiles\<profile>\` |
| Active profile's name | `/etc/droptrace/profile` | `C:\ProgramData\DropTrace\profile` |
| Web page certificate (self-signed) | `/etc/droptrace/web-cert.pem`, `web-key.pem` | `C:\ProgramData\DropTrace\web-cert.pem`, `web-key.pem` |
| Logs and data (the service's; readable by the `droptrace-logs` group) | `/var/log/droptrace/<profile>/` | `C:\ProgramData\DropTrace\logs\<profile>\` |
| Program | `/usr/local/bin/droptrace` (and `droptrace-gui`; OpenRC, runit and SysV services run `/usr/local/lib/droptrace/droptrace-service`) | `C:\Program Files\DropTrace\` (`droptrace.exe`, `droptrace-gui.exe`, `WebView2Loader.dll`) |
| Service | `/etc/systemd/system/droptrace.service`, `/etc/init.d/droptrace` or `/etc/sv/droptrace/` | Windows service `droptrace` |
| What installed DropTrace (`installed-by`) | `/etc/droptrace/installed-by` | `C:\ProgramData\DropTrace\installed-by` |
| [Automatic updates](automatic-updates.md), only while they're on | `/etc/systemd/system/droptrace-update.timer`, `droptrace-update.service` | Scheduled task `DropTrace automatic updates` |
| What the updater knows | `/var/lib/droptrace/auto-update.json` | `C:\ProgramData\DropTrace\auto-update.json` |
| Service output (OpenRC, SysV) | `/var/log/droptrace.service.log` | Event log: Application, source `droptrace` |
| Docker | `/config/profiles/<profile>/` (optional, read-only), logs in `/data/<profile>/`, the web page's certificate in `/data`; `DT_PROFILE` picks the profile ([Docker](docker.md#profiles)) | |
| Desktop app in user mode (Flatpak) | `~/.config/droptrace/profiles/<profile>/`, logs in `~/.local/state/droptrace/<profile>/` | |

`<profile>` is `default` unless you've made others ([Profiles](#profiles)). The log folder also holds the live status, the baseline, saved speed tests, remembered networks and the settings the monitor last started with (never a secret's value): the list is in the [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Configuration#where-files-go).
