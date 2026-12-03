# Configuration

Every edition of DropTrace (scripts, CLI, server, Docker and the desktop apps, on Linux, Windows and macOS) reads **one config file with the same settings**: `droptrace.conf`, one `KEY="value"` per line. It's read as data, never run. A commented copy with every default is [in the repo](../droptrace.conf), and every edition writes exactly that file when it creates one.

**One file works everywhere.** A setting that an edition has no use for (`WEB_PORT` on a desktop, `TRACE_PROTOCOL` in the programs) is simply skipped there, never an error; `droptrace check` lists what this edition skips. Leave `LOG_DIR` empty and each system uses its standard place, so the same file can go on a Linux server, a Windows PC and into Docker unchanged.

**Where settings come from**, last found wins:

1. the built-in default
2. the config file
3. an environment variable named `DT_` plus the setting, e.g. `DT_TARGETS` or `DT_WEB_PORT` (the usual way in Docker, handy for a one-off test, and set by RMM scripts)

`DT_CONFIG` (or `--config FILE` on any command) points at a different config file.

**Changing settings:**

| Edition | How |
|---|---|
| Desktop app | The Settings page (asks for an administrator to save) |
| Any program | `sudo droptrace set KEY=value [KEY=value ...]` (Windows: an administrator prompt). Changes only those lines, then restarts the service. |
| Anything | Edit the file, then `droptrace check` and `droptrace restart` |
| Docker | `DT_` environment variables in `docker-compose.yml`, then `docker compose up -d` |
| Scripts | `droptrace install --keep-days 30 ...`, or edit the file and `droptrace restart` |

Tools that change the file (the Settings page, `set`, the MSI, the RMM scripts) only touch the lines for the settings they change: comments, order, line endings and settings for other editions are kept.

## Settings

**What to test**

| Setting | Default | What it does |
|---|---|---|
| `TARGETS` | `8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9` | Internet targets, comma-separated, each an IPv4 address with an optional label. A dropout needs **all** of them to fail. Use IPs, not hostnames, so a DNS fault can't look like a dropout. Up to 20. *Scripts ping only the first.* |
| `IPV6` | `auto` | `auto` tests IPv6 if this machine has a public IPv6 address. `on` or `off`. |
| `TARGETS6` | `2001:4860:4860::8888 Google, 2606:4700:4700::1111 Cloudflare` | IPv6 targets. An IPv6 dropout needs all of them to fail. |
| `GATEWAY` | `auto` | Your router: `auto` (the default gateway), an IP, or `off`. |
| `HOP_COUNT` | `3` | How many route hops to ping every second, found by traceroute. `0` turns it off. Up to 10. |
| `INTERFACE` | *(empty)* | Interface to test from: `eth0` (Linux), `en0` (macOS), or the adapter's name in Network Connections, like `Ethernet` (Windows). Empty uses the default route. *The Windows scripts ignore it.* |
| `DROP_AFTER` | `2` | Missed pings in a row before a dropout (or a single target) counts as down. |

**Traceroute**

| Setting | Default | What it does |
|---|---|---|
| `TRACE_EVERY` | `300` | Seconds between scheduled traceroutes. One also runs at the start and end of every dropout. |
| `TRACE_MAX_HOPS` | `20` | Maximum hops per traceroute. |
| `TRACE_PROTOCOL` | `udp` | *Scripts only, on Linux and macOS:* `udp`, `icmp` or `tcp`. If most hops show `*` when the connection is fine, try `icmp`. The programs always use ICMP. |

**DNS and TCP checks** *(programs only)*

| Setting | Default | What it does |
|---|---|---|
| `DNS_CHECK_NAMES` | `google.com, cloudflare.com` | Names to look up. A DNS outage needs **all** lookups to fail. |
| `DNS_SERVERS` | `system, 1.1.1.1, 8.8.8.8` | DNS servers to ask. `system` is this machine's own DNS servers. |
| `DNS_EVERY` | `30` | Seconds between DNS checks. `0` turns them off. |
| `TCP_CHECKS` | `1.1.1.1:443, 8.8.8.8:443` | `host:port` pairs to connect to. |
| `TCP_EVERY` | `30` | Seconds between TCP checks. `0` turns them off. |

**Public IP** *(programs only)*

