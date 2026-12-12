# Web page

- In every build, **off by default** (`WEB_PORT="0"`). "Server" is an install option: `install.sh --server` / MSI `WEB_PORT=443` write the port into the config; `--http` gives plain HTTP on 80.
- GET/HEAD only, unless web Settings is on (below); at most two downloads at once, server timeouts; nosniff, frame DENY, no-referrer and a CSP. Shows the monitored profile only.

## Settings from the web page (#80, Paul 2026-12-12)

The web page has what the desktop app has (Settings, Profiles, the speed test, Re-measure), apart from notifications and what's fenced off below. The web login counts like a sudo password (Paul): the design keeps it from becoming more than that, and keeps a flaw in the network-facing service from reaching the rest of the system.

- **`WEB_SETTINGS`** (`on` by default, Paul's choice): saving from the web page. Never with `WEB_NO_LOGIN=yes` (no login, no saving). Changed only by `set`, the desktop app or an install: the web page's save refuses it.
- **Requests:** POST only to the page's own routes, only while saving is allowed; each must carry `X-DropTrace: 1` and `Content-Type: application/json` (so another site can't send one without a CORS preflight, which is never allowed), and an `Origin` or `Sec-Fetch-Site`, when sent, must be this page's own. Bodies capped at 64 KiB.
- **Secrets** (`WEB_PASSWORD`, `WEBHOOK_URL`) are write-only ("set" / "not set") and refused over plain HTTP. A pasted `WEB_PASSWORD_HASH` is refused: only a typed password, saved as its hash.
- **Who saves:** never the service. It checks the changes with Settings' own rules and the fences, then writes a request (no paths: the profile's name and the changes) into its requests folder. A root helper (`droptrace apply-web-settings`) applies it and restarts the service; `SETTINGS CHANGED (from the web page, by USER from ADDRESS)` goes in the system log.
- **The helper trusts nothing from the service:** it reads only regular files the service's account owns (no links), at most 64 KiB, at most two minutes old, deletes each, re-checks `WEB_SETTINGS`, the login and every fence against the current files, and writes only the files it works out itself from the config folder and a checked profile name: droptrace.conf, events.conf, report.conf, secrets.conf, the baseline and the change notes. Answers go in a folder only it writes.
- **The OS holds the helper to that:**
  - Linux (systemd only): `droptrace-settings.path` watches the requests folder and starts `droptrace-settings.service` (oneshot, root) with `ProtectSystem=strict` and `ReadWritePaths=` only `/etc/droptrace`, `/var/log/droptrace`, `/var/lib/droptrace` (and `-/etc/ufw -/lib/ufw` for `WEB_FIREWALL` with ufw), `CapabilityBoundingSet=CAP_CHOWN CAP_FOWNER CAP_DAC_OVERRIDE CAP_NET_ADMIN`, `ProtectHome`, `PrivateTmp`, `PrivateDevices`, `NoNewPrivileges`, `RestrictAddressFamilies=AF_UNIX AF_NETLINK`, `SystemCallFilter=@system-service`. Folders: `/var/lib/droptrace/web-settings/in` (droptrace 0700: the service writes) and `out` (root:droptrace 0750: the helper writes).
  - Windows: a demand-start service `droptrace-settings` (LocalSystem, `SERVICE_SID_TYPE_RESTRICTED`: a write-restricted token, so it can write only where `NT SERVICE\droptrace-settings` is granted: the profiles and logs folders and its `out` folder). The main service may start it (`SERVICE_START` for `NT SERVICE\droptrace`) and nothing else. Made by `install` and `msi-configure`, removed by uninstall. If the restricted token can't change the firewall rule, the firewall settings are command-only on Windows.
  - Other inits (OpenRC, runit, SysV) and Docker: no helper, so no saving: the page shows the `droptrace set` commands (Docker: the `DT_` lines for docker-compose.yml).
