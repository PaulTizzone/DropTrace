How DropTrace measures up against common cybersecurity baselines, edition by edition, and what to do where it falls short.

DropTrace is free and built at no cost (see the notice in the [README](https://github.com/PaulTizzone/droptrace/blob/main/README.md)), so it doesn't meet every control a baseline expects: some need money (a code-signing certificate, an independent audit, a professional code review) or more people than one maintainer. This page says which controls apply, which editions meet them, which don't, and the workaround where there is one. The [summary](#summary) at the end lists every gap in one table.

> [!IMPORTANT]
> **Nothing here has been tested on installed systems yet** ([Testing status](https://github.com/PaulTizzone/droptrace/blob/main/docs/testing.md)). The marks come from the code, the CI checks and the documentation of the current main branch (ahead of the next release), not from a lab or an audit. Check them yourself before you rely on them, and pilot DropTrace on lab machines first.

## How to read this page

Each requirement gets a row, and each edition a mark:

| Mark | Meaning |
|---|---|
| 🟢 Met | The edition meets it as it ships, or with a documented setting. |
| 🟡 Not met, workaround | The edition doesn't meet it, but there's a workaround (for example, your organisation signs the release itself). The notes under the table give it. |
| 🔴 Not met, no workaround | The edition doesn't meet it and nothing short of changing DropTrace would. The notes say "No workaround". |
| N/A | Not applicable: the requirement doesn't apply to that edition. |

The editions:

| Column | What it means |
|---|---|
| **Scripts** | The [scripts edition](Scripts) (PowerShell on Windows, bash on Linux), installed as a service unless the notes say otherwise. |
| **CLI** | The `droptrace` program installed as a service with no web page and no window (Windows: `droptrace.exe install`; Linux: `install.sh`). |
| **Server** | The same program with its web page turned on (`install --server`, or the MSI with `WEB_PORT`). |
| **Docker** | The container image run with the supplied `docker-compose.yml`. |
| **GUI** | The desktop app: on Windows the MSI (service, tray app and dashboard window), on Linux `install.sh --gui`. |

The [DropTrace Viewer](Viewer) isn't a service and keeps nothing, so it has [its own short section](#the-droptrace-viewer) rather than columns in every table.

Not assessed: the RMM scripts (`DropTrace-RMM.ps1`, `scripts/rmm/`), which are [suspended](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-rmm-scripts-are-suspended), and the scripts on macOS. The Scripts columns describe the scripts as they were last released, which are [on hold for a rewrite](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite); they'll be reassessed then.

## Baselines

### ASD Essential Eight

Assessed against the [Essential Eight maturity model](https://www.cyber.gov.au/business-government/asds-cyber-security-frameworks/essential-eight/essential-eight-maturity-model) (November 2023 update) and ASD's mapping of it to the ISM (October 2024). Each row gives the lowest maturity level that asks for it (**ML**; a requirement stays at every level above) and the ISM controls it comes from.

The Essential Eight is a set of controls for an organisation's own Windows networks, not a product certification, so no software "is Essential Eight compliant" by itself. Each row asks instead: **deployed as documented, does this edition let you meet the requirement, get in the way of it, or not touch it?** Requirements that are only about your own processes (asset discovery schedules, approving privileged access, analysing logs, incident response, backup administration) are listed under each strategy as *your organisation's*: DropTrace neither helps nor hinders them. Linux editions are assessed against the Linux equivalent of each control (for example, application control with fapolicyd).

#### 1. Application control

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| AC1 | Can be allowed by your application control rules (ISM-0843, 1490, 1656, 1657) | 1 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 |
| AC2 | Runs only from folders standard users can't write to (ISM-1870, 1871) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| AC3 | Needs nothing on Microsoft's recommended block rules (ISM-1544) | 2 | 🟢 | N/A | 🟢 | N/A | 🟢 | N/A | N/A | 🟢 | N/A |
| AC4 | Loads no drivers (ISM-1658, 1659) | 3 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |

- **AC1:** nothing is code-signed yet ([why](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#releases-arent-code-signed)), so no rule can allow DropTrace by publisher. Workaround: allow each release by file hash (WDAC, AppLocker or fapolicyd; [how](Hardened-and-Managed-Installs#application-control)), or sign the builds you've reviewed with your own certificate and allow that. Docker: pin the image by digest (`ghcr.io/paultizzone/droptrace@sha256:…`) once you've reviewed it, since the image isn't signed either. **Scripts on Windows** need more: under WDAC, or AppLocker with script rules, unsigned PowerShell runs in Constrained Language Mode, which blocks the .NET calls the engine makes, so it doesn't run at all. Workaround: sign `DropTrace.ps1` and `install-windows.ps1` with your own certificate and allow it, or use the MSI.
- **AC2:** the programs live in `C:\Program Files\DropTrace` and `/usr/local/bin`, the scripts in `C:\Program Files\DropTrace\scripts`, and the container's filesystem is read-only. The Windows desktop app's updater copies the MSI into an administrators-only folder and checks its hash again before running it. The dashboard window's cache in `%LOCALAPPDATA%` holds no programs.
- **AC3:** the programs start only `w32tm.exe` and `netsh.exe` (and the MSI, `msiexec.exe`), all from System32 by full path; the scripts run Windows PowerShell 5.1. None of these is on the block rules.
- **AC4:** pings and traceroutes use Windows' own ICMP API (or raw sockets on Linux, the system's `ping` and `traceroute` for the scripts). There's no driver or kernel module.
- *Your organisation's:* validating rulesets (ISM-1582), logging allowed and blocked events (ISM-1660), and the logging and incident steps every strategy shares at ML2 and ML3 (ISM-1815, 1906, 1907, 0109, 1228, 0123, 0140, 1819).

#### 2. Patch applications

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| PA1 | Found by asset discovery and vulnerability scanners (ISM-1807, 1808, 1698, 1700) | 1 | 🟡 | 🟡 | 🟢 | 🟡 | 🟢 | 🟡 | 🟢 | 🟢 | 🟡 |
| PA2 | Updates can be deployed by your own tools, in place (ISM-1690, 1693, 1876) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| PA3 | Security fixes come out within the patch timeframes (48 hours to one month) (ISM-1690, 1693, 1876) | 1 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 |
| PA4 | Which versions are supported is clear (ISM-1905, 0304) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |

- **PA1:** on Windows the MSI and `droptrace install` both register DropTrace, with its version, under Installed apps, where inventory and vulnerability tools look. On Linux it isn't installed through a package manager, so tools that read the package database miss it, and the scripts edition registers nowhere. Workaround: scan the program with a tool that reads Go binaries (Trivy, Grype, or `govulncheck -mode=binary /usr/local/bin/droptrace`), or collect `droptrace version` with your RMM (the scripts have the same command). Container scanners find the image's Go binary as they would any other.
- **PA2:** the MSI upgrades in place silently (`msiexec /i … /qn`, from your RMM), the Linux installer and the scripts' setup update in place when run again, and Docker updates with `docker compose pull`. Settings are kept and older files upgraded ([Updating](Updating-and-Uninstalling)). Nothing updates by itself: update checks are off by default and the service never goes online for them, so updates go through your change process.
- **PA3:** DropTrace has one unpaid maintainer, so there's no guaranteed time to a fix; The programs have Go's standard library compiled in, so a security fix in Go itself (in its TLS or HTTP code, say) needs a new DropTrace release; CI checks for known vulnerabilities on every change, and daily against both the main branch and the latest release's own programs, so a newly published one is noticed within a day. Workaround: watch the repository's releases and advisories and scan the binaries yourself (PA1). If a fix is late, build it yourself from source with a patched Go (anyone may: [MIT License](https://github.com/PaulTizzone/droptrace/blob/main/LICENSE)), turn off what's affected (the web page, for most), or remove it. The scripts have no compiled-in libraries (they use the system's PowerShell, `ping` and `traceroute`, which your OS patching covers), but fixes to the scripts themselves wait for a release in the same way.
- **PA4:** only the latest release is supported ([SECURITY.md](https://github.com/PaulTizzone/droptrace/blob/main/SECURITY.md)), and every edition updates in place, so "unsupported" means "not the latest". DropTrace is still pre-release.
- *Your organisation's:* scanning schedules and patching to the timeframes (ISM-1699, 1691, 1692, 1901), removing unsupported applications, and the shared logging and incident steps.

#### 3. Patch operating systems

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| PO1 | Runs on current, supported OS releases (ISM-1501, 1407) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| PO2 | Doesn't hold back OS, driver or firmware updates (ISM-1695, 1696, 1697, 1904) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |

- **PO1:** it runs on Windows 11, Windows 10 and Server 2016–2025, and current Linux distributions; it never needs an old release. Only Windows 11 Pro, Server 2022, Debian 13, Arch Linux and RHEL 10 are tested ([Testing status](https://github.com/PaulTizzone/droptrace/blob/main/docs/testing.md)). The Linux desktop app is built on Ubuntu 22.04 so it also runs on newer ones.
- **PO2:** it brings no drivers, firmware or OS components of its own. The dashboard window uses the system's Edge WebView2 Runtime (kept up to date by Microsoft) or the distribution's WebKitGTK, both patched with the OS. The Docker image has no operating system in it (only the program and CA certificates), so there's nothing in it to patch apart from DropTrace itself.
- *Your organisation's:* everything else in this strategy.

#### 4. Multi-factor authentication

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| MF1 | Adds no sign-in that goes around your own (ISM-0974, 1173) | 2 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| MF2 | The web page has MFA when reachable from the internet (ISM-1504, 1872) | 1 | N/A | N/A | N/A | N/A | 🟡 | 🟡 | 🟡 | N/A | N/A |
| MF3 | The web page has MFA on your own network (ISM-0974, 1682) | 2 | N/A | N/A | N/A | N/A | 🟡 | 🟡 | 🟡 | N/A | N/A |
| MF4 | Sign-ins to the web page are logged (ISM-1683) | 2 | N/A | N/A | N/A | N/A | 🟢 | 🟢 | 🟢 | N/A | N/A |

- **MF1:** the scripts, the CLI and the desktop app have no login of their own: they're used by whoever is signed in to the machine, and every change that needs an administrator goes through the system's own prompt (UAC on Windows, polkit on Linux), so whatever MFA you have for signing in and elevating covers them. The one thing the desktop app may ask the service for without a prompt is a speed test (Quick, Full or Stop, never another server), which connects to `speed.cloudflare.com`; `LOGS_READABLE_BY=admins` leaves that to administrators. The web page refuses to start without a login unless `WEB_NO_LOGIN="yes"` is set, so don't set it.
- **MF2, MF3:** the web page has one user name and password, with no second factor ([why](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-web-pages-login-is-a-password-only)). Workaround: never forward a port to it; keep `WEB_BIND` on `127.0.0.1` and put it behind a reverse proxy that signs people in with phishing-resistant MFA (Microsoft Entra application proxy, Cloudflare Access, Authentik), with `WEB_TRUSTED_PROXY` set. Or leave the web page off (the default) and read reports on the machine.
- **MF4:** every wrong login, every lockout and each address's sign-in (once an hour, since the browser sends the login with every request) go to DropTrace's system log (`.system.log`) and the system's log: the journal on Linux, and the Windows Application log with their own event IDs (10 signed in, 11 failed, 12 locked out), for your SIEM to collect ([details](Server#security)). What was typed is never logged. Behind an MFA proxy, collect its logs too.
- *Your organisation's:* MFA for online services, data repositories and customers, the strength of the factors (ISM-1401), and the shared logging and incident steps.

#### 5. Restrict administrative privileges

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| RA1 | The service runs with only the privileges it needs (ISM-1508) | 3 | 🟡 | 🟡 | 🟢 | 🟢 | 🟢 | 🟢 | 🟡 | 🟢 | 🟢 |
| RA2 | Everyday use needs no administrator rights (ISM-0445, 1380) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| RA3 | Its administrator prompts can't be used to change more than its own settings | 1 | N/A | N/A | N/A | N/A | N/A | N/A | N/A | 🟡 | 🟡 |
| RA4 | Installing and updating doesn't need a privileged account to browse the web (ISM-1175) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| RA5 | Its service account has no password to manage (ISM-1685) | 2 | N/A | N/A | 🟢 | 🟢 | 🟢 | 🟢 | N/A | 🟢 | 🟢 |
| RA6 | Works with memory integrity, LSA protection and Credential Guard (ISM-1896, 1861, 1686, 1897) | 3 | 🟢 | N/A | 🟢 | N/A | 🟢 | N/A | N/A | 🟢 | N/A |

- **RA1:** the program's service runs as its own unprivileged account: `NT SERVICE\droptrace` on Windows, and the `droptrace` system user with only the two capabilities it needs (raw sockets and ports below 1024) on Linux. The **scripts** service runs as SYSTEM on Windows and as root (fenced in by systemd) on Linux ([why](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-scripts-linux-service-runs-as-root)). Workaround: install the scripts per user (they then run as that person, only while they're signed in), or use the program. **Docker** runs as root inside the container, with every capability but those two dropped, no way to gain more and a read-only filesystem ([why](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#docker-needs-host-networking-and-runs-as-root-inside)). Workaround: run it on a host or VM set aside for it, with the Compose file's settings kept; or run the server edition directly on the host instead.
- **RA2:** viewing the dashboard, the tray icon, `droptrace status` and exports need no administrator rights (with the default `LOGS_READABLE_BY=users`); the web page is read-only. Only changing settings and installing need them. With `LOGS_READABLE_BY=admins` only administrators can read the logs, by design.
- **RA3:** saving settings in the desktop app opens an administrator prompt, and the prompt can't show what's being saved ([why](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-administrator-prompt-doesnt-show-whats-being-saved)). The program run through it only saves DropTrace's own settings, through the same checks as `droptrace set`. Workaround: on managed machines install without the tray app (`TRAY=0`), change settings as an administrator with `droptrace set`, and never approve a DropTrace prompt you didn't start.
- **RA4:** every edition can be installed from files downloaded beforehand by a normal account: the MSI through your RMM's software deployment, the Windows program with `droptrace.exe install`, the Linux program with `sudo ./droptrace-linux-<cpu> install` (then `desktop-install` for the desktop app), the scripts from their ZIP. Check downloads against the release's signed `SHA256SUMS` ([how](https://github.com/PaulTizzone/droptrace/blob/main/docs/SIGNING.md#signed-checksums)). The one-line installers (`curl … | sudo sh`, `irm … | iex`) download as an administrator, so don't use them on managed machines. The desktop app's updater downloads as the signed-in person and only installs as an administrator.
- **RA5:** the program's service accounts (the Windows virtual account, the Linux system user) have no password and can't sign in. The scripts use the built-in SYSTEM or root, and Docker has no account of its own on the host.
- **RA6:** DropTrace has no drivers and never touches credentials or LSASS, so these protections don't affect it. Not yet tested with them turned on.
- *Your organisation's:* approving, reviewing and expiring privileged access, privileged environments, jump servers, just-in-time administration, logging privileged access, and the shared logging and incident steps.

#### 6. Restrict Microsoft Office macros

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| OM1 | Uses or produces no Office macros (ISM-1671, 1488, 1673) | 1 | N/A | N/A | N/A | N/A | N/A | N/A | N/A | N/A | N/A |

- **OM1:** DropTrace doesn't use Office. Its CSV exports, which people often open in Excel, contain no macros, and any cell starting with `=`, `+`, `-` or `@` is prefixed with `'` so it can't run as a formula.

#### 7. User application hardening

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| UA1 | No Internet Explorer, Java or web adverts (ISM-1654, 1486, 1485) | 1 | N/A | N/A | N/A | N/A | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| UA2 | The web page works in a hardened browser (ISM-1412, 1585) | 2 | N/A | N/A | N/A | N/A | 🟡 | 🟡 | 🟡 | N/A | N/A |
| UA3 | Its PDF reports are safe in hardened PDF software (ISM-1670, 1860) | 2 | N/A | N/A | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| UA4 | Needs neither .NET Framework 3.5 nor PowerShell 2.0 (ISM-1655, 1621) | 3 | 🟢 | N/A | 🟢 | N/A | 🟢 | N/A | N/A | 🟢 | N/A |
| UA5 | Runs under PowerShell Constrained Language Mode (ISM-1622) | 3 | 🟡 | N/A | 🟢 | N/A | 🟢 | N/A | N/A | 🟢 | N/A |
| UA6 | Works with PowerShell and command-line logging, and puts no secrets on a command line (ISM-1623, 1889) | 3 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| UA7 | Its own logs can't be changed by standard users (ISM-1815) | 2 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |

- **UA1:** the dashboard window is Edge WebView2 (Chromium) on Windows and WebKitGTK on Linux, never Internet Explorer. It shows only DropTrace's own page and opens links in your browser. The web page has no adverts, plugins or outside scripts, and sends a content security policy.
- **UA2:** the page itself needs nothing a hardened browser blocks. But its default certificate is self-signed, so the browser warns once, and a hardened browser usually won't let people click past a certificate warning. Workaround: give it a certificate your machines trust (`WEB_CERT`, `WEB_KEY`, from your own certificate authority), or put it behind a reverse proxy that has one.
- **UA3:** the reports contain only text, tables and drawings: no JavaScript, forms or embedded files.
- **UA4:** the programs don't use .NET or PowerShell (the MSI's custom actions run `droptrace.exe` itself). The scripts need Windows PowerShell 5.1, which runs on .NET Framework 4.
- **UA5:** the programs never run PowerShell, at install or after. The scripts don't work in Constrained Language Mode, which unsigned scripts get under application control (see AC1). Workaround: sign them with your own certificate (they then run in Full Language Mode), or use the MSI. `install.ps1`, the optional Windows installer for the program, is unsigned too: deploy the MSI instead.
- **UA6:** secrets (the webhook URL, the web page's password) are read from standard input or a protected file, never from the command line ([how](Hardened-and-Managed-Installs#locked-down-settings)), and child processes are started by full path. The scripts' once-a-second loop calls .NET instead of cmdlets so that module logging isn't flooded with an event a second; script block logging still records the whole script. In Docker the password is typed with `read -s` into a private `.env` file or the environment, never on the `docker` command line ([how](Docker#docker-compose-recommended)).
- **UA7:** only the service and administrators can change the logs, which are the evidence for your ISP; with `LOGS_READABLE_BY=admins` standard users can't read them either. Docker's logs are in `./data` on the host: protect that folder there.
- *Your organisation's:* hardening browsers, Office and PDF software, and central logging of PowerShell and process creation.

#### 8. Regular backups

| | Requirement | ML | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|---|
| BK1 | Its settings and data back up and restore as ordinary files (ISM-1511, 1810, 1515) | 1 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |

- **BK1:** everything is plain text and JSON files in two documented folders (the config and the logs; `./config` and `./data` for Docker), with no database, so a file backup taken at any moment restores cleanly. `secrets.conf` holds the webhook URL and the web password's hash, so protect backups that include it. After restoring onto a fresh install, run the installer again to put the folders' permissions back.
- *Your organisation's:* the rest of this strategy.

### ASD Information Security Manual (ISM)

The Essential Eight rows above give the ISM controls they map to. Beyond those, the ISM's guidelines for software development and for evaluated and third-party software ask about how DropTrace is made and shipped. These are the same for every edition, except where a note says otherwise.

| | Requirement | All editions |
|---|---|---|
| IS1 | Secure by default: nothing listens, least privilege, safe defaults | 🟢 |
| IS2 | A vulnerability disclosure policy and a private way to report | 🟢 |
| IS3 | Releases can be verified as built from this repository's source | 🟢 |
| IS4 | A software bill of materials (SBOM) | 🟢 |
| IS5 | Code reviewed by people, and independent security testing | 🟡 |
| IS6 | Static analysis and vulnerability checks in development | 🟢 |

- **IS1:** the web page is off unless turned on and needs a login when it is (it opens no firewall ports unless `WEB_FIREWALL=on`, and then only its own), the services run with least privilege (except the scripts and Docker: see RA1), secrets stay off command lines, and every locked-down option is in [Hardened and managed installs](Hardened-and-Managed-Installs).
- **IS2:** [SECURITY.md](https://github.com/PaulTizzone/droptrace/blob/main/SECURITY.md) is the policy, and reports go privately through GitHub's private vulnerability reporting, which is turned on.
- **IS3:** every release file, and the Docker image, carries build provenance signed with Sigstore, which proves it was built by this repository's release workflow from the tagged source: `gh attestation verify FILE --repo PaulTizzone/droptrace` ([more](https://github.com/PaulTizzone/droptrace/blob/main/docs/SIGNING.md)). That isn't code signing, which Windows and application control need (AC1).
- **IS4:** each release has an SPDX SBOM (`droptrace-vX.Y.Z.spdx.json`), and the Docker image carries one. It's short: the programs use only Go's standard library (no outside packages; the GTK and WebView2 libraries come from the system).
- **IS5:** no person has reviewed the code, and there's been no paid audit or penetration test ([SECURITY.md](https://github.com/PaulTizzone/droptrace/blob/main/SECURITY.md)). AI reviews have been done, but they don't stand in for a person's. Workaround: review it yourselves before deploying (start with the code that runs elevated, listed in SECURITY.md), or commission a review.
- **IS6:** every change runs the tests on Linux and Windows, `go vet`, staticcheck (blocking), gosec, govulncheck and PSScriptAnalyzer.

### CIS Critical Security Controls

The [CIS Controls](https://www.cisecurity.org/controls) v8 safeguards that touch installed software.

| | Safeguard | Scripts Win | Scripts Linux | CLI Win | CLI Linux | Server Win | Server Linux | Docker | GUI Win | GUI Linux |
|---|---|---|---|---|---|---|---|---|---|---|
| CS1 | 2.1 Software inventory | 🟡 | 🟡 | 🟢 | 🟡 | 🟢 | 🟡 | 🟢 | 🟢 | 🟡 |
| CS2 | 2.5 Allowlist authorised software | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 |
| CS3 | 2.7 Allowlist authorised scripts | 🟡 | 🟡 | N/A | N/A | N/A | N/A | N/A | N/A | N/A |
| CS4 | 4.1 Secure configuration process | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| CS5 | 4.8 Unnecessary services off | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| CS6 | 8.2 Audit logs collected | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| CS7 | 16.4, 16.5 Third-party components inventoried and current | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| CS8 | 16.12 Code-level security checks | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 | 🟢 |
| CS9 | 16.13 Application penetration testing | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 |

- **CS1, CS2, CS3:** as PA1 and AC1.
- **CS4:** [Hardened and managed installs](Hardened-and-Managed-Installs) lists every setting for a locked-down install, and everything DropTrace connects to and leaves on a machine.
- **CS5:** nothing listens unless the web page is turned on, update checks are off, and uninstalling removes the service and shortcuts. With the web page and `WEB_FIREWALL` on, DropTrace opens only the page's ports (Windows Firewall on private and domain networks; firewalld or ufw on Linux), moves them when they change and closes them on uninstall; on Linux it only ever closes ports it opened itself. `WEB_FIREWALL` is off by default, which leaves the firewall entirely to you ([hardening](Hardened-and-Managed-Installs)).
- **CS6:** Windows and systemd record the service starting and stopping, DropTrace reports its own failures (such as logs it couldn't write) to the Application event log or the system journal, and it keeps detailed logs of its own. The web page's sign-ins go there too (MF4).
- **CS7:** no outside Go packages; the GitHub Actions used to build it are pinned and kept current by Dependabot; Go is pinned per release.
- **CS8:** as IS6. **CS9:** as IS5.

### NIST Secure Software Development Framework (SP 800-218)

How DropTrace is developed, which is the same for every edition.

| | Practice | All editions |
|---|---|---|
| SD1 | PO: security requirements, roles, secure tooling and environments | 🟡 |
| SD2 | PS.1 Protect the code from unauthorised changes | 🟡 |
| SD3 | PS.2 A way to verify releases' integrity | 🟢 |
| SD4 | PS.3 Keep and protect each release, with its components (SBOM) | 🟢 |
| SD5 | PW.4 Reuse well-secured software | 🟢 |
| SD6 | PW.5, PW.9 Secure coding and secure defaults | 🟢 |
| SD7 | PW.7 Review and analyse the code | 🟡 |
| SD8 | PW.8 Test the executable code | 🟡 |
| SD9 | RV.1, RV.2 Find, assess and fix vulnerabilities | 🟢 |

- **SD1:** the requirements are written down (the design, [Hardened and managed installs](Hardened-and-Managed-Installs), [Known limitations](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md)) and builds run only in GitHub Actions with least-privilege tokens, but it's one maintainer and an AI, with no separation of duties. Workaround: none needed to use it, but weigh this with IS5.
- **SD2:** only the maintainer can push, the account uses hardware-key 2FA, and repository rules protect the code: the main branch can't be deleted or force-pushed (no one can bypass that), changes to it must pass CI (the maintainer can bypass this, and does for direct pushes), and release tags (`v*`) can't be moved or deleted except deliberately by the maintainer. Releases are immutable: once one is published, nobody, the maintainer included, can change or swap its files or move its tag. Not met: changes aren't reviewed by a second person. Workaround: pin the release or commit you reviewed.
- **SD3, SD4:** releases are kept on GitHub with `SHA256SUMS`, signed build provenance and an SBOM (IS3, IS4). `SHA256SUMS` is signed with DropTrace's release key (`SHA256SUMS.sig`), which the installers and the Windows app's updater check; only the release workflow can use the key, after the maintainer approves the run ([more](https://github.com/PaulTizzone/droptrace/blob/main/docs/SIGNING.md#signed-checksums)). They're immutable (SD2), and GitHub signs a release attestation listing every file's SHA-256: `gh release verify vX.Y.Z --repo PaulTizzone/droptrace` checks a release, and `gh release verify-asset vX.Y.Z FILE --repo PaulTizzone/droptrace` checks a file you downloaded.
- **SD5:** only Go's standard library and the platform's own libraries (WebView2, GTK, WebKitGTK).
- **SD6:** secure defaults are a design rule (IS1). Notable choices: secrets never on command lines, PBKDF2-SHA256 for the web password, links never followed when cleaning up or locking down folders, every system tool by full path.
- **SD7:** static analysis on every change (IS6), and several AI reviews, but no person has reviewed it. Workaround as IS5.
- **SD8:** unit tests run on Linux and Windows for every change, but nothing has been tested on installed systems yet, and testing will cover only five systems: Debian 13, Arch Linux, RHEL 10, Windows 11 Pro and Windows Server 2022 ([Testing status](https://github.com/PaulTizzone/droptrace/blob/main/docs/testing.md)). Workaround: pilot it on your own lab machines, on your own OS builds.
- **SD9:** govulncheck on every change, Dependabot alerts and security updates for the build's actions and image, and a [reporting policy](https://github.com/PaulTizzone/droptrace/blob/main/SECURITY.md) with private reporting (but see PA3).

### OWASP ASVS (the web page)

The server edition's web page (Server and Docker; the CLI with `WEB_PORT` set is the same page), against the topics of the [OWASP Application Security Verification Standard](https://owasp.org/www-project-application-security-verification-standard/). The other editions don't serve a page. The desktop app's window shows the same page locally, with no network and no login, so these don't apply to it.

| | Requirement | Server Win | Server Linux | Docker |
|---|---|---|---|---|
| WA1 | Encrypted with TLS by default | 🟢 | 🟢 | 🟢 |
| WA2 | A certificate browsers trust, and HSTS | 🟡 | 🟡 | 🟡 |
| WA3 | No default or empty credentials | 🟢 | 🟢 | 🟢 |
| WA4 | Passwords stored with a slow, salted hash | 🟢 | 🟢 | 🟢 |
| WA5 | Protection against password guessing | 🟢 | 🟢 | 🟢 |
| WA6 | Multi-factor authentication | 🟡 | 🟡 | 🟡 |
| WA7 | Sessions that time out and can be logged out of | 🟡 | 🟡 | 🟡 |
| WA8 | Authentication events logged | 🟢 | 🟢 | 🟢 |
| WA9 | Least functionality: read-only, limited methods | 🟢 | 🟢 | 🟢 |
| WA10 | Security headers (CSP, framing, sniffing, referrer) | 🟢 | 🟢 | 🟢 |
| WA11 | Limits on expensive requests and slow clients | 🟢 | 🟢 | 🟢 |

- **WA1:** HTTPS is the default (`WEB_TLS="on"`); port 80 only redirects to it. Plain HTTP is available with `--http`: don't use it.
- **WA2:** the default certificate is self-signed and there's no HSTS header ([why](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#the-web-page-sends-no-hsts-header)). Workaround: your own certificate (`WEB_CERT`, `WEB_KEY`), or a reverse proxy with one that adds HSTS.
- **WA3:** the page won't start without a user name and password (unless `WEB_NO_LOGIN="yes"`), and Compose won't start without one.
- **WA4:** PBKDF2-HMAC-SHA256, 600,000 iterations, 16-byte salt; only the hash is stored.
- **WA5:** 5 wrong tries lock an address out for an hour (both adjustable), with an event that can alert.
- **WA6:** as MF2. **WA8:** as MF4.
- **WA7:** HTTP basic authentication has no sessions: the browser sends the password with every request until it's closed, and there's no logout. Workaround: a reverse proxy with its own sign-in and sessions (MF2).
- **WA9:** only `GET` and `HEAD`; the page can't change settings or start anything.
- **WA10:** a content security policy, `X-Frame-Options: DENY`, `nosniff` and `no-referrer` on every response.
- **WA11:** server timeouts, and at most two downloads (PDF, ZIP, CSV) made at once.

### CIS Docker Benchmark (the Docker image)

The image and `docker-compose.yml` against the container sections of the [CIS Docker Benchmark](https://www.cisecurity.org/benchmark/docker). Only the Docker edition.

| | Recommendation | Docker |
|---|---|---|
| DB1 | Run as a user other than root | 🔴 |
| DB2 | Don't share the host's network namespace | 🔴 |
| DB3 | Minimal image, nothing unneeded installed | 🟢 |
| DB4 | No secrets in the image | 🟢 |
| DB5 | A health check | 🟢 |
| DB6 | Signed or trusted images | 🟢 |
| DB7 | Not privileged; capabilities limited; no new privileges | 🟢 |
| DB8 | Read-only root filesystem | 🟢 |
| DB9 | Memory, CPU and process limits | 🟢 |

- **DB1, DB2:** both are needed for the verdicts to be right: host networking so it sees your real router and route, and root inside so it can ping, trace and serve port 443 while "no new privileges" is on ([why](https://github.com/PaulTizzone/droptrace/blob/main/docs/known-limitations.md#docker-needs-host-networking-and-runs-as-root-inside)). No workaround in Docker. Compose drops every other capability, forbids gaining more and makes the filesystem read-only, which limits what root can do. If you need to meet these, run the server edition directly on the host, where it runs as its own unprivileged user.
- **DB3:** built `FROM scratch`: just the program and CA certificates, about 8 MB.
- **DB4:** the password comes from the environment at start (and is hashed in memory) or a mounted file.
- **DB5:** `droptrace healthcheck` every 30 seconds.
- **DB6:** each published image carries signed build provenance and an SBOM: `gh attestation verify oci://ghcr.io/paultizzone/droptrace:<version> --repo PaulTizzone/droptrace`. Pull it by digest once you've checked it.
- **DB7, DB8:** all set in `docker-compose.yml` (keep them if you write your own).
- **DB9:** Compose (and the documented `docker run`) limit it to 256 MB of memory, one CPU and 200 processes.

### Supply chain (SLSA, OpenSSF Scorecard)

How releases are built and published, the same for every edition. [SLSA](https://slsa.dev) build levels and the [OpenSSF Scorecard](https://scorecard.dev) checks that matter most.

| | Requirement | All editions |
|---|---|---|
| SC1 | SLSA Build L1: provenance published with releases | 🟢 |
| SC2 | SLSA Build L2: signed provenance from a hosted build platform | 🟢 |
| SC2b | SLSA Build L3: builds isolated from the workflow that defines them | 🟡 |
| SC3 | Scorecard: Security-Policy, License, CI-Tests, SAST, Vulnerabilities | 🟢 |
| SC4 | Scorecard: Token-Permissions, Dangerous-Workflow, Dependency-Update-Tool | 🟢 |
| SC5 | Scorecard: Pinned-Dependencies | 🟢 |
| SC6 | Scorecard: Signed-Releases, SBOM | 🟢 |
| SC7 | Scorecard: Branch-Protection, Code-Review | 🟡 |
| SC8 | Scorecard: Fuzzing | 🟢 |

- **SC1, SC2:** releases and the Docker image are built from the tag by GitHub Actions on GitHub's own runners, and the provenance is signed (GitHub artifact attestations, Sigstore) and published with them (IS3). **SC2b:** Level 3 also needs the build to run in a reusable workflow the release workflow can't tamper with, which it doesn't yet. Workaround: build the release yourself from the tagged source.
- **SC3, SC4:** see IS6; workflow tokens are read-only except for the one job that publishes, and no workflow runs untrusted pull-request code with secrets.
- **SC5:** GitHub Actions are pinned by commit, Go by version, and the Dockerfile's build image by digest; Dependabot keeps them current.
- **SC6:** the release carries its signed provenance (`droptrace-vX.Y.Z.sigstore.json`) and SBOM (IS3, IS4), and is immutable, with GitHub's signed release attestation (SD3). The programs themselves aren't code-signed (AC1).
- **SC7:** branch protection is in place (SD2), but changes aren't reviewed by a second person (IS5).
- **SC8:** Go fuzz tests cover the config reader and writer, setting values, event rules, the password hash and the Viewer's log reader. Every change runs their seeds; a scheduled run fuzzes each for five minutes a week.

## The DropTrace Viewer

The portable Viewer (`droptrace-viewer-windows-*.exe`, the Linux AppImage), assessed against the rows above that apply to an application someone runs by hand. The same Viewer built into the other editions (`droptrace viewer`) follows those editions' marks.

| | Requirement | Viewer Win | Viewer Linux |
|---|---|---|---|
| VW1 | Can be allowed by application control (AC1, CS2) | 🟡 | 🟡 |
| VW2 | Runs from a folder standard users can't write to (AC2) | 🟡 | 🟡 |
| VW3 | Needs no administrator rights, and adds no sign-in (RA2, MF1) | 🟢 | 🟢 |
| VW4 | Nothing listens on the network, and nothing is sent anywhere (IS1) | 🟢 | 🟢 |
| VW5 | Opens untrusted files safely | 🟢 | 🟢 |
| VW6 | Leaves nothing behind | 🟢 | 🟢 |
| VW7 | Code reviewed by people (IS5) | 🟡 | 🟡 |

- **VW1:** not code-signed (AC1). Allow it by hash; the release's `SHA256SUMS` and signed provenance give the hash to trust.
- **VW2:** a portable program runs from wherever it's saved, usually Downloads, which application control blocks. Workaround: an administrator copies it to a protected folder (e.g. `C:\Program Files\DropTrace Viewer\`, `/opt/droptrace-viewer/`), or use `droptrace viewer` from an installed edition, which already runs from Program Files or `/usr/local/bin`.
- **VW4:** on Windows the dashboard is a window with no network server. On Linux (and Windows without WebView2) it's served to the browser on `127.0.0.1` only, on a random port, behind a one-time key passed as an HttpOnly, SameSite=Strict cookie, answering only its own address (so a web page can't reach it by DNS rebinding), and only GET and HEAD plus one JSON POST that opens a file dialog. It stops a few minutes after the page closes. It makes no outbound connections.
- **VW5:** only DropTrace's own files are taken from a ZIP, `.tar.gz` or folder, by name alone (never the archive's paths), into a fresh private temporary folder; links are never followed; there are limits on file count and on bytes actually written (2 GB a file, 8 GB in all). A Viewer export's files are checked against its manifest's SHA-256. The log reader is fuzz tested.
- **VW6:** the temporary folder (and on Windows the WebView2 cache inside it) is deleted when the Viewer closes, or the next time it starts if it couldn't be. Nothing is written to the registry or settings.
- **VW7:** see IS5.

## Summary

Every control that isn't met, with its workaround. Details are in the notes under each row.

| Control | Editions | Mark | Workaround |
|---|---|---|---|
| AC1, CS2, VW1 Allowed by application control | All | 🟡 | Allow by hash (Docker: by digest), or sign it yourself. Windows scripts: sign them yourself, or use the MSI |
| VW2 Viewer runs from a protected folder | Viewer | 🟡 | Copy it to a protected folder, or use `droptrace viewer` from an installed edition |
| PA1, CS1 Found by scanners | Scripts, Linux programs | 🟡 | Scan the Go binary (Trivy, Grype, govulncheck), or collect `droptrace version` with your RMM |
| PA3 Fixes within patch timeframes | All | 🟡 | Watch releases and advisories; build a fix yourself, turn off what's affected, or remove it |
| MF2, MF3, WA6 MFA on the web page | Server, Docker | 🟡 | Keep it off, or behind a reverse proxy with phishing-resistant MFA |
| RA1 Service least privilege | Scripts, Docker | 🟡 | Scripts: install per user, or use the program. Docker: a dedicated host, or the server edition on the host |
| RA3 Administrator prompt shows what changes | GUI | 🟡 | `TRAY=0` and `droptrace set` as an administrator; approve only prompts you started |
| UA2, WA2 Trusted certificate, HSTS | Server, Docker | 🟡 | Your own certificate, or a reverse proxy |
| UA5, CS3 Constrained Language Mode, script allowlisting | Scripts (Windows) | 🟡 | Sign them yourself, or use the MSI |
| IS5, SD7, CS9, VW7 Human review, independent testing | All | 🟡 | Review it yourselves, or commission a review or penetration test |
| SD1 Separation of duties in development | All | 🟡 | Weigh it with IS5 |
| SD2, SC7 Second reviewer | All | 🟡 | Pin the release or commit you reviewed |
| SD8 Tested on installed systems | All | 🟡 | Pilot on your own lab machines |
| SC2b SLSA Build L3 | All | 🟡 | Build from the tagged source yourself |
| WA7 Sessions and logout | Server, Docker | 🟡 | A reverse proxy with its own sessions |
| DB1 Container runs as non-root | Docker | 🔴 | No workaround in Docker; the server edition on the host runs as its own user |
| DB2 Host network namespace not shared | Docker | 🔴 | No workaround in Docker; the server edition on the host avoids it |


---
_The short version is in the repository: [docs/security-baselines.md](https://github.com/PaulTizzone/droptrace/blob/main/docs/security-baselines.md)._