| Setting | Default | What it does |
|---|---|---|
| `PUBLIC_IP_CHECK` | `on` | Ask an outside service for your public IP. `off` if you'd rather nothing contacts a third party. |
| `PUBLIC_IP_URLS` | `https://api.ipify.org, https://icanhazip.com` | Services to ask, in order. Each must reply with just the IP. |
| `PUBLIC_IP_EVERY` | `300` | Seconds between checks. |

**Degraded connection** *(programs only; any of these in a minute counts as degraded, `0` turns that one off)*

| Setting | Default | What it does |
|---|---|---|
| `DEGRADED_LOSS` | `2` | Packet loss %. |
| `DEGRADED_LATENCY` | `150` | Average latency in ms. |
| `DEGRADED_JITTER` | `50` | Jitter in ms. |

**Web page** *(server edition only)*

| Setting | Default | What it does |
|---|---|---|
| `WEB_PORT` | `80` | Port for the web page. `0` turns it off. |
| `WEB_BIND` | `0.0.0.0` | Address to listen on. Set one IP to limit it to one network. |
| `METRICS` | `off` | `on` serves [Prometheus metrics](dashboard.md#prometheus-metrics) at `/metrics`. |

**Alerts** *(programs only)*

| Setting | Default | What it does |
|---|---|---|
| `WEBHOOK_URL` | *(empty)* | Where to send [alerts](dashboard.md#alerts-webhooks). Empty turns alerts off. |
| `WEBHOOK_FORMAT` | `auto` | `auto` (worked out from the URL), `discord`, `slack`, `ntfy`, `gotify` or `json`. |
| `WEBHOOK_EVENTS` | `dropout, ipv6, dns, public_ip` | What to alert on: `dropout`, `degraded`, `target`, `ipv6`, `dns`, `tcp`, `public_ip`, `route`, `monitor`, `cleanup`, `adapter` (Windows), or `all`. |

**Logs and cleanup**

| Setting | Default | What it does |
|---|---|---|
| `LOG_DIR` | *(empty)* | Where logs and report data go. Empty uses the standard place (below). On Windows, `%VARIABLES%` work. |
| `KEEP_DAYS` | `90` | Delete days older than this. `0` keeps them forever. |
| `DISK_MIN_FREE` | `10%` | *Programs only:* delete the oldest days when the disk's free space drops below this: a percentage (`10%`) or a size (`500M`, `2G`). `0` turns it off. |
| `MAX_LOG_SIZE` | `0` | *Programs only:* the most space the logs may use, e.g. `1G`. `0` means no limit. |
| `TIMEZONE` | *(empty)* | *Programs only:* time zone for timestamps, e.g. `Australia/Sydney`. Empty uses the system's. Handy in containers, which are often UTC. |

**Updates** *(desktop apps only)*

| Setting | Default | What it does |
|---|---|---|
| `UPDATE_CHECK` | `off` | `on`: the desktop app asks GitHub once a day for a new release and offers it. The service never goes online for this. See [Updating](updating.md). |

## Where files go

For the programs, and for the scripts in service mode (the scripts' per-user places are in [Scripts](scripts.md#where-files-go)):

| | Linux | Windows | macOS (scripts) |
|---|---|---|---|
| Config | `/etc/droptrace.conf` | `C:\ProgramData\DropTrace\droptrace.conf` | `/Library/Application Support/DropTrace/droptrace.conf` |
| Logs and data | `/var/log/droptrace/` | `C:\ProgramData\DropTrace\logs\` | `/Library/Logs/DropTrace/` |
| Program | `/usr/local/bin/droptrace` (and `droptrace-gui`) | `C:\Program Files\DropTrace\` (`droptrace.exe`, `droptrace-gui.exe`, `WebView2Loader.dll`) | `/usr/local/bin/droptrace` |
| Service | `/etc/systemd/system/droptrace.service`, `/etc/init.d/droptrace` or `/etc/sv/droptrace/` | Windows service `droptrace` | `/Library/LaunchDaemons/io.github.paultizzone.droptrace.plist` |
| Service output (OpenRC, SysV) | `/var/log/droptrace.service.log` | Event log: Application, source `droptrace` | |
| Docker | `/config/droptrace.conf` (optional), logs in `/data` | | |

The log folder also holds `.status.json` (the service's live state, which the desktop apps and `droptrace status` read) and `.state.json` (the last public IP and route, kept across restarts).

On Windows, Windows itself keeps a few registry entries any installed program has (the service, the Apps & features entry, the event log source, the PATH). Settings are never kept in the registry.
