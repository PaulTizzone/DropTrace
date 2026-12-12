The server edition is the CLI installed as a service, with webhook alerts and, here, its read-only web page turned on (`WEB_PORT`), over HTTPS. It sits on its own small server (a Proxmox container, a VM, a Raspberry Pi or any Linux machine) and runs all the time. Instead of reading log files, you open the server's address in any browser: a dashboard with graphs, every dropout with a verdict on **where** it happened, and one-click downloads of a PDF report, the logs or a ZIP of everything.

It's one program with no dependencies (no `ping`, `traceroute` or libraries), so the same file runs on any distro. It's also a [Docker image](Docker). On Windows, the MSI with `WEB_PORT=443` does the same (see [Windows: installer options](Windows#installer-options)).

## Install

**Prerequisites:** a Linux machine with root, `sh`, `curl` or `wget`, and `openssl` and `sha256sum` (or busybox) to check the download. Most distros have them; if not:

| Distro | Command |
|---|---|
| Debian, Ubuntu | `sudo apt install curl coreutils openssl` |
| Fedora, RHEL | `sudo dnf install curl coreutils openssl` |
| Arch, CachyOS | `sudo pacman -S --needed curl coreutils openssl` |
| Alpine | `apk add curl openssl` (busybox checks the checksums) |

As root, on the server:

```bash
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh -s -- --server
```

Near the end it asks for the page's login: a user name, then the password twice without showing it (only its hash is saved; see [Security](#security)). Press Enter at the user name to skip it; the page then stays off until you set one with:

```bash
sudo droptrace web-password --user paul
```

It doesn't ask when a login is already set (a reinstall or update) or when there's no one at a terminal (RMM, cloud-init, Ansible): set it with `web-password` afterwards. Then open **`https://<server's IP>/`**. The firewall is left alone unless you add `--firewall` (see [Firewall](#firewall)): open the page's ports yourself, or let DropTrace do it in firewalld or ufw. Your browser warns about the certificate the first time, because it's self-signed (made by the server for itself): see [HTTPS](#https). It's running (the monitor records whether or not the page is up), and it starts by itself at boot.

**Plain HTTP instead** (simpler, nothing to accept in the browser, but logins and pages cross your network readable): `--http` in place of `--server`, then open `http://<server's IP>/`.

The installer downloads the right program for the CPU (amd64, arm64, armv7, armv6, 386 or riscv64), checks the release's `SHA256SUMS` is signed with DropTrace's release key and the program matches it (and stops if it can't: the signature check needs `openssl`, which Alpine lacks until `apk add openssl`; `--no-verify` skips both checks, not recommended), copies it to `/usr/local/bin/droptrace` and sets it up as a service. Run it again at any time to update.

**A particular version** instead of the latest: add `--version 0.4.0` (only the X.Y.Z counts, so that finds v0.4.0-beta). An older version than the one installed is installed over it, with a warning ([an earlier version](Updating-and-Uninstalling#an-earlier-version)).

**With your own settings straight away** (anything from [Configuration](Configuration)):

```bash
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh -s -- --server WEB_PORT=8443 WEB_REDIRECT_PORT=8080 "TARGETS=1.1.1.1 Cloudflare, 8.8.8.8 Google"
```

**From source** (needs [Go](https://go.dev/dl/) 1.22 or newer, only on the machine you build on):

```bash
git clone https://github.com/PaulTizzone/droptrace.git
cd droptrace && sudo ./install.sh --from-source --server
```

**Without the installer:** download `droptrace-linux-<cpu>` from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest), then `chmod +x` it and run `sudo ./droptrace-linux-amd64 install --server` (the same thing the installer does).

### Firewall

DropTrace leaves the firewall alone unless asked. With `--firewall` at install (or `WEB_FIREWALL=on`) and the web page on, `install`, `set`, `profile use` and the desktop app's Settings open its ports (`WEB_PORT`, and `WEB_REDIRECT_PORT` with HTTPS) in **firewalld** when it's running, or **ufw** when it's active, and move them when they change; `uninstall` closes them. DropTrace lists the ports it opened in `/etc/droptrace/firewall` and only ever closes those, so a port that was already open stays open. With only **nftables** or **iptables** (no firewalld or ufw), DropTrace changes nothing but prints the exact commands to run: the rule for the input chain it found, and how to keep it after a restart on that system (`/etc/nftables.conf`, `netfilter-persistent save`, `/etc/sysconfig/iptables` and so on).

Without it (or after `set WEB_FIREWALL=off`, which closes what DropTrace opened), open the ports by hand, e.g. `sudo firewall-cmd --permanent --add-service=https --add-service=http && sudo firewall-cmd --reload`, or `sudo ufw allow 443/tcp && sudo ufw allow 80/tcp`.

## What it checks

Every `PING_EVERY` seconds (1 by default) it pings:

- **Several internet targets** (Google, Cloudflare and Quad9 by default). A dropout is only declared when **all** of them stop answering at once, so one provider having a bad moment can't look like your connection failing.
- **Your router**, so a fault in your home network can be told apart from an internet fault.
- **The first hops of the route**, found automatically by traceroute: by default up to the first ISP hop (the first public or CGNAT address) and one more (`HOP_COUNT="auto"`, at most 6). This is how a dropout is placed between your router and the ISP, or inside the ISP's network.

And on top of that:

- **Traceroutes** every 5 minutes, at the start of every dropout and when it ends. It logs when the route changes.
- **DNS lookups** every 30 seconds, through your normal DNS server and through public ones.
- **TCP connections** every 30 seconds, which show whether real traffic works when pings don't (some networks deprioritise pings).
- **Your public IP** every 5 minutes. A new public IP can mean the connection to the ISP was set up again, even if pings barely blipped (the ISP reassigning it, or a VPN or backup connection, changes it too).
- **IPv6**, automatically, if the machine has a public IPv6 address.
- **Degraded connections**: periods of high packet loss, latency or jitter (the quality [event rules](Configuration#event-rules)), even when the connection never fully drops.
- **CGNAT**: when the public IP is first seen or changes, it traces the route to it. If the public IP answers before any ISP address, it's on your own equipment (no CGNAT); if the trace goes into the ISP first, it appears not to be (CGNAT, a VPN on the machine, or a proxy in front of the public IP service). An ISP router numbered in 100.64.0.0/10 isn't treated as CGNAT by itself: ISPs use that range inside their networks for customers with public IPs too. Needs raw ICMP, so not in user mode.
- **Its own health**: it logs when it starts and stops, so a gap in the data isn't mistaken for uptime, and warns if the clock isn't synced.

The desktop apps check exactly the same things (they're the same program).

### Where did it break?

Each dropout gets a verdict on where the pings stopped, from what was still answering while every internet target was silent:

| Verdict | What it means |
|---|---|
| **Local network** | Your router stopped answering too, or a device past it with a private address before the ISP's first public or CGNAT-range address did (an ISP modem or a second router in a double-NAT setup), or (on Windows and Linux) this computer's Wi-Fi or adapter went down. |
| **Router to ISP** | Everything on your side kept answering, but the ISP's first hop (the first public or CGNAT-range address) didn't. |
| **Inside the ISP or beyond** | Your side and the ISP's first hops kept answering, but nothing further did. Private addresses after the ISP's first hop are the ISP's routers. |
| **Past your network** | Your side kept answering, but no ISP hop was answering pings beforehand (some ISPs' routers ignore pings), so it can't be narrowed down to the line or inside the ISP. |
| **Pings only** | Pings failed but most of the TCP connection checks still worked. During a dropout these run every 2 seconds. |

Each verdict comes with its **evidence**, the numbers it's based on: how many pings the router and each hop answered during the dropout (e.g. `router 192.168.1.1 8/8, hop 3 100.66.12.1 0/8, internet targets 0/24, TCP 0/4 worked`). It's in the dashboard, the PDF and the CSVs, so an ISP technician can check it. A verdict says where the pings stopped; a router answering pings shows it's up, not that traffic passes through it.

Each probe's pings are separate packets, and routers answer pings to themselves at low priority, so random packet loss can make one hop look down while traffic still passed it. The verdict says so when it might have: when the hop that placed the dropout answered some of its pings, or a hop further along kept answering while an earlier one didn't. Read those as possible packet loss, not an outage at that hop.

Hops that never answer pings (many ISP routers ignore them) are left out of the verdict, so they can't cause a false result. A hop whose address changes between traceroutes (load-balanced routers) keeps its history.

## The web page

HTTPS on port 443 unless you chose another (`WEB_PORT`), with plain HTTP on port 80 sending browsers on to it (`WEB_REDIRECT_PORT`, `0` to turn it off), and a login (below). It loads nothing from outside, so it works during a dropout. What's on it, and the downloads: [Dashboard, exports and alerts](Dashboard-and-Exports).

It's **read-only**: it has no Settings tab, and nothing on it can change or delete anything. Change settings in `/etc/droptrace/` (or with `sudo droptrace set KEY=value`), then `sudo droptrace restart`.

## HTTPS

With `WEB_TLS="on"` (the default) the page is served over HTTPS. Unless you give your own certificate, the server makes a **self-signed** one when it's installed: for its hostname (and `.local` / `.lan`) and the addresses it has then, valid for 10 years, kept in `/etc/droptrace/` (`web-cert.pem`, and `web-key.pem`, readable only by root and the service). Browsers can't vouch for a self-signed certificate, so they warn once: check the fingerprint matches `droptrace cert show`, then accept it.

- `droptrace cert show` prints the certificate's names, expiry and SHA-256 fingerprint. `sudo droptrace cert renew` makes a new one (after the server's address or name changes), then `sudo droptrace restart`; browsers warn once more. It never renews by itself.
- **Your own certificate** (from your own CA, Let's Encrypt, or your reverse proxy's): set `WEB_CERT` and `WEB_KEY` to its PEM files, readable by the service, and restart.
- **Behind a reverse proxy** (HAProxy, nginx, Caddy): point it at `https://<server>:443` (allowing the self-signed certificate, e.g. HAProxy's `ssl verify none`), or turn `WEB_TLS` off and keep the page on `127.0.0.1` (`WEB_BIND`) with the proxy on the same machine. Set `WEB_TRUSTED_PROXY` to the proxy's address so the login lockout sees each visitor, not the proxy.
- **Plain HTTP**: `sudo droptrace set WEB_TLS=off WEB_PORT=80`, or install with `--http`.
- Prometheus scraping a self-signed page needs `scheme: https` and `tls_config: { insecure_skip_verify: true }`.

## Security

**The page needs a login.** With `WEB_PORT` set but no `WEB_USER` and password, the page doesn't start (the monitor keeps recording, and `droptrace check` and the system log (`.system.log`) say why), because it would show anyone who can reach it your connection history, public IP and network layout, and let them download the logs.

Set both with `sudo droptrace web-password --user paul`: it asks for the password without showing it, so it's never on a command line. Later, `droptrace web-password` alone changes the password. `WEB_USER` can also be set on its own first (`droptrace set WEB_USER=paul`, or at install); the page stays off until the password is set too. In Docker, `DT_WEB_USER` and `DT_WEB_PASSWORD`: see [Docker](Docker#docker-compose-recommended). The browser then asks for them, and the reports include your service details (`report.conf`: name, ISP, service number).

To serve it without a login anyway (say, on a network only you use), set `WEB_NO_LOGIN="yes"`. The reports then leave your service details out. Only a salted hash of the password is kept (`WEB_PASSWORD_HASH`, PBKDF2-SHA256), in `secrets.conf`, which only root and the service can read; you can paste in a hash made with `droptrace web-password --print`. Over HTTPS it's encrypted on the way; with `WEB_TLS` off it isn't, so use one you don't use anywhere else. `/healthz` stays open for health checks.

**Lockout:** an address that gets the login wrong `WEB_LOGIN_ATTEMPTS` times (5) is locked out for `WEB_LOGIN_LOCKOUT` (1 hour), and `EVENT_WEB_LOCKOUT` raises a medium event (and an alert, if webhooks are at medium). Wrong tries are forgotten after the same time, or as soon as that address logs in. A browser with an old saved password, or Prometheus with the wrong one, uses up the tries quickly. Lockouts live in memory: restarting the service clears them. `WEB_LOGIN_ATTEMPTS="0"` turns the lockout off.

**Sign-ins are logged**, for auditing: every wrong login (whether the user name or the password was wrong, but never what was typed), each lockout, and a right login once per address an hour (the browser sends the login with every request, so each one isn't). They go in DropTrace's system log (`.system.log`: `WEB LOGIN`, `WEB LOGIN FAILED`, `WEB LOGIN LOCKED OUT`) and the system's log: the journal or the service's log on Linux, and the Windows Application log (source `droptrace`, event IDs 10 signed in, 11 failed, 12 locked out), so a SIEM can collect them.

Either way, keep it on your own network:

- **Never forward a port to it** from the internet.
- Set `WEB_BIND` to one IP to limit it to one network, or put it behind a reverse proxy (above) if you need it from elsewhere.
- It only answers `GET` and `HEAD` requests, makes at most two downloads at once, and sends the usual browser security headers (no framing, no sniffing, a content security policy).

Outgoing connections: the public IP check (api.ipify.org or icanhazip.com; `PUBLIC_IP_CHECK="off"` stops it), your webhook if you set one, and the speed test (`speed.cloudflare.com`, your `SPEEDTEST_SERVER`, or Ookla's servers through [Ookla's CLI](Dashboard-and-Exports#ookla-speedtest) if you've installed it) only when someone runs one (`droptrace speedtest`, or the desktop app asking the service).

## Supported systems

The service runs as its own **`droptrace` user**, with only two capabilities: `CAP_NET_RAW` (to send pings and traceroutes) and `CAP_NET_BIND_SERVICE` (the page on ports 443 and 80). Under systemd it's also sandboxed (no new privileges, `/usr` and `/etc` read-only, no devices, kernel settings or namespaces). The other init systems run a copy of the program, `/usr/local/lib/droptrace/droptrace-service`, that carries those two capabilities itself and only root and the `droptrace` group (just the service's user) can run. If the user can't be made (no `useradd` or `adduser`), the service runs as root and the installer says so.

Who can read what: the logs (`/var/log/droptrace/`) belong to the service, and the `droptrace-logs` group can read them, including each new file the service makes (the folders are setgid; add yourself with `sudo usermod -aG droptrace-logs <you>` to run `droptrace status` without sudo; the desktop app's installer adds you). People never go in the `droptrace` group itself, which may run the copy with the capabilities. `secrets.conf` and the web page's key are readable only by the service and root. The rest of the config is root's, readable by everyone. With `LOGS_READABLE_BY="admins"` the `droptrace-logs` group can't read the logs either, and the config becomes `root:droptrace` `0640`: only root and the service read any of it. `sudo droptrace uninstall --purge` removes the user and both groups too.

The installer sets it up with whichever init system the machine uses:

| Init system | Distros |
|---|---|
| systemd | Debian, Ubuntu, Mint, Raspberry Pi OS, Fedora, RHEL, Rocky, AlmaLinux, Arch, Manjaro, EndeavourOS, CachyOS, openSUSE and most others |
| OpenRC | Alpine, Gentoo, Artix (OpenRC) |
| runit | Void, Artix (runit) |
| SysV init | Devuan, Slackware and other `/etc/init.d` systems |

**Tested on** Debian 13, Arch Linux and RHEL 10 (with SELinux enforcing), all systemd, x64. The other distros, init systems and CPUs should work but aren't tested: see [Testing status](https://github.com/PaulTizzone/droptrace/blob/main/docs/testing.md).

Anything else can run `droptrace service` from its own startup scripts, or use [Docker](Docker). **Proxmox LXC containers** (privileged or unprivileged) and **VMs** should work as they are.

## Troubleshooting

**"can't open a raw ICMP socket".** It needs `CAP_NET_RAW` to send pings: the service has it; if you run it by hand, use `sudo`. A service that started this way after an upgrade needs `sudo droptrace install` once more, which sets up the user and capabilities.

**The page doesn't load.** Run `droptrace status` and `droptrace check` (it shows the page's address). If something else already uses port 443 or 80, set `WEB_PORT` (e.g. `8443`) or `WEB_REDIRECT_PORT` to another port and restart. Check the firewall allows them: DropTrace opens them only with `WEB_FIREWALL=on`, and only in firewalld and ufw (see [Firewall](#firewall)). A browser that says the connection isn't private is the self-signed certificate: see [HTTPS](#https).

**"Too many wrong logins from this address."** It's locked out for `WEB_LOGIN_LOCKOUT`. `sudo droptrace restart` clears it straight away.

**The service won't start.** Run `droptrace check` to see what's wrong with the config, then look at the service's output: `journalctl -u droptrace -n 50` (systemd) or `/var/log/droptrace.service.log` (OpenRC and SysV). A custom `LOG_DIR` (or `--config` file) must be writable (readable) by the `droptrace` user.

**`droptrace status` says it can't read the status.** The logs are for root and the `droptrace-logs` group: use `sudo`, or join the group (then log out and back in).

**Every dropout says "Unknown".** Router monitoring is off, or your router doesn't answer pings. Check `GATEWAY` with `droptrace check`.

**A hop shows lots of loss but the internet is fine.** Many ISP routers give pings aimed at themselves a low priority. That's normal when the hops after it are fine, and the verdicts ignore such hops.

**Timestamps are in the wrong time zone.** `sudo droptrace set TIMEZONE=Australia/Sydney` (it restarts the service). See [Time zone](Configuration#time-zone).

**DNS checks always fail.** Your network may block DNS to outside servers. Set `DNS_SERVERS="system"`.


---
_The short version is in the repository: [docs/server.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/server.md)._
