# Server install (Linux)

The server edition is the CLI installed as a service, with alerts to your phone or email and, here, its web page turned on (`WEB_PORT`), over HTTPS. It runs all the time on a small machine (a Proxmox container, a VM, a Raspberry Pi or any Linux box). Open its address in any browser for graphs, every dropout with a verdict on **where** it happened, and downloads of the PDF report, the logs or a ZIP of everything.

It's one program with no dependencies, so the same file runs on any distro. It's also a [Docker image](docker.md). On Windows, the MSI with `WEB_PORT=443` does the same ([installer options](windows.md#installer-options)).

> **More detail:** the [Server page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Server) has everything the short sections below leave out: prerequisites per distro, the firewall options, how verdicts and evidence work, every HTTPS option, sign-in logging and a full troubleshooting list.

## Install

You need a Linux machine with root, `sh`, `curl` or `wget`, and `openssl` and `sha256sum` (or busybox). As root:

```bash
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh -s -- --server
```

Near the end it asks for the page's login: a user name, then the password twice (only its hash is saved). Press Enter at the user name to skip it; the page then stays off until you run `sudo droptrace web-password --user NAME`. Then open **`https://<server's IP>/`** and accept the self-signed certificate once ([HTTPS](#https)). The monitor records whether or not the page is up, and starts at boot.

- **Plain HTTP:** `--http` instead of `--server`, then `http://<server's IP>/`. Logins and pages cross your network readable.
- **A particular version:** add `--version 0.4.0`.
- **Your own settings straight away:** add `KEY=value` options, e.g. `WEB_PORT=8443 "TARGETS=1.1.1.1 Cloudflare"` (any setting from [Configuration](configuration.md)).
- **From source** (needs [Go](https://go.dev/dl/)): `git clone https://github.com/PaulTizzone/droptrace.git && cd droptrace && sudo ./install.sh --from-source --server`.
- **Without the installer:** download `droptrace-linux-<cpu>` from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest), `chmod +x` it and run `sudo ./droptrace-linux-amd64 install --server`.

The installer checks the release's signed `SHA256SUMS` and the program against it, and stops if it can't (`--no-verify` skips both: not recommended). Run it again at any time to update ([an earlier version](updating.md#an-earlier-version)).

The firewall is left alone unless you add `--firewall` (firewalld and ufw only; with nftables or iptables it prints the commands to run). Otherwise open ports 443 and 80 yourself. Details: [Firewall](https://github.com/PaulTizzone/droptrace/wiki/Server#firewall).

## What it checks

Every second it pings several internet targets, your router and the first hops of the route, and a dropout is declared only when **all** targets stop answering. It also runs traceroutes, DNS, TCP and TLS checks, a path MTU test, public IP and CGNAT checks, IPv6 (when available) and watches its own health. The desktop apps check exactly the same things.

Each dropout gets a verdict on where the pings stopped: **Local network**, **Router to ISP**, **Inside the ISP or beyond**, **Past your network** or **Pings only**, with the evidence behind it (replies from each probe) in the dashboard, the PDF and the CSVs. A verdict says where the pings stopped, not why. What each verdict means, and the cautions about routers that answer pings at low priority: [Where did it break?](https://github.com/PaulTizzone/droptrace/wiki/Server#where-did-it-break) and [What it checks](https://github.com/PaulTizzone/droptrace/wiki/Server#what-it-checks).

## The web page

HTTPS on port 443 unless you set `WEB_PORT`, with plain HTTP on port 80 only redirecting (`WEB_REDIRECT_PORT`, `0` to turn it off), behind a login. It loads nothing from outside, so it works during a dropout. What's on it: [Dashboard, exports and alerts](dashboard.md). Settings also change in `/etc/droptrace/` or with `sudo droptrace set KEY=value` (then `sudo droptrace restart`).

### Settings from the web page

Signed in, the page has Settings and Profiles, and runs the speed test and Re-measure, as the desktop app does (`WEB_SETTINGS`, on by default). **Treat its login like an administrator's password.** Saving hands the changes to DropTrace's settings helper, which checks them again, writes only DropTrace's own files and restarts the service; systemd confines it to `/etc/droptrace`, `/var/log/droptrace` and `/var/lib/droptrace`, with no network (on Windows, the `droptrace-settings` service, whose restricted token can write only DropTrace's folders). Some things are done only on the machine itself: `WEB_SETTINGS`, HTTPS, the ports and firewall rule (`WEB_TLS`, `WEB_PORT`, `WEB_REDIRECT_PORT`, `WEB_FIREWALL`), turning the login off, your own certificate, a log folder outside `/var/log/droptrace`, deleting logs, cleanup and updates ([automatic updates](automatic-updates.md)' settings are shown, but not saved). The page won't monitor a profile whose own page is off or can't save, as it would cut itself off; a profile made there with the standard settings keeps the page's settings and login, so it can. Secrets (the password, an alert channel's URL, token or password) change only over HTTPS. Each save is in the system log with the user and address. It needs systemd: with OpenRC, runit or SysV the page stays read-only and says so. In Docker it's off until asked for, and shows the lines to copy instead of saving ([Docker](docker.md#speed-tests-and-settings-on-the-web-page)). `sudo droptrace set WEB_SETTINGS=off` makes it read-only. Details: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Server#settings-from-the-web-page).

## HTTPS

With `WEB_TLS="on"` (the default) the server makes a **self-signed** certificate when installed (valid 10 years, in `/etc/droptrace/`). Browsers warn once: check the fingerprint against `droptrace cert show`, then accept.

- `sudo droptrace cert renew` makes a new one (after the address or name changes), then `sudo droptrace restart`.
- **Your own certificate:** set `WEB_CERT` and `WEB_KEY` to PEM files the service can read.
- **Behind a reverse proxy:** point it at `https://<server>:443`, or turn `WEB_TLS` off and bind to `127.0.0.1` (`WEB_BIND`). Set `WEB_TRUSTED_PROXY` so the lockout sees each visitor.

Plain HTTP, and Prometheus scraping a self-signed page: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Server#https).

## Security

**The page needs a login.** With `WEB_PORT` set but no `WEB_USER` and password, the page doesn't start (the monitor keeps recording; `droptrace check` says why). Set both with `sudo droptrace web-password --user NAME`, which asks for the password without showing it. Only a salted hash is kept, in `secrets.conf`. `WEB_NO_LOGIN="yes"` serves it without a login, and the reports then leave out your service details and Diagnostics entries.

**Signing in:** the page has its own sign-in page, and **Sign out** at the bottom. It signs a browser out after `WEB_SESSION_IDLE` (15 minutes) with nobody using it (its own refreshes don't count); **Remember me** keeps a browser signed in for `WEB_SESSION_REMEMBER` (30 days), for a wall display. Restarting the service signs everyone out: an update does, and so does a save from Settings on the page. Prometheus signs in to `/metrics` with HTTP basic authentication, the only part of the page that takes it.

**Two-step sign-in** (optional, off until set up): after the password, the sign-in asks for a code from an authenticator app on your phone (Google or Microsoft Authenticator, Aegis, 1Password and others), or one of ten one-time recovery codes. Set it up on the page in Settings → Web page → **Two-step sign-in** (it shows a QR code and the secret as text, asks for a code to check it, then shows the recovery codes; over HTTPS, with `WEB_SETTINGS` on), or on the machine with `sudo droptrace web-mfa setup` (Docker: [`--print`](docker.md#settings-and-data)). Lost the phone and the codes? `sudo droptrace web-mfa off` turns it off. Remember me covers both steps. `/metrics` still takes the password only. The machine's clock must be right for the codes to match.

**Lockout:** `WEB_LOGIN_ATTEMPTS` (5) wrong logins or codes from one address lock it out for `WEB_LOGIN_LOCKOUT` (1 hour); `sudo droptrace restart` clears lockouts. Sign-ins, failures and lockouts are logged for auditing, including to the system's own log ([details](https://github.com/PaulTizzone/droptrace/wiki/Server#security)).

Keep it on your own network: **never forward a port to it** from the internet, use `WEB_BIND` to limit it to one network, or put it behind a reverse proxy. It only answers `GET` and `HEAD`, and sends the usual browser security headers.

Outgoing connections: the public IP check (`PUBLIC_IP_CHECK="off"` stops it), your alert channels if set, the speed test (only when someone runs one, or on a schedule you turn on), and GitHub only if [update checks](updating.md#update-checks) or [automatic updates](automatic-updates.md) are on or someone chooses **Check for updates now**.

## Supported systems

The service runs as its own **`droptrace` user** with only `CAP_NET_RAW` and `CAP_NET_BIND_SERVICE`, sandboxed under systemd. The logs belong to the service and the `droptrace-logs` group can read them (`sudo usermod -aG droptrace-logs <you>`); `secrets.conf` and the page's key are readable only by the service and root. `LOGS_READABLE_BY="admins"` tightens that. Full permissions: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Server#supported-systems).

| Init system | Distros |
|---|---|
| systemd | Debian, Ubuntu, Mint, Raspberry Pi OS, Fedora, RHEL, Rocky, AlmaLinux, Arch, Manjaro, EndeavourOS, CachyOS, openSUSE and most others |
| OpenRC | Alpine, Gentoo, Artix (OpenRC) |
| runit | Void, Artix (runit) |
| SysV init | Devuan, Slackware and other `/etc/init.d` systems |

**Tested on** Debian 13, Arch Linux and RHEL 10 (SELinux enforcing), all systemd, x64. Alpine, Void and Devuan have only been tried in containers (installing, starting and recording); the rest should work but aren't tested ([Testing status](testing.md)). Anything else can run `droptrace service` from its own startup scripts, or use [Docker](docker.md).

## Troubleshooting

- **The page doesn't load:** run `droptrace status` and `droptrace check`. Another program may hold port 443 or 80 (set `WEB_PORT` / `WEB_REDIRECT_PORT`), or the firewall blocks them. A "not private" warning is the self-signed certificate.
- **"Too many wrong logins":** `sudo droptrace restart` clears the lockout.
- **Two-step sign-in's codes are always wrong, or the phone is lost:** [Troubleshooting](troubleshooting.md#web-page-two-step-sign-in-says-wrong-code).
- **The service won't start, or the install says the monitor isn't recording:** `droptrace check`, then `journalctl -u droptrace -n 50` (systemd) or `/var/log/droptrace.service.log`. On OpenRC up to v0.12.0-beta: [Troubleshooting](troubleshooting.md#openrc-alpine-the-service-runs-but-nothing-is-recorded).
- **Wrong time zone:** `sudo droptrace set TIMEZONE=Australia/Sydney` ([Time zone](configuration.md#time-zone)).

More causes and fixes (raw ICMP socket errors, `status` can't read the logs, "Unknown" verdicts, hops with loss, DNS checks failing): [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Server#troubleshooting).
