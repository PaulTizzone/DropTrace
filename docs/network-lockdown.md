# Network lockdown

What DropTrace needs from the network, what's optional, and how to allow only that on a dedicated or shared machine. It complements [Hardened and managed installs](hardening.md), whose [Outbound connections](hardening.md#outbound-connections) table lists every connection in full.

> **More detail:** the [Network Lockdown page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Network-Lockdown) has firewall examples for nftables and Windows Firewall, Docker, and what each check adds to the evidence.

## The minimum

DropTrace measures with pings. With nothing else allowed, it still records dropouts, their times and length, loss and latency, and which side of the router stopped answering:

| Direction | Protocol | To | Needed for |
|---|---|---|---|
| Out | ICMP echo (IPv4, and ICMPv6 with `TARGETS6`) | `TARGETS` (default 8.8.8.8, 1.1.1.1, 9.9.9.9) and the router | Dropouts, loss, latency: the evidence |
| Out | ICMP echo, low TTL | Towards the first target, and the hops it finds | The route and hop pings (where a dropout starts) |
| In | ICMP echo reply, time exceeded | Answers to the above | Allowed as replies by any stateful firewall |

Nothing listens, and no DNS name is looked up: the targets are addresses. Settings for the minimum:

```
DNS_EVERY=0  TCP_EVERY=0  TLS_EVERY=0  PUBLIC_IP_CHECK=off  UPDATE_CHECK=off  WEB_PORT=0
```

`UPDATE_CHECK` and `WEB_PORT` are already off by default, so on Linux: `sudo droptrace set DNS_EVERY=0 TCP_EVERY=0 TLS_EVERY=0 PUBLIC_IP_CHECK=off`; on Windows, the same with `droptrace.exe set` as administrator, or as MSI properties. `HOP_COUNT=0` also stops the hop pings, leaving pings only to the targets and the router, but the reports then can't say where along the route a dropout started.

## Optional, each with its own setting

| Check | Protocol and destination | What the evidence loses without it |
|---|---|---|
| DNS (`DNS_EVERY`, `DNS_SERVERS`) | UDP/TCP 53 to the system's resolvers, 1.1.1.1 and 8.8.8.8 (`DNS_SERVERS=system`: the system's only) | Telling "only DNS is down" from an outage |
| TCP (`TCP_EVERY`, `TCP_CHECKS`) | TCP 443 to 1.1.1.1 and 8.8.8.8 (connect only, no data) | Telling "pings blocked, connections work" from an outage |
| TLS (`TLS_EVERY`, `TLS_CHECKS`) | TCP 443 to 1.1.1.1 and 8.8.8.8, a TLS handshake only (no request sent) | Telling "connections open but handshakes stall or fail" ("some sites won't load") from an outage |
| Path MTU (`MTU_EVERY`) | ICMP echo with don't-fragment set, up to 1500 bytes, to the first target: about a dozen pings an hour | The largest packet that gets through, and its changes |
| Public IP (`PUBLIC_IP_CHECK`) | HTTPS to `api.ipify.org`, `icanhazip.com` (`PUBLIC_IP_URLS`), and a traceroute to the address | A new public IP after a dropout; the CGNAT check |
| Alerts (`ALERT_n_`) | HTTPS to each webhook channel; SMTP (587 or 465, or 25 on your own network) to each email channel's server | Nothing: alerts only |
| Speed tests | HTTPS to `speed.cloudflare.com`, your LibreSpeed server, or Ookla's servers | Speed results, only when someone runs one or `SPEEDTEST_SCHEDULE` is on (off by default) |
| Updates (`UPDATE_CHECK`, `UPDATE_AUTO`) | HTTPS to `api.github.com`, `github.com` and `release-assets.githubusercontent.com` (where GitHub keeps release files) | The security update alert, and automatic updates: deploy updates with your RMM. With only `api.github.com` allowed, newer versions are still seen, but not whether they fix a security issue |
| Web page (`WEB_PORT`, `WEB_REDIRECT_PORT`) | In: TCP 443 and 80, or the ports you set | Nothing: the desktop app and `droptrace status` still work |

## Allow only DropTrace

Scope the rules to DropTrace's service rather than the whole machine: on Linux it runs as the `droptrace` user (`meta skuid "droptrace"` in nftables), on Windows as the service `droptrace` (`New-NetFirewallRule -Service droptrace`). Allow the outbound rows above that you use and block the rest for that user or service. The Wiki has complete rule sets.

Local only, never sent anywhere: the adapter and Wi-Fi state, and the clock check (Windows asks its own `w32tm`). The [Viewer](viewer.md) makes no connections at all; the [one in the browser](viewer.md#in-your-browser) loads its own page from `paultizzone.github.io` and sends nothing.
