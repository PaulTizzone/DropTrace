# Hardened and managed installs

For MSPs and anyone deploying DropTrace to machines under application control, an EDR or a SOC. It covers which edition to use, the settings for a locked-down install, everything DropTrace connects to, and what it leaves on a machine, so it can be allowed deliberately rather than by exception.

> **Not yet:** releases aren't code-signed (no Authenticode publisher to allow), and a person hasn't reviewed it. Pilot it on lab machines first. See [Testing status](testing.md). For how it measures up against the Essential Eight and other baselines, see [Security baselines](security-baselines.md); for what it deliberately doesn't do, [Known limitations](known-limitations.md).

> **More detail:** the [Hardened and managed installs page in the Wiki](https://github.com/PaulTizzone/droptrace/wiki/Hardened-and-Managed-Installs) has the complete footprint, Ookla's checks, NinjaOne examples and Defender guidance.

## Which edition

**Use the program (the MSI on Windows, `install.sh` on Linux) for managed fleets.** It's one executable plus the tray app, runs as a low-privilege service, and needs no scripts at run time.

## Locked-down settings

Every setting here also works on a normal install; these are the ones worth changing for a managed or shared machine.

| Setting | Locked-down value | Why |
|---|---|---|
| `DNS_SERVERS` | `system` | By default DropTrace also asks 1.1.1.1 and 8.8.8.8 directly every 30 seconds, which tells "only your DNS is down" apart from a real outage. Many managed networks only allow DNS to their own resolvers or a filtering service, so those queries fail (false DNS alerts) and can look like a filter bypass. `system` asks only the machine's own DNS servers. Both work; the default suits home users. |
| `LOGS_READABLE_BY` | `admins` | The logs, live status and settings show the public IP, router, route and Wi-Fi name. `admins` lets only administrators (root) and the service read them, and only they can ask the service for a speed test. The tray app and dashboard window then only say so (a grey icon, no notifications), so pair it with `TRAY=0`; `check` warns when it still starts at sign-in. A change reaches the logs already there too. |
| `TRAY` (MSI only) | `0` | No tray icon at sign-in. Status comes from `droptrace status` as an administrator. |
| `WEB_PORT` | `0` (the default) | Nothing listens on the network. If you do turn the web page on (at install, with `set`, or in the desktop app's Settings → **Web page**, which needs an administrator to save), it needs a login (`WEB_USER`, and a password set with `droptrace web-password` or in Settings, kept only as a hash) and won't start without one; leave `WEB_NO_LOGIN` at `no`. To stop people turning it on from the desktop app, keep them off the administrators group: saving any setting needs an administrator. |
| Two-step sign-in | on | With the web page on, set it up (Settings → Web page → **Two-step sign-in**, or `droptrace web-mfa setup`) so a stolen password alone can't sign in. `/metrics` stays password-only (Prometheus can't type a code): leave `METRICS` off unless you use it. |
| `WEB_SETTINGS` | `off` | With the web page on, someone signed in can change the settings (fenced in: never the page's own HTTPS, ports, firewall rule or login, nor logs; [server](server.md#settings-from-the-web-page)). `off` makes the page read-only, so its login can't change anything. MSI `WEB_SETTINGS=off`. Already off in Docker unless `DT_WEB_SETTINGS=on`, which saves nothing there, but lets someone signed in see the settings (never a secret), run speed tests and send test pings and alerts. |
| `WEB_FIREWALL` | `off` (the default) | Leaves the firewall entirely to you. `on` (`install --firewall`, MSI `WEB_FIREWALL=on`) adds DropTrace's own rule (`DropTrace-web-page` in Windows Firewall) or opens the ports in firewalld or ufw, at install and when the ports change. |
| `PUBLIC_IP_CHECK` | `off`, if outbound HTTPS to the IP services isn't allowed | Otherwise it asks `api.ipify.org` and `icanhazip.com` every 5 minutes and when a dropout ends (a change of public IP can be evidence of a line drop), and traces to the public IP it gets (the CGNAT check). |
| `TCP_CHECKS`, `TLS_CHECKS` | addresses your firewall allows | The defaults connect to 1.1.1.1 and 8.8.8.8 on port 443. |
| `UPDATE_CHECK` | `off` (the default) | Neither the desktop app nor the service checks GitHub for updates by itself unless this is on. Then both ask every six hours, and a release that fixes a security issue raises an alert; checking installs nothing. Someone at the machine can still ask once with **Check for updates now** (it only asks GitHub; installing needs an administrator). Deploy upgrades with your RMM instead. |
| `UPDATE_AUTO` | `off` (the default) if you deploy updates yourself | Nothing is installed without an administrator. `security` or `all` installs signed releases unattended, as SYSTEM or root, from a scheduled task or systemd timer of its own; the service still can't install anything. Trust then rests on DropTrace's release key and its owner's approval of each release: releases aren't code-signed, and no person has reviewed the elevated code. Use it only where patching late is the bigger risk, with `UPDATE_DELAY` to let a bad release be noticed. Only an administrator on the computer can change it, never the web page. ([Automatic updates](automatic-updates.md)) |

**Secrets** (the web page's password, an alert channel's URL, token or password) never go on a command line, which EDR tools and process auditing (event 4688) record. They aren't MSI properties. Pipe them in after installing:

```powershell
"ALERT_1_TYPE=ntfy`nALERT_1_URL=https://ntfy.example.com/acme" | & "$env:ProgramFiles\DropTrace\droptrace.exe" set --stdin
```

`install.ps1` does this for you when the secrets are in `-Settings`. The desktop app's Settings page hands a typed secret to its administrator prompt through a file in `C:\ProgramData\DropTrace\pending\`, not the command line.

### Example: MSI directly

```powershell
msiexec /i DropTrace-v1.0.0-x64.msi /qn TRAY=0 DNS_SERVERS=system LOGS_READABLE_BY=admins
```

On Linux: `sudo ./install.sh DNS_SERVERS=system LOGS_READABLE_BY=admins`. Deploy the MSI with your RMM's own software deployment. The RMM scripts are suspended, pending the scripts' rewrite. The log-folder rules (links, junctions, permissions): [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Hardened-and-Managed-Installs#example-ninjaone-or-any-rmm).

## Outbound connections

What's required, what's optional and how to allow only DropTrace: [Network lockdown](network-lockdown.md).

| What | Where | When | Turn off with |
|---|---|---|---|
| ICMP echo (ping) | `TARGETS` (default 8.8.8.8, 1.1.1.1, 9.9.9.9), `TARGETS6` if the machine has public IPv6, the router | Every second | Change the targets |
| ICMP traceroute and hop pings | Along the route to the first target, up to `TRACE_MAX_HOPS` (20) hops; the first few hops (`HOP_COUNT`) every second | Every 5 minutes (`TRACE_EVERY`), and at each dropout's start and end | `HOP_COUNT=0` (hops only) |
| ICMP traceroute to your public IP | Up to 8 hops, usually answered by your own router | When the public IP is first seen or changes, and hourly while it can't tell (the CGNAT check) | `PUBLIC_IP_CHECK=off` |
| DNS lookups (UDP/TCP 53) | `DNS_SERVERS` (default the system's, 1.1.1.1 and 8.8.8.8), for `DNS_CHECK_NAMES` | Every 30 seconds (`DNS_EVERY`) | `DNS_EVERY=0`, or `DNS_SERVERS=system` |
| TCP connect (no data sent) | `TCP_CHECKS` (default 1.1.1.1:443, 8.8.8.8:443) | Every 30 seconds, every 2 seconds during a dropout | `TCP_EVERY=0` |
| TLS handshake (no request sent) | `TLS_CHECKS` (default 1.1.1.1:443, 8.8.8.8:443) | Every 30 seconds (`TLS_EVERY`) | `TLS_EVERY=0` |
| ICMP echo with don't-fragment set, up to 1500 bytes | The first target | About a dozen pings shortly after the start, then every hour (`MTU_EVERY`) | `MTU_EVERY=0` |
| HTTPS | `PUBLIC_IP_URLS` (default `api.ipify.org`, `icanhazip.com`) | Every 5 minutes | `PUBLIC_IP_CHECK=off` |
| HTTPS | Each webhook alert channel's `ALERT_n_URL` | When an alert is sent | No webhook channels |
| SMTP (STARTTLS on 587, TLS on 465, plain text on 25 only to your own network) | Each email channel's `ALERT_n_SMTP_HOST` | When an alert is sent; the server's certificate is checked, and a password goes only over TLS | No email channels |
| HTTPS | `speed.cloudflare.com` | Only when someone runs a speed test: the service, when someone asks from the desktop app, or `droptrace speedtest`; and at `SPEEDTEST_TIMES` while `SPEEDTEST_SCHEDULE` is on | `SPEEDTEST_SCHEDULE=off` (the default), and don't run one; `LOGS_READABLE_BY=admins` lets only administrators ask |
| HTTPS or HTTP | `SPEEDTEST_SERVER`, a LibreSpeed server (empty by default) | The same, when LibreSpeed is picked (or is `SPEEDTEST_PROVIDER`, for scheduled tests), and only while `SPEEDTEST_LIBRESPEED` is on. Requests from the app name only the provider: the address comes from the settings | `SPEEDTEST_LIBRESPEED=off` (the default); prefer `https://` (`check` warns on `http://`) |
| Ookla's own | Ookla's servers, as [Ookla's Speedtest CLI](dashboard.md#ookla-speedtest) chooses (or `SPEEDTEST_OOKLA_SERVER`); it sends each result to Ookla | Only when someone runs a test with Ookla picked (never on the schedule), only while `SPEEDTEST_OOKLA` is on, and only if you've installed the CLI yourself | `SPEEDTEST_OOKLA=off` (the default); don't install it |
| HTTPS | `api.github.com`, `github.com` releases (which redirect to `release-assets.githubusercontent.com`) | Desktop app, every six hours with `UPDATE_CHECK=on`, or once when someone chooses **Check for updates now**; the service, every six hours with `UPDATE_CHECK=on`, web page or not; `droptrace update`, only when it's run; automatic updates, at most every six hours and when they install, with `UPDATE_AUTO` on. A check reads the latest version and, for a newer one, its `release.json`, `SHA256SUMS` and signature, kept in memory | Off by default |

**Ookla's Speedtest CLI** is the only program DropTrace runs that isn't its own or the system's, and only if you've installed it. It runs it only from fixed places, never from `PATH`, and only after checking that nobody but administrators can change it or the folders above it. How: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Hardened-and-Managed-Installs#outbound-connections).

**The requests folder** (`/var/lib/droptrace/requests`, `C:\ProgramData\DropTrace\requests`) is how the desktop app and the command line ask the service for a speed test, log an update check, or change a [Diagnostics](dashboard.md#diagnostics) entry. Anyone who may read the logs can add a request (with `LOGS_READABLE_BY=admins`, administrators only). Requests are opened without following links, ignored after a minute, and checked strictly: 256 bytes at most, 96 KB for a Diagnostics change, or 14 MB for one with a photo (one a request, and one such request read at a time; its size in pixels is checked before it's decoded, and only JPEG and PNG are taken), whose every field is checked against a fixed list or a length limit, with control characters taken out and unknown fields refused; at most 10 Diagnostics changes a minute (upgrading an old entry, possible once for each, isn't counted). A Diagnostics entry is the person's own note, not a measurement, and each change is logged. In Docker the same folder is in the container's own `/tmp`, for `docker exec` only.

Inbound: nothing, unless the web page is on (`WEB_PORT`, plus `WEB_REDIRECT_PORT` 80); with `WEB_FIREWALL=on`, the firewall rule `DropTrace-web-page` then allows those ports on private and domain networks only, and on Linux they're opened in firewalld or ufw.

## Expected footprint (for SOC analysts)

**Windows (MSI):** programs in `C:\Program Files\DropTrace\` (`droptrace.exe`, `droptrace-gui.exe`, `WebView2Loader.dll`); data in `C:\ProgramData\DropTrace\` (config, logs, certificate when the web page is on, and `updates\`, `pending\` and `requests\` working folders); the service `droptrace` running as the virtual account **`NT SERVICE\droptrace`**; a second, demand-start service `droptrace-settings` (LocalSystem with a write-restricted token, `NT SERVICE\droptrace-settings`, which can write only DropTrace's folders) that the web page's saves start and that stops when done, plus a `web-settings\` working folder; a sign-in shortcut for the tray app (not with `TRAY=0`); the machine `PATH`; the event log source `droptrace`; the firewall rule `DropTrace-web-page` only while the web page and `WEB_FIREWALL` are on; the files `installed-by` and `auto-update.json` in the data folder; the scheduled task `DropTrace automatic updates` (SYSTEM, hourly, runs `droptrace.exe update --auto`, which starts `msiexec.exe` for an update) only while `UPDATE_AUTO` is on; and child processes `w32tm.exe` (clock check, every 10 minutes) and `netsh.exe` (at install and settings changes), run from System32 by full path.

**Linux:** `/usr/local/bin/droptrace`, a `droptrace` user and group, a `droptrace-logs` group, the service, config in `/etc/droptrace/`, logs in `/var/log/droptrace/`, and working folders under `/var/lib/droptrace/`; with systemd, `droptrace-settings.path` and `droptrace-settings.service`, the web page's settings helper (root, confined to DropTrace's three folders with no network), started only by a save from the web page, and `droptrace-update.timer` and `droptrace-update.service` (root, hourly, runs `droptrace update --auto`) only while `UPDATE_AUTO` is on. See [server: security](server.md#security).

**The [Viewer](viewer.md)** unpacks into a private temporary folder deleted on close, listens on `127.0.0.1` only (or uses a WebView2 window), makes no outbound connections and needs no administrator rights. [In the browser](viewer.md#in-your-browser), the file stays in the page's memory and is never uploaded. **The analysis cache** (one gzipped JSON file per day in the user's own cache folder, deleted after 60 days unused) isn't evidence and can be deleted at any time. **`droptrace configurator`** listens the same way, only while someone has run it: `127.0.0.1`, a random port and a one-time key. It makes no outbound connections, reads the profiles' settings files but never `secrets.conf`, and writes nothing (`--out` saves its page in the folder you name).

The full file, registry, permission and folder listings, and the service account's SID: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Hardened-and-Managed-Installs#expected-footprint-for-soc-analysts).

## Application control

**Files to allow** (the program): `droptrace.exe`, `droptrace-gui.exe` and `WebView2Loader.dll` in `C:\Program Files\DropTrace\`, and the MSI itself. `WebView2Loader.dll` is Microsoft's, signed by Microsoft. The others aren't signed yet, so for now:

- **AppLocker**: the default rules already allow everything in `C:\Program Files`, which only administrators can write to. A hash rule per release is stricter.
- **WDAC**: allow each release by hash, e.g. a supplemental policy made from the installed files:

  ```powershell
  New-CIPolicy -Level Hash -ScanPath "C:\Program Files\DropTrace" -FilePath .\DropTrace.xml -UserPEs
  Set-CIPolicyIdInfo -FilePath .\DropTrace.xml -SupplementsBasePolicyID <your base policy ID>
  ```

  Hash rules change with every release. Once releases are signed, a FilePublisher rule on the publisher replaces them.
- **SYSTEM**: AppLocker doesn't apply to processes running as SYSTEM by default; WDAC does. The program's service runs as its own virtual account, so both apply to it.

**Microsoft Defender:** new, unsigned Go programs often draw false positives, and the ASR prevalence rule may block them until they're signed and widely seen. For a pilot, allow each release by **file hash**, never with a path exclusion (attackers use those to hide malware). More: [Wiki](https://github.com/PaulTizzone/droptrace/wiki/Hardened-and-Managed-Installs#application-control).
