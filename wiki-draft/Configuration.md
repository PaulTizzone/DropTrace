The programs (CLI, server, Docker and the desktop apps) keep their settings in four files side by side, one `KEY="value"` per line, read as data and never run:

| File | What's in it |
|---|---|
| [`droptrace.conf`](https://github.com/PaulTizzone/droptrace/blob/main/droptrace.conf) | The core: what to test, timing and thresholds, checks, the web page, logs |
| [`events.conf`](https://github.com/PaulTizzone/droptrace/blob/main/events.conf) | The [event rules](#event-rules) and where alerts go |
| [`report.conf`](https://github.com/PaulTizzone/droptrace/blob/main/report.conf) | Optional service details printed on the ISP report |
| [`secrets.conf`](https://github.com/PaulTizzone/droptrace/blob/main/secrets.conf) | `WEBHOOK_URL` and `WEB_PASSWORD_HASH` (the web page's password, hashed). Only root / administrators and the service can read it, so other people using the computer can't see them |

Commented copies with every default are in the repo, and every edition writes exactly those files when it creates them. Each setting has a home file; one found in another still counts, except that a secret found in a file anyone can read is pointed out by `check` and moved to `secrets.conf` by the next save. A setting an edition has no use for (`UPDATE_CHECK` outside the desktop app; the traceroute settings in user mode; `WEB_FIREWALL` and `EVENT_WRONG_NETWORK` in Docker) is skipped there and kept in the file, never an error, so the same files work after a swap. `droptrace check` lists the ones you've changed from their defaults, and points out settings removed in v1.0.

Each file starts with a `CONFIG_VERSION` line, its format: leave it as it is. A DropTrace that finds another format refuses the file and says why: see [Updating](Updating-and-Uninstalling#what-an-update-changes).

**Where settings come from**, last found wins:

1. the built-in default
2. the config files
3. an environment variable named `DT_` plus the setting, e.g. `DT_TARGETS`, `DT_WEB_PORT` or `DT_EVENT_DROPOUT` (the usual way in Docker, handy for a one-off test, and set by RMM scripts)

Each [profile](#profiles) has its own four files. `--config FILE` on any command points at a different `droptrace.conf` instead and turns profiles off; the others are read from the same folder. `DT_` variables apply to every profile.

**Changing settings:**

| Edition | How |
|---|---|
| Desktop app | The Settings page (asks for an administrator to save) |
| Any edition, before or after installing | The [Configurator](https://github.com/PaulTizzone/droptrace/blob/main/docs/configurator.md): the same page in your browser, which hands you the files (and a Docker Compose file) to copy on |
| Any program | `sudo droptrace set KEY=value [KEY=value ...]` (Windows: an administrator prompt). Changes only those lines, in whichever file has them, then restarts the service. For secrets, pipe them in: `echo "WEBHOOK_URL=..." \| sudo droptrace set --stdin`; for the web page's password, `sudo droptrace web-password`. |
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
| `HOP_COUNT` | `auto` | How many route hops to ping, found by traceroute. `auto` watches up to the first ISP hop (the first public or CGNAT address, past any modem or second router) and one more, at most 6. A number from 1 to 10 watches that many; `0` turns it off. |
| `INTERFACE` | *(empty)* | Interface to test from: `eth0` (Linux), or the adapter's name in Network Connections, like `Ethernet` (Windows). Empty uses the default route. The pings, traceroutes, DNS, TCP and public IP checks all use it; the speed test always uses the default route. |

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

**DNS and TCP checks**

| Setting | Default | What it does |
|---|---|---|
| `DNS_CHECK_NAMES` | `google.com, cloudflare.com` | Names to look up. A DNS outage needs **all** lookups to fail. |
| `DNS_SERVERS` | `system, 1.1.1.1, 8.8.8.8` | DNS servers to ask. `system` is this machine's own DNS servers. |
| `DNS_EVERY` | `30` | Seconds between DNS checks. `0` turns them off. |
| `TCP_CHECKS` | `1.1.1.1:443, 8.8.8.8:443` | `host:port` pairs to connect to. |
| `TCP_EVERY` | `30` | Seconds between TCP checks. `0` turns them off. |

**Public IP**

| Setting | Default | What it does |
|---|---|---|
| `PUBLIC_IP_CHECK` | `on` | Ask an outside service for your public IP, log every change, and trace the route to it to see whether it's on your own equipment (CGNAT). `off` if you'd rather nothing contacts a third party (the CGNAT check is off too). |
| `PUBLIC_IP_URLS` | `https://api.ipify.org, https://icanhazip.com` | Services to ask, in order, over HTTPS (`https://` only). Each must reply with just the IP. |
| `PUBLIC_IP_EVERY` | `300` | Seconds between checks. |

**Speed test** *(only when someone runs one)*

| Setting | Default | What it does |
|---|---|---|
| `SPEEDTEST_LIBRESPEED` | `off` | `on` offers a [LibreSpeed](https://github.com/librespeed/speedtest) server for speed tests, beside Cloudflare's. |
| `SPEEDTEST_SERVER` | empty | The LibreSpeed server, your own or one you trust: the address of the folder holding `garbage.php` and `empty.php`, e.g. `https://speed.example.com/backend/`. Needed, and checked, while `SPEEDTEST_LIBRESPEED` is on. `http://` works, but `check` warns that anything on the way could change the result. |
| `SPEEDTEST_OOKLA` | `off` | `on` offers [Ookla's Speedtest CLI](Dashboard-and-Exports#ookla-speedtest), which you install yourself, for speed tests. |
| `SPEEDTEST_OOKLA_ACCEPT` | `off` | `on` says you've read and accept Ookla's EULA, Terms of Use and Privacy Policy, so DropTrace passes your acceptance to the CLI with each test. The service's tests need it: nobody can answer the CLI's question as the service's account. Ookla's licence is for personal, non-commercial use on a personal computer. |
| `SPEEDTEST_OOKLA_SERVER` | empty | An Ookla server's ID to test against (`speedtest --servers` lists nearby ones). Empty lets Ookla pick the nearest. Checked while `SPEEDTEST_OOKLA` is on. |
| `SPEEDTEST_PROVIDER` | `cloudflare` | Whose servers a test uses unless another is picked: `cloudflare`, or `librespeed` or `ookla` while it's turned on. |

**Web page** *(every edition; off unless installed as a server)*

| Setting | Default | What it does |
|---|---|---|
| `WEB_PORT` | `0` | Port for the read-only web page, e.g. `443`. `0` turns it off. Installing with `--server` (or the MSI's `WEB_PORT=443`) sets 443; `--http` sets 80 with `WEB_TLS` off. |
| `WEB_TLS` | `on` | HTTPS, with a [self-signed certificate](Server#https) unless `WEB_CERT` and `WEB_KEY` name your own. `off` is plain HTTP. |
| `WEB_CERT`, `WEB_KEY` | empty | Your own certificate and key (PEM files the service can read), instead of the self-signed one. Set both. |
| `WEB_REDIRECT_PORT` | `80` | With HTTPS, a plain HTTP port that only sends browsers on to the HTTPS page. `0` turns it off. |
| `WEB_FIREWALL` | `off` | `off` leaves the firewall to you. `on` (`install --firewall`, MSI `WEB_FIREWALL=on`) opens the page's ports in the firewall (Windows Firewall on private and domain networks; firewalld, or ufw when active, on Linux; with only nftables or iptables it prints the commands to run), moves them when they change, and closes them when turned off or on uninstall. |
| `WEB_BIND` | `0.0.0.0` | Address to listen on. Set one IP to limit it to one network. |
| `WEB_USER`, `WEB_PASSWORD_HASH` | empty | The web page's login. The page needs both: without them it doesn't start, unless `WEB_NO_LOGIN` is `yes`. `WEB_USER` may be set first on its own (the page stays off until the password comes). The password is kept only as a salted hash, in `secrets.conf`: set both with `droptrace web-password --user NAME` (or `set WEB_PASSWORD=...`, which saves its hash), or paste in a hash it made. Docker's `DT_WEB_PASSWORD` may be the password itself; it's hashed in memory, never saved. See [Security](Server#security). |
| `WEB_NO_LOGIN` | `no` | `yes` serves the web page without a login, to anyone who can reach it. Its reports then leave out your service details. |
| `WEB_LOGIN_ATTEMPTS` | `5` | Wrong logins from one address before it's locked out. `0` turns the lockout off. |
| `WEB_LOGIN_LOCKOUT` | `1h` | How long it's locked out, and how long wrong logins are remembered (`15m`, `1h`, `1d`...). A right login clears them; restarting the service clears every lockout. |
| `WEB_TRUSTED_PROXY` | empty | Reverse proxies in front of the page (IPs or ranges like `192.168.1.0/24`). From them, the visitor's address comes from `X-Forwarded-For`, so the lockout locks out the visitor, not the proxy. |
| `METRICS` | `off` | `on` serves [Prometheus metrics](Dashboard-and-Exports#prometheus-metrics) at `/metrics`, behind the login if there is one. |

**Logs and cleanup**

| Setting | Default | What it does |
|---|---|---|
| `LOG_DIR` | *(empty)* | Where logs and report data go. Empty uses the standard place (below). On Windows, `%VARIABLES%` work, and a folder of your own must be empty or hold only DropTrace's files: it's given the same locked-down permissions as the standard one (`check` says if it can't be). |
| `KEEP_DAYS` | `90` | Delete days older than this. `0` keeps them forever. |
| `DISK_MIN_FREE` | `10%` | Delete the oldest days when the disk's free space drops below this: a percentage (`10%`) or a size (`500M`, `2G`). `0` turns it off. |
| `MAX_LOG_SIZE` | `0` | The most space the logs may use, e.g. `1G`. `0` means no limit. |
| `TIMEZONE` | *(empty)* | Time zone for timestamps, e.g. `Australia/Sydney`. Empty uses the system's. See [Time zone](#time-zone). |
| `LOGS_READABLE_BY` | `users` | Who can read the logs, the live status and the settings (they hold your public IP, router, route and Wi-Fi name). `users`: on Windows every local user, on Linux the `droptrace-logs` group (desktop app users are added to it). `admins`: only administrators (root) and the service, for shared or managed machines. The tray app and dashboard window then only say that administrators can read the logs, so pair it with `TRAY=0`; `check` warns when the tray app still starts at sign-in. The scripts have it too (`droptrace-scripts.conf`). |

**Updates** *(desktop apps only)*

| Setting | Default | What it does |
|---|---|---|
| `UPDATE_CHECK` | `off` | `on`: the desktop app asks GitHub once a day for a new release and offers it. The service never goes online for this. See [Updating](Updating-and-Uninstalling). |

## Time zone

Every time in the logs and reports carries its UTC offset, in the zone the service uses: `TIMEZONE`, or the system's when it's empty (`TZ` in Docker). Reports go to your ISP, so use the time zone where the service is. When the zone is UTC only because nothing chose one, `droptrace check`, `status`, the install and the container's start warn, and the Settings page says so beside **Time zone for logs**. Containers and cloud servers are often UTC.

- Linux: `sudo droptrace set TIMEZONE=Australia/Sydney` (it restarts the service).
- Windows: `droptrace set TIMEZONE=Australia/Sydney` in a terminal run as administrator, or the Settings page.
- Docker: `TZ: "Australia/Sydney"` in `docker-compose.yml`, then `docker compose up -d` ([Docker](Docker)).

Lines already written keep their times and offsets: logs are never rewritten. Reports and the dashboard read across the change, since each line says its offset.

## Baseline

With `DYNAMIC_SETUP="on"` (the default), the monitor measures the connection from its own pings for its first 5 minutes (long enough for 250 pings to each target, up to 30 minutes if `PING_EVERY` is slow), but only while it's healthy: every target answering, under 2% loss, no wild swings. It saves the result as `baseline.json` beside the logs. If the connection isn't healthy then, it logs `BASELINE postponed` and tries again an hour later (and at every start) until it succeeds once. Then it **locks in**: it never measures again by itself. `droptrace setup` (or Re-measure in the app) measures again, shows the old and new numbers, and asks before saving.

For each target, your router, the watched hops and the internet as a whole it records the median, 95th percentile and jitter, and works out:

| | |
|---|---|
| High latency | the largest of 1.5 × the 95th percentile, the median + 30 ms, or 40 ms |
| Severe latency | the larger of 2.5 × high, or 100 ms |
| High jitter | the larger of 3 × the jitter, or 10 ms |

The floors stop a baseline taken on a quiet afternoon from turning ordinary evening congestion into high latency. The number of pings measured is shown with the baseline, in `check` and in the PDF.

`LATENCY_HIGH="auto"`, `LATENCY_SEVERE="auto"` and `JITTER_HIGH="auto"` use these per target, so a rule like `1 reply over LATENCY_HIGH` means "slow for this target". A number set in any of them always wins. The baseline also records DNS lookup and TCP connect times, whether IPv6 works, CGNAT, the first hop past your network, and whether the connection is wired or Wi-Fi. `droptrace check` shows it. Turn it off with `DYNAMIC_SETUP="off"`, `install --no-dynamic-setup`, the MSI's `DYNAMIC_SETUP=off`, or `DT_DYNAMIC_SETUP=off` in Docker.

## Alerts

In `events.conf`, except the webhook URL, which is in `secrets.conf`. Every event is logged whatever its severity; these decide which ones tell you.

| Setting | Default | What it does |
|---|---|---|
| `NOTIFY_SEVERITY` | `medium` | *Desktop apps:* notifications for events of this severity or worse: `info`, `low`, `medium`, `high`, `critical`, or `off`. |
| `WEBHOOK_SEVERITY` | `high` | [Webhook alerts](Dashboard-and-Exports#webhooks) for events of this severity or worse, or `off`. |
| `WEBHOOK_URL` | *(empty)* | Where to send webhook alerts. Empty turns them off. In `secrets.conf`: the Settings page never shows it, only whether one is saved, and replaces it when you type a new one. |
| `WEBHOOK_FORMAT` | `auto` | `auto` (worked out from the URL), `discord`, `slack`, `ntfy`, `gotify` or `json`. |

## Event rules

Also in `events.conf`, one rule per line:

```
EVENT_<NAME>="severity | watch | condition [| options]"
```

The name becomes the title (`EVENT_CONSECUTIVE_LOSS` is "Consecutive loss"), so you can add your own with any name. Set a rule's severity to `off` to turn it off; to remove one of your own, delete its line (or `set EVENT_NAME=`).

| Part | Choices |
|---|---|
| severity | `info`, `low`, `medium`, `high`, `critical`, `off` |
| watch | `any target`, `all targets`, `target <ip>`, `router`, `hop <n>`, `any hop`, `internet`, `ipv6`, `dns`, `tcp`, `public ip`, `route`, `adapter` (Windows and Linux), `system` |
| condition | `N lost [in a row \| within T]`, `N replies over <ms \| LATENCY_HIGH \| LATENCY_SEVERE> [in a row \| within T]`, `loss over X% for T`, `latency over <ms \| LATENCY_HIGH \| LATENCY_SEVERE> for T`, `jitter over <ms \| JITTER_HIGH> for T`, `down for T`, `N dropouts within T`, `fails`, `all lookups fail`, `system fails`, `any check fails`, `changes`, `goes down`, `clock not synced`, `disk below DISK_MIN_FREE`, `monitor starts or stops`, `web login locked out`, `not this profile's network` (router only) |
| options | `alert=always` or `alert=never` (ignore the severity settings), `cooldown=T` (quiet time before it shows or alerts again) |

Times look like `30s`, `5m`, `1h`. Counted conditions count pings, one every `PING_EVERY`. The shipped rules:

| Rule | Default |
|---|---|
| `EVENT_PACKET_LOST` | `low \| any target \| 1 lost` |
| `EVENT_CONSECUTIVE_LOSS` | `medium \| any target \| 4 lost in a row` |
| `EVENT_LATENCY_SPIKE` | `low \| any target \| 1 reply over LATENCY_HIGH` |
| `EVENT_REPEATED_LATENCY_SPIKES` | `medium \| any target \| 4 replies over LATENCY_HIGH within 60s` |
| `EVENT_SEVERE_LATENCY` | `high \| internet \| latency over LATENCY_SEVERE for 2m` |
| `EVENT_HEAVY_PACKET_LOSS` | `high \| internet \| loss over 10% for 5m` |
| `EVENT_HIGH_JITTER` | `low \| internet \| jitter over JITTER_HIGH for 1m` |
| `EVENT_DROPOUT` | `high \| all targets \| 2 lost in a row` |
| `EVENT_EXTENDED_OUTAGE` | `critical \| all targets \| down for 60s` |
| `EVENT_REPEATED_DROPOUTS` | `critical \| internet \| 3 dropouts within 1h` |
| `EVENT_ROUTER_UNREACHABLE` | `high \| router \| 3 lost in a row` |
| `EVENT_IPV6_DOWN` | `medium \| ipv6 \| 3 lost in a row` |
| `EVENT_DNS_OUTAGE` | `high \| dns \| all lookups fail` |
| `EVENT_DNS_SERVER_FAILING` | `medium \| dns \| system fails` |
| `EVENT_TCP_FAILING` | `medium \| tcp \| any check fails` |
| `EVENT_PUBLIC_IP_CHANGED` | `medium \| public ip \| changes` |
| `EVENT_ROUTE_CHANGED` | `info \| route \| changes` |
| `EVENT_ADAPTER_DOWN` | `medium \| adapter \| goes down` |
| `EVENT_CLOCK_NOT_SYNCED` | `low \| system \| clock not synced` |
| `EVENT_LOW_DISK_SPACE` | `medium \| system \| disk below DISK_MIN_FREE` |
| `EVENT_MONITOR` | `info \| system \| monitor starts or stops` |
| `EVENT_WEB_LOCKOUT` | `medium \| system \| web login locked out` |
| `EVENT_WRONG_NETWORK` | `medium \| router \| not this profile's network` |

`EVENT_DROPOUT` is special: it decides when the internet counts as down (uptime, the report's dropout list, the verdicts), so it can't be turned off and must be `all targets | N lost in a row`.

## Service details

In `report.conf`, all optional, printed at the top of the ISP report: `CUSTOMER_NAME`, `ISP_NAME`, `SERVICE_ID` (service or account number) and `CONNECTION_TYPE` (any text: FTTP / FTTH, VDSL, HFC / Cable, 5G home internet...). The desktop apps ask for them in the [welcome wizard](Dashboard-and-Exports#welcome-wizard) and under Settings → **Your service**, where Connection type suggests common types as you type and takes anything else too.

## Removed in v1.0

`DROP_AFTER` (now `EVENT_DROPOUT`), `DEGRADED_LOSS`, `DEGRADED_LATENCY`, `DEGRADED_JITTER` (now the quality rules, `LATENCY_HIGH` and `JITTER_HIGH`), `WEBHOOK_EVENTS` (now `WEBHOOK_SEVERITY`), `TARGET` (use `TARGETS`), and `TRACE_PROTOCOL` (now only in the [scripts'](Scripts#settings) own `droptrace-scripts.conf`). They're ignored, and `check` says so.

## Profiles

For a device used on more than one network, such as a laptop at home, at work and on a phone hotspot. Each profile has its own settings and logs, so its baseline, its service details on the ISP report, its speed tests and its exports are its own, and one network's dropouts never land in another's evidence.

- One profile is **active** at a time, and the service monitors that one. `default` always exists, can't be renamed or deleted, and is used when nothing else is chosen.
- Names use letters, numbers, `-` and `_` only (at most 32, not starting with `-`), so they're safe folder names everywhere. They're compared ignoring case.
- A new profile copies the active one's settings (or another's, or the standard ones), except `LOG_DIR`, so it always gets its own logs.
- Switching restarts the service. Profiles don't switch by themselves: switch when the device moves to another network (the tray icon's **Profiles** menu, the profile button, or `profile use`).
- **Wrong-network warning:** each profile remembers the networks it's used on, by the router's MAC (hardware) address: the first one by itself, and up to 4 in all. With two or more profiles, when the router isn't one of the monitored profile's networks, it records the `EVENT_WRONG_NETWORK` event (medium) and the dashboard says so, with **Switch to** a profile that has been used on it, or **Remember for** this profile (a new router, or a second one at the same place). Recording carries on either way. Only the MAC address counts (Linux can't read the Wi-Fi name yet) <!-- TODO(check against code): is this still true? -->; on Windows the Wi-Fi name is shown too. No check through a VPN or PPP link with no MAC address, or in Docker.
- Another profile's settings can be edited at any time; they're used once it's active.
- Cleanup covers every profile's logs: each keeps to its own `KEEP_DAYS`, and the active profile's `MAX_LOG_SIZE` and `DISK_MIN_FREE` cover them all together, oldest day first.
- Deleting a profile keeps its logs unless you ask for them to go too; a new profile with the same name picks them up again.

In the desktop app, the profile button at the top right shows which profile the window is showing, and lists them all. The window can show any profile's history, settings and exports while another is being monitored. From the command line:

```bash
droptrace profile list                        # * marks the active one
sudo droptrace profile new Work               # copies the active profile's settings (--blank: the standard ones)
sudo droptrace --profile Work set "ISP_NAME=Office ISP"
sudo droptrace profile use Work               # monitor Work from now on (restarts the service)
droptrace --profile default export pdf --days 30
sudo droptrace profile rename Work Office
sudo droptrace profile delete Office          # --logs also deletes its logs
droptrace profile network list                # the networks a profile remembers
sudo droptrace profile network add            # remember the network the service sees now (for the active profile, or NAME)
sudo droptrace profile network forget Work    # forget them: it learns the next one it's used on
```

### Moving to another computer

Every edition uses the same settings files and folders, so a profile moves to another computer, or another edition, with its history. On the old computer, make a [Viewer export](Viewer#make-a-viewer-export) covering the days to keep (`droptrace export viewer --days 90`). On the new one:

```bash
sudo droptrace import droptrace-viewer.zip    # a new profile named after the old computer (--name NAME for another)
droptrace --profile office-pc check           # its settings, and any this edition doesn't use
sudo droptrace profile use office-pc          # carry on monitoring it here
```

In the desktop app, **Profiles** (top right), then **Import…**, does the same: pick the ZIP, check the name, and approve the administrator prompt.

- Its logs are copied byte for byte, and every file must match the export's manifest (SHA-256), or nothing is imported. The manifest is kept beside them as `imported.json`, and the system log notes the import.
- Its settings come too, except what a Viewer export never holds: the web page's settings and login, the webhook and `LOG_DIR`. Set those again on the new computer. If the old computer was in another time zone, `TIMEZONE` is set to it, so the times show as they were recorded.
- Settings this edition can't use are kept, and `check` lists them.
- Its own `KEEP_DAYS` applies from now, as it did on the old computer.
- Reports name each computer that recorded the period, from the logs: "office-pc until 4 Dec 2026 09:12, then laptop".
- In Docker, unzip the export on the host instead ([Docker profiles](Docker#profiles)).

## Where files go

For the programs (the scripts' places are in [Scripts](Scripts#where-files-go)):

| | Linux | Windows | macOS (scripts) |
|---|---|---|---|
| Config | `/etc/droptrace/profiles/<profile>/` | `C:\ProgramData\DropTrace\profiles\<profile>\` | `/Library/Application Support/DropTrace/` |
| Active profile's name | `/etc/droptrace/profile` | `C:\ProgramData\DropTrace\profile` | |
| Web page certificate (self-signed) | `/etc/droptrace/web-cert.pem`, `web-key.pem` | `C:\ProgramData\DropTrace\web-cert.pem`, `web-key.pem` | |
| Logs and data (the service's; readable by the `droptrace-logs` group) | `/var/log/droptrace/<profile>/` | `C:\ProgramData\DropTrace\logs\<profile>\` | `/Library/Logs/DropTrace/default/` |
| Program | `/usr/local/bin/droptrace` (and `droptrace-gui`; OpenRC, runit and SysV services run `/usr/local/lib/droptrace/droptrace-service`) | `C:\Program Files\DropTrace\` (`droptrace.exe`, `droptrace-gui.exe`, `WebView2Loader.dll`) | `/usr/local/bin/droptrace` |
| Service | `/etc/systemd/system/droptrace.service`, `/etc/init.d/droptrace` or `/etc/sv/droptrace/` | Windows service `droptrace` | `/Library/LaunchDaemons/io.github.paultizzone.droptrace.plist` |
| Service output (OpenRC, SysV) | `/var/log/droptrace.service.log` | Event log: Application, source `droptrace` | |
| Docker | `/config/profiles/<profile>/` (optional, read-only), logs in `/data/<profile>/`, the web page's certificate in `/data`; `DT_PROFILE` picks the profile ([Docker](Docker#profiles)) | | |
| Desktop app in user mode (Flatpak) | `~/.config/droptrace/profiles/<profile>/`, logs in `~/.local/state/droptrace/<profile>/` | | |

`<profile>` is `default` unless you've made others ([Profiles](#profiles)). The log folder also holds `.status.json` (the service's live state, which the desktop apps and `droptrace status` read; never holding secrets), `.speedtest.json` (a speed test the service is running, or its last), `baseline.json` (the [baseline](#baseline)) `speedtests.json` (the last 200 [speed tests](Dashboard-and-Exports#speed-test)) `networks.json` (the networks the profile remembers, for the [wrong-network warning](#profiles)) and `.settings.json` (the settings and version the monitor last started with, to log what changed: never a secret's value). The config folder also holds `.changes.json`: how and by whom settings were last saved or DropTrace installed (the names of the settings only), which the monitor reads when it starts.

On Windows, Windows itself keeps a few registry entries any installed program has (the service, the Apps & features entry, the event log source, the PATH). Settings are never kept in the registry.


---
_The short version is in the repository: [docs/configuration.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/configuration.md)._