- **Fences** (`config.WebSaveCheck`, used by the service and again by the helper): `WEB_SETTINGS`, `WEB_CERT`, `WEB_KEY`, `WEB_PASSWORD_HASH` can't be changed; `WEB_TLS` only `on`; `WEB_NO_LOGIN` only `no`; `LOG_DIR` empty or a folder inside the default logs folder (no `..`, no links on the path); ports, `WEB_BIND`, `WEB_FIREWALL`, `WEB_TRUSTED_PROXY`, `LOGS_READABLE_BY` and the rest as the config's own checks allow. Profiles: new, rename, delete, Monitor; not Import… (an upload). Not from the web page: cleanup, service stop/start, Install update (the page shows the update commands).
- **Speed test and Re-measure:** the service runs them itself (its own monitor); Re-measure's baseline is saved by the helper.

## HTTPS

- `WEB_TLS="on"` by default: a self-signed ECDSA certificate for the machine's names and addresses, valid 10 years, made by install (or the first start that can write it), never renewed by itself (`droptrace cert renew`). `WEB_CERT` / `WEB_KEY` use the person's own. Proper certificates after v1.0: #22.
- `WEB_REDIRECT_PORT="80"` only redirects to HTTPS (307, same host and path). No HSTS (self-signed).

## Login

- Required: WEB_USER + password (HTTP basic auth; /healthz stays open). Without one the page doesn't start (the monitor keeps recording; `check` and `install` say why) unless `WEB_NO_LOGIN="yes"`.
- Lockout per address: `WEB_LOGIN_ATTEMPTS="5"`, `WEB_LOGIN_LOCKOUT="1h"`, in memory, event EVENT_WEB_LOCKOUT. At the 10,000-address cap unlocked addresses are forgotten first. `WEB_TRUSTED_PROXY` for X-Forwarded-For (rightmost non-proxy address).
- **The password is stored only as a hash:** `WEB_PASSWORD_HASH` in secrets.conf, `pbkdf2-sha256$<iterations>$<salt>$<key>` (PBKDF2-HMAC-SHA256 on crypto/hmac, since Go 1.22 lacks crypto/pbkdf2; 600,000 iterations, 16-byte salt, 32-byte key; 10,000–10,000,000 accepted).
- Set with `droptrace web-password` (asks twice without echo; `--user NAME` saves WEB_USER with it, and it asks for one when WEB_USER is empty; `--stdin`; `--print` only prints a hash), or `set WEB_PASSWORD=...` (saved as its hash), or a hash pasted in. A plain WEB_PASSWORD is read only from a v0 config (until upgraded) or `DT_WEB_PASSWORD` (Docker: hashed in memory, never saved); in a current-format file it's ignored with a warning.
- WEB_USER without a password is allowed: the page stays off (as with no login), and `set` and `check` say so (#9). A password without WEB_USER is refused. No colon in WEB_USER (basic auth can't carry one).
- A matched login is cached in memory (SHA-256 of user and password, at most 16); wrong ones always take the slow path.
- Sign-ins are logged: every wrong one with why (wrong user name or password, never what was typed), every lockout, and a right one once per address an hour (or after a failure). DropTrace's system log (`WEB LOGIN`, `WEB LOGIN FAILED`, `WEB LOGIN LOCKED OUT`) and the OS log (journal; Windows Application log, event IDs 10, 11, 12).
- Without a login (WEB_NO_LOGIN=yes) reports and downloads leave out report.conf's service details. METRICS is behind the login.

## Firewall (`WEB_FIREWALL="off"` by default, #38)

- Windows: one named rule `DropTrace-web-page` (the service's exe, the page and redirect ports, private and domain networks only).
- Linux: opens the same ports in firewalld when it's running, or ufw when it's active (permanent and runtime, no reload). Plain nftables/iptables are never changed (their rules don't survive a restart without the distro's own save): with `WEB_FIREWALL=on` and neither firewalld nor ufw, install, `set` and `profile use` print the exact `nft insert rule` (the first chain hooked to input) or `iptables`/`ip6tables -I INPUT` commands, and how that system keeps them after a restart (Paul, 2026-12-10, #38). The ports it opened are recorded in `<config root>/firewall`, and only those are ever closed (a port already open isn't recorded).
- Synced by install, the MSI, `set` / desktop Settings (active profile) and `profile use`; uninstall closes them.
- Opened only when asked (Paul, 2026-12-10): `install --firewall`, MSI `WEB_FIREWALL=on`, or `set` / Settings. Off (the default; `set WEB_FIREWALL=off` closes what DropTrace opened) leaves the firewall to the administrator. Not in Docker (`composeSkip`) or user mode.
