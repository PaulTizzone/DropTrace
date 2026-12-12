For MSPs and anyone deploying DropTrace to machines under application control, an EDR or a SOC. It covers which edition to use, the settings for a locked-down install, everything DropTrace connects to, and what it leaves on a machine, so it can be allowed deliberately rather than by exception.

> **Not yet:** releases aren't code-signed (no Authenticode publisher to allow), and DropTrace hasn't been tested on installed systems or reviewed by a person. Until then, pilot it on lab machines only. See [Testing status](https://github.com/PaulTizzone/droptrace/blob/main/docs/testing.md). For how it measures up against the Essential Eight and other baselines, see [Security baselines](Security-Baselines); for what it deliberately doesn't do, [Known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md).

## Which edition

**Use the program (the MSI on Windows, `install.sh` on Linux) for managed fleets.** It's one executable plus the tray app, runs as a low-privilege service, and needs no scripts at run time.

The [scripts edition](Scripts) is for unmanaged or one-off machines. Under application control (WDAC, or AppLocker with script rules) unsigned PowerShell runs in Constrained Language Mode, which blocks the .NET calls the engine needs, so it won't run there until the scripts are signed.

## Locked-down settings

Every setting here also works on a normal install; these are the ones worth changing for a managed or shared machine.

| Setting | Locked-down value | Why |
|---|---|---|
| `DNS_SERVERS` | `system` | By default DropTrace also asks 1.1.1.1 and 8.8.8.8 directly every 30 seconds, which tells "only your DNS is down" apart from a real outage. Many managed networks only allow DNS to their own resolvers or a filtering service, so those queries fail (false DNS alerts) and can look like a filter bypass. `system` asks only the machine's own DNS servers. Both work; the default suits home users. |
| `LOGS_READABLE_BY` | `admins` | The logs, live status and settings show the public IP, router, route and Wi-Fi name. `admins` lets only administrators (root) and the service read them, and only they can ask the service for a speed test. The tray app and dashboard window then only say so (a grey icon, no notifications), so pair it with `TRAY=0`; `check` warns when it still starts at sign-in. |
| `TRAY` (MSI only) | `0` | No tray icon at sign-in. Status comes from the RMM script or `droptrace status` as an administrator. |
| `WEB_PORT` | `0` (the default) | Nothing listens on the network. If you do turn the web page on (at install, with `set`, or in the desktop app's Settings → **Web page**, which needs an administrator to save), it needs a login (`WEB_USER`, and a password set with `droptrace web-password` or in Settings, kept only as a hash) and won't start without one; leave `WEB_NO_LOGIN` at `no`. To stop people turning it on from the desktop app, keep them off the administrators group: saving any setting needs an administrator. |
| `WEB_FIREWALL` | `off` (the default) | Leaves the firewall entirely to you. `on` (`install --firewall`, MSI `WEB_FIREWALL=on`) adds DropTrace's own rule (`DropTrace-web-page` in Windows Firewall) or opens the ports in firewalld or ufw, at install and when the ports change. |
| `PUBLIC_IP_CHECK` | `off`, if outbound HTTPS to the IP services isn't allowed | Otherwise it asks `api.ipify.org` and `icanhazip.com` every 5 minutes (a change of public IP can be evidence of a line drop), and traces to the public IP it gets (the CGNAT check). |
| `TCP_CHECKS` | addresses your firewall allows | The defaults connect to 1.1.1.1 and 8.8.8.8 on port 443. |
| `UPDATE_CHECK` | `off` (the default) | The desktop app never checks GitHub for updates by itself unless this is on. Someone at the machine can still ask once with **Check for updates now** (it only asks GitHub; installing needs an administrator). Deploy upgrades with your RMM instead. |

**Secrets** (`WEBHOOK_URL`, the web page's password) never go on a command line, which EDR tools and process auditing (event 4688) record. They aren't MSI properties. Pipe them in after installing:

```powershell
"WEBHOOK_URL=https://ntfy.example.com/acme" | & "$env:ProgramFiles\DropTrace\droptrace.exe" set --stdin
```

`DropTrace-RMM.ps1` and `install.ps1` do this for you when the secrets are in `-Settings`. The desktop app's Settings page hands a typed secret to its administrator prompt through a file in `C:\ProgramData\DropTrace\pending\`, not the command line. In NinjaOne, keep them in a secure script variable or custom field rather than typed into the script.

### Example: NinjaOne (or any RMM)

> [!WARNING]
> **The RMM scripts are suspended: don't use them until further notice.** `DropTrace-RMM.ps1` and the scripts in `scripts/rmm/` are being reviewed and their requirements rewritten; reviews found problems in them that aren't fixed yet (see [Known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-rmm-scripts-are-suspended)). Deploy the MSI with your RMM's own software deployment instead (`msiexec /i ... /qn TRAY=0 ...`, below).

Once it's back (no release includes it until the rewrite), paste `DropTrace-RMM.ps1` as one script, with script variables `Action` and `Settings`, then run:

```powershell
.\DropTrace-RMM.ps1 -Action Install -NoTray -Settings "DNS_SERVERS=system; LOGS_READABLE_BY=admins; KEEP_DAYS=180"
.\DropTrace-RMM.ps1 -Action HealthCheck -NinjaField dropTraceStatus
```

The script installs only the MSI whose SHA-256 is written into it, and fails cleanly (exit code `2`) on an unknown action or a setting value containing `"`. More: [RMM script](Windows#rmm-script-ninjaone-and-others).

### Example: MSI directly

```powershell
msiexec /i DropTrace-v1.0.0-x64.msi /qn TRAY=0 DNS_SERVERS=system LOGS_READABLE_BY=admins
```

On Linux: `sudo ./install.sh DNS_SERVERS=system LOGS_READABLE_BY=admins`.

### Log folders

A custom `LOG_DIR` gets the same locked-down permissions as the standard one (on Windows: SYSTEM and Administrators full control, the service can write, users can read unless `LOGS_READABLE_BY=admins`). So it must be empty or hold only DropTrace's files; `droptrace check` says if it can't be locked down. Cleanup and compression never follow links, junctions or other reparse points.

The service's account can change its log folders, so what an administrator saves there (a baseline, `droptrace speedtest`, `profile network add`, which run as root or with UAC) never writes through a link: replaced files are written new and renamed into place, log files are opened only if they're plain files with one hard link, and the log folder itself mustn't be a link. On Linux a link made by root is allowed (so `LOG_DIR` can point through one); on Windows the log folder can't be a symbolic link or junction at all: set `LOG_DIR` to the real folder.

## Outbound connections

| What | Where | When | Turn off with |
|---|---|---|---|
| ICMP echo (ping) | `TARGETS` (default 8.8.8.8, 1.1.1.1, 9.9.9.9), `TARGETS6` if the machine has public IPv6, the router | Every second | Change the targets |
| ICMP traceroute and hop pings | Along the route to the first target, up to `TRACE_MAX_HOPS` (20) hops; the first few hops (`HOP_COUNT`) every second | Every 5 minutes (`TRACE_EVERY`), and at each dropout's start and end | `HOP_COUNT=0` (hops only) |
| ICMP traceroute to your public IP | Up to 8 hops, usually answered by your own router | When the public IP is first seen or changes, and hourly while it can't tell (the CGNAT check) | `PUBLIC_IP_CHECK=off` |
| DNS lookups (UDP/TCP 53) | `DNS_SERVERS` (default the system's, 1.1.1.1 and 8.8.8.8), for `DNS_CHECK_NAMES` | Every 30 seconds (`DNS_EVERY`) | `DNS_EVERY=0`, or `DNS_SERVERS=system` |
| TCP connect (no data sent) | `TCP_CHECKS` (default 1.1.1.1:443, 8.8.8.8:443) | Every 30 seconds, every 2 seconds during a dropout | `TCP_EVERY=0` |
| HTTPS | `PUBLIC_IP_URLS` (default `api.ipify.org`, `icanhazip.com`) | Every 5 minutes | `PUBLIC_IP_CHECK=off` |
| HTTPS | Your `WEBHOOK_URL` | When an alert is sent | Leave it empty |
| HTTPS | `speed.cloudflare.com` | Only when someone runs a speed test: the service, when someone asks from the desktop app, or `droptrace speedtest` | Don't run one; `LOGS_READABLE_BY=admins` lets only administrators ask |
| HTTPS or HTTP | `SPEEDTEST_SERVER`, a LibreSpeed server (empty by default) | The same, when LibreSpeed is picked, and only while `SPEEDTEST_LIBRESPEED` is on. Requests from the app name only the provider: the address comes from the settings | `SPEEDTEST_LIBRESPEED=off` (the default); prefer `https://` (`check` warns on `http://`) |
| Ookla's own | Ookla's servers, as [Ookla's Speedtest CLI](Dashboard-and-Exports#ookla-speedtest) chooses (or `SPEEDTEST_OOKLA_SERVER`); it sends each result to Ookla | The same, when Ookla is picked, only while `SPEEDTEST_OOKLA` is on, and only if you've installed the CLI yourself | `SPEEDTEST_OOKLA=off` (the default); don't install it |
| HTTPS | `api.github.com`, `github.com` releases | Desktop app, every six hours with `UPDATE_CHECK=on`, or once when someone chooses **Check for updates now**; `droptrace update`, only when it's run | Off by default |

**Ookla's Speedtest CLI** is the only program DropTrace runs that isn't its own or the system's, and only if you've installed it. It runs it only from fixed places (`/usr/bin/speedtest` or `/usr/local/bin/speedtest`; `C:\Program Files\Ookla\Speedtest CLI\speedtest.exe` or `C:\Program Files\WinGet\Links\speedtest.exe`), never from `PATH`, and only after checking that nobody but administrators can change the program or any folder above it: on Linux each is owned by root and writable by nobody else (a group other than root's can't write), following links first; on Windows each is owned by SYSTEM, Administrators or TrustedInstaller, and nobody else may change it. It's run with an argument list (no shell), with a 3-minute limit and only 4 MB of its output read; Stop ends it. It reads `--version` first and refuses any program that isn't version 1 of Ookla's. On Linux, when the account has no home folder (the service's is `/nonexistent`), the CLI gets `HOME=/nonexistent`, so it keeps nothing. `SPEEDTEST_OOKLA_ACCEPT` is off unless you turn it on: only then does DropTrace pass `--accept-license --accept-gdpr`, for your own acceptance of Ookla's terms.

Inbound: nothing, unless the web page is on (`WEB_PORT`, plus `WEB_REDIRECT_PORT` 80); with `WEB_FIREWALL=on`, the firewall rule `DropTrace-web-page` then allows those ports on private and domain networks only, and on Linux they're opened in firewalld or ufw.

## Expected footprint (for SOC analysts)

**The program on Windows (MSI):**

| Kind | What |
|---|---|
| Files | `C:\Program Files\DropTrace\`: `droptrace.exe`, `droptrace-gui.exe`, `WebView2Loader.dll`, `LICENSE.txt`, example configs |
| Data | `C:\ProgramData\DropTrace\`: `profiles\<name>\` (config), `logs\<name>\` (logs, `.status.json`), `web-cert.pem` / `web-key.pem` if the web page is on, `updates\` (updates being installed by `droptrace update` or the desktop app, admin-only), `pending\` (the desktop app's settings on their way to its administrator prompt: users can add files but not list or read anyone else's; each is deleted as it's read, and refused after 5 minutes), `requests\` (the desktop app asking the service for a speed test, and reporting its update checks for the system log: users can add files but not list or read anyone else's, nobody but administrators with `LOGS_READABLE_BY=admins`; the service can read and delete them but write nothing there, reads only a request's first 256 bytes, and deletes any older than a minute unread) |
| Service | `droptrace` ("DropTrace"), automatic start, runs `droptrace.exe` as its own virtual account **`NT SERVICE\droptrace`**: as unprivileged as LocalService, but shared with no other service, so only DropTrace can read its secrets and change its logs. The folders' permissions name that account's SID (`S-1-5-80-3981340027-2730859088-609921469-1367576150-2363988371`) |
| Startup | `C:\ProgramData\Microsoft\Windows\Start Menu\Programs\StartUp\DropTrace.lnk` runs `droptrace-gui.exe --background` at sign-in (not with `TRAY=0`); Start menu shortcut `DropTrace` |
| Machine `PATH` | `C:\Program Files\DropTrace` added |
| Registry | `HKLM\SYSTEM\CurrentControlSet\Services\EventLog\Application\droptrace` (event log source), `HKLM\Software\DropTrace\Installer` |
| Event log | Application, source `droptrace`: start, stop, settings changes and problems, and the web page's sign-ins (event ID 10 signed in, 11 failed, 12 locked out; on Linux the same lines go to the journal) |
| Firewall | `DropTrace-web-page`, only while the web page and `WEB_FIREWALL` are on |
| Child processes | `C:\Windows\System32\w32tm.exe /query /status` every 10 minutes (clock sync check). At install and settings changes, as an administrator: `netsh.exe` (firewall rule). All run from System32 by full path. Ookla's `speedtest.exe`, only if you've installed it, as above Shortcuts for installs without the MSI are made through the shell's own COM object, not PowerShell, and `check` says if one is missing |
| Network | As above. Pings use Windows' own ICMP API (the one `ping.exe` uses), not raw sockets |

**The program on Linux:** `/usr/local/bin/droptrace`, the web page's ports in firewalld or ufw while it and `WEB_FIREWALL` are on (listed in `/etc/droptrace/firewall`), a `droptrace` system user and group (only the service's user is in it), a `droptrace-logs` group for the people who may read the logs, the service (`droptrace.service`, or OpenRC/runit/SysV with `/usr/local/lib/droptrace/droptrace-service` carrying `CAP_NET_RAW` and `CAP_NET_BIND_SERVICE`), config in `/etc/droptrace/`, logs in `/var/log/droptrace/`, `/var/lib/droptrace/updates/` (root's, 0700: `droptrace update`'s downloads, deleted once it's done), and `/var/lib/droptrace/requests/`, where the desktop app asks the service for a speed test and reports its update checks (the service's, mode 1730: the `droptrace-logs` group can add files but not list them or delete anyone else's; 0700 with `LOGS_READABLE_BY=admins`). See [server: security](Server#security).

**The [Viewer](Viewer)** (`droptrace viewer`, or the portable `droptrace-viewer`), only while someone has it open: it unpacks the file into a private folder in the user's temp folder (`droptrace-viewer-*`, deleted when it closes), and on Windows shows a WebView2 window with its cache in that same folder. Where it uses the browser instead (Linux, or Windows without WebView2), it listens on `127.0.0.1` only, on a random port, behind a one-time key, and stops a few minutes after the page is closed. It makes no outbound connections and needs no administrator rights.

**The analysis cache:** the desktop app, the CLI's reports and exports, and the Viewer keep what the analyser worked out from finished days' raw logs in the user's own cache folder (`%LOCALAPPDATA%\droptrace\analysis`, `~/.cache/droptrace/analysis`, `~/Library/Caches/droptrace/analysis`): one gzipped JSON file per day, readable only by that user, deleted after 60 days unused. It isn't evidence and can be deleted at any time. The service, Docker, and anything run as root, SYSTEM or a service account keep it in memory only, and the service works out at most two days at a time, so a report after a restart stays small (a week of logs: about 70 MB at its peak).

**The scripts edition on Windows:** `C:\Program Files\DropTrace\scripts\` (`DropTrace.ps1`, `droptrace.cmd`, on the machine `PATH`), config and logs in `C:\ProgramData\DropTrace\`, and a visible scheduled task `\DropTrace\droptrace` running `powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "C:\Program Files\DropTrace\scripts\DropTrace.ps1" run` as SYSTEM at startup. It starts no child processes: pings and traceroutes use .NET's own ping class, and its once-a-second loop calls .NET rather than cmdlets, which keeps PowerShell module logging (event 4103) from writing an event every second; script block logging (4104) still records the script, so keep it on and forwarded. `LOGS_READABLE_BY=admins` works there too (`-LogsReadableBy admins` in the RMM install script). `-ExecutionPolicy Bypass` stays until the scripts are signed.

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

**Microsoft Defender:** new, unsigned Go programs are a common source of false positives, and the ASR rule "Block executable files from running unless they meet a prevalence, age, or trusted list criterion" may block them until they're signed and seen widely. For a pilot, allow each release by **file hash** (a Defender for Endpoint "Allow" indicator, or through your EDR's console where it manages Defender), never with a path exclusion: attackers add path exclusions to hide malware, EDR tools such as Huntress watch for them, and a path exclusion stays a blind spot. Submit false positives through the Microsoft Security Intelligence portal.


---
_The short version is in the repository: [docs/hardening.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/hardening.md)._
