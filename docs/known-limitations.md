# Known limitations

Things DropTrace deliberately doesn't do, or doesn't do yet, that a review or a careful reader may flag. Each says what happens, why, whether it's for good or planned to change, and what to do meanwhile. Problems that are simply bugs go in the [issue tracker](https://github.com/PaulTizzone/droptrace/issues) instead.

| | Limitation | Status |
|---|---|---|
| 1 | [The scripts and RMM scripts are on hold for a rewrite](#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite) | Temporary |
| 2 | [The RMM scripts are suspended](#the-rmm-scripts-are-suspended) | Temporary |
| 3 | [The desktop app's update isn't checked for a publisher](#the-desktop-apps-update-isnt-checked-for-a-publisher) | Temporary, until releases are signed |
| 4 | [Releases aren't code-signed](#releases-arent-code-signed) | Temporary |
| 5 | [v0.1.0-alpha can't be installed with the one-line installers](#v010-alpha-cant-be-installed-with-the-one-line-installers) | Fixed from v0.2.0 |
| 6 | [The self-signed certificate lasts 10 years](#the-self-signed-certificate-lasts-10-years) | By design; proper certificates planned after v1.0 |
| 7 | [The web page sends no HSTS header](#the-web-page-sends-no-hsts-header) | By design |
| 8 | [The web page's login is a password only](#the-web-pages-login-is-a-password-only) | By design |
| 9 | [The HTTP redirect uses whatever host name was asked for](#the-http-redirect-uses-whatever-host-name-was-asked-for) | By design |
| 10 | [The administrator prompt doesn't show what's being saved](#the-administrator-prompt-doesnt-show-whats-being-saved) | Windows' design |
| 11 | [Uninstalling leaves each person's window cache](#uninstalling-leaves-each-persons-window-cache) | By design |
| 12 | [The speed test ignores INTERFACE](#the-speed-test-ignores-interface) | By design for v1 |
| 13 | [Docker needs host networking, and runs as root inside](#docker-needs-host-networking-and-runs-as-root-inside) | By design |
| 14 | [The scripts' Linux service runs as root](#the-scripts-linux-service-runs-as-root) | By design |
| 15 | [The Windows scripts need `-ExecutionPolicy Bypass`](#the-windows-scripts-need--executionpolicy-bypass) | Temporary, until the scripts are signed |
| 16 | [Your config files keep the help of the version that wrote them](#your-config-files-keep-the-help-of-the-version-that-wrote-them) | By design |
| 17 | [The Viewer's page shows clock times in this computer's time zone](#the-viewers-page-shows-clock-times-in-this-computers-time-zone) | By design |
| 18 | [The scripts can't share a machine with a program](#the-scripts-cant-share-a-machine-with-a-program) | Temporary, until the scripts' rewrite |
| 19 | [The fault report isn't PDF/UA](#the-fault-report-isnt-pdfua) | Temporary |

## The scripts and RMM scripts are on hold for a rewrite

**What:** the [scripts edition](scripts.md) (standalone bash / PowerShell scripts that monitor without the programs) and the RMM scripts get no new features or fixes, and releases after v0.2.0-alpha don't include them (no scripts ZIP, engines or `DropTrace-RMM.ps1`). The scripts' one-line installers fetch them from [v0.2.0-alpha](https://github.com/PaulTizzone/droptrace/releases/tag/v0.2.0-alpha). This doesn't include the programs' install scripts (`install.sh`, `install.ps1`), which are kept up to date.
**Why:** both will be completely rewritten once the programs (CLI, server and desktop app) are finished, to match them.
**Meanwhile:** use the [programs](editions.md) for anything new. Machines already running the scripts keep logging. Their logs (format 2) stay in a program's log views and exports, but from v0.4.0-beta its reports, charts and Viewer read only format 3; the v0.3.0-alpha Viewer opens them.

## The RMM scripts are suspended

**What:** `DropTrace-RMM.ps1` and everything in `scripts/rmm/` shouldn't be used until further notice.
**Why:** two reviews (December 2026) found problems in them, and they're now [on hold for a complete rewrite](#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite): setting names passed to `msiexec` unchecked (so whoever may run the script could add MSI properties), an unverified `-MsiSource`, an MSI log with a fixed name in `C:\Windows\Temp`, `HealthCheck` stopping under Windows PowerShell 5.1 when the program prints a warning, a failed WebView2 download stopping the whole install, and generic variable names (`Action`, `Purge`) that a machine-wide variable of the same name could fill. Their requirements are being rewritten before they're fixed.
**Meanwhile:** deploy the MSI with your RMM's own software deployment (`msiexec /i DropTrace-...-x64.msi /qn TRAY=0 DNS_SERVERS=system LOGS_READABLE_BY=admins`), and check on it with `droptrace status` run as an administrator.

## The desktop app's update isn't checked for a publisher

**What:** the Windows tray app's **Install update**, and its administrator step (`droptrace install-update`), install only an MSI listed in a release's `SHA256SUMS` signed with DropTrace's release key, and Windows Installer refuses an older version. They can't yet also check the MSI's Authenticode publisher, because nothing is code-signed. So any DropTrace release (the current one, or one newer than what's installed) can be installed this way once an administrator approves the prompt.
**Why:** the publisher check is written and switches on once releases are signed (`releasePublisher`, [SIGNING.md](SIGNING.md)).
**Meanwhile:** leave `UPDATE_CHECK` off on managed machines and deploy updates yourself, and never approve a DropTrace administrator prompt you didn't start.

## Releases aren't code-signed

**What:** the programs, the MSI and the PowerShell scripts carry no Authenticode signature, so application control can only allow them by hash and SmartScreen warns about downloads. Every release file does carry signed build provenance (`gh attestation verify FILE --repo PaulTizzone/droptrace`), which proves where it was built, but Windows and application control don't read it.
**Why:** signing costs money or needs a sponsor; the plan is in [SIGNING.md](SIGNING.md).
**Meanwhile:** allow releases by hash, or sign builds you've reviewed with your own certificate. See [Hardened and managed installs](hardening.md#application-control).

## v0.1.0-alpha can't be installed with the one-line installers

**What:** `install.sh`, `install.ps1` and the RMM script download GitHub's "latest release", and v0.1.0-alpha is marked as a pre-release, which GitHub never counts as latest.
**Why:** a slip when the alpha was published. From v0.2.0, releases aren't marked as pre-releases (a pre-release says so in its name instead, such as `v0.2.0-alpha.1`).
**Meanwhile:** download v0.1.0-alpha's files from its release page, or [build from source](building.md).

## The self-signed certificate lasts 10 years

**What:** with `WEB_TLS` on and no certificate of your own, the web page makes a self-signed one valid for 10 years, and never renews it by itself (`droptrace cert renew` does). Public certificates last a year or less.
**Why:** a self-signed certificate is trusted by hand, once, on your own network; making it expire would break the page and bring back the browser's warning each time. The short lifetimes are rules for public certificate authorities.
**Meanwhile:** use your own certificate (`WEB_CERT`, `WEB_KEY`), or put the page behind a reverse proxy that has one. Proper certificates (for example from a certificate authority, automatically) are planned after v1.0.

## The web page sends no HSTS header

**What:** the HTTPS page doesn't send `Strict-Transport-Security`.
**Why:** browsers ignore it from a certificate they don't trust, which a self-signed one is. With your own certificate, a reverse proxy in front can add it.

## The web page's login is a password only

**What:** the page uses one user name and password (HTTP basic authentication): no second factor, no sessions or logout.
**Why:** the page is read-only, off unless you turn it on, and meant for your own network. Only a salted hash of the password is stored (`WEB_PASSWORD_HASH`), and wrong tries lock an address out.
**Meanwhile:** where a second factor is needed (Essential Eight asks for it on anything reachable from the internet), keep `WEB_BIND` on `127.0.0.1` and put the page behind a proxy that does multi-factor sign-in (Microsoft Entra application proxy, Cloudflare Access, Authentik), with `WEB_TRUSTED_PROXY` set.

## The HTTP redirect uses whatever host name was asked for

**What:** with HTTPS on, the plain HTTP port sends browsers to `https://` at the same host name and path they asked for.
**Why:** the page has no fixed name of its own (it's reached by IP, `hostname.local` and so on). Go's web server already refuses malformed host names, so all someone can do is send their own request back to a name they chose. The redirect is temporary (307), so browsers don't remember it.

## The administrator prompt doesn't show what's being saved

**What:** saving settings in the Windows desktop app opens a UAC prompt for `droptrace-gui.exe apply-config @<file>`; the prompt can't show which settings will change. The file sits in `C:\ProgramData\DropTrace\pending\`, where only the person who made it can change it, until the elevated helper reads it.
**Why:** UAC shows the program, not its arguments; no program can change that. The helper only saves DropTrace's own settings, through the same checks as `droptrace set`.
**Meanwhile:** on managed machines install with `TRAY=0` and change settings as an administrator (`droptrace set`), and don't approve DropTrace prompts in someone else's session.

## Uninstalling leaves each person's window cache

**What:** `PURGE=1` (and `droptrace uninstall --purge`) delete the config and logs, but not the dashboard window's cache in each person's `%LOCALAPPDATA%\droptrace`.
**Why:** deleting inside folders other people control, as SYSTEM, could be redirected with a link to delete something else. Each person can delete their own.
**Meanwhile:** delete `%LOCALAPPDATA%\droptrace` as that person, or with your RMM in each user's context.

## The speed test ignores INTERFACE

**What:** the speed test always uses the default route, even when `INTERFACE` is set for the pings and checks.
**Why:** agreed for v1: a speed test is an occasional extra, run by hand, and the default route is normally the interface being monitored.

## The Viewer's page shows clock times in this computer's time zone

**What:** in the [Viewer](viewer.md), the dashboard's clock times (charts, event times) are in the time zone of the computer you're viewing on. Days, periods (the Custom range's times too, with the zone named beside them, and the period shown above the tiles), the PDF and the other exports use the time zone the logs were written in.
**Why:** the page's times come from the browser, which only knows its own time zone; the same is true of the web page viewed from another time zone.
**Meanwhile:** when the two time zones differ, go by the PDF or the logs, whose times carry their UTC offset.

## Docker needs host networking, and runs as root inside

**What:** `docker-compose.yml` uses `network_mode: host`, and the container runs as its own root user. Scanners and the CIS Docker Benchmark flag an image without a `USER`.
**Why:** in Docker's own network the container would find Docker's gateway instead of your router, and every traceroute would gain a hop, so the verdicts would be wrong. As root it can ping, trace and serve port 443 with just the two capabilities it needs. Running it as another user would mean either giving the program those capabilities itself, which Linux ignores while "no new privileges" is on (Compose sets it), or using unprivileged ping sockets, which can't trace routes, so the verdicts would be lost. Root, locked down, keeps the stronger setting: Compose drops every other capability, forbids gaining more and makes the filesystem read-only apart from `/data`, so root in the container can do very little.
**Meanwhile:** run it on a host or VM set aside for monitoring, and keep those Compose settings if you write your own.

## The scripts' Linux service runs as root

**What:** the scripts edition's systemd service runs the bash logger as root.
**Why:** it uses the system's `ping` and `traceroute` and sets its folders' owners. It's fenced in instead: everything but its log folder is read-only to it, it can't gain more privileges, and it gets no devices or kernel settings. For locked-down machines use the program, whose service runs as its own unprivileged user.

## The Windows scripts need `-ExecutionPolicy Bypass`

**What:** the scripts edition's scheduled task and `droptrace.cmd` run PowerShell with `-ExecutionPolicy Bypass`, and the scripts won't run under Constrained Language Mode.
**Why:** they aren't signed yet. Once they are, `Bypass` goes. Until then use the MSI on machines with application control.

## Your config files keep the help of the version that wrote them

**What:** updating never rewrites your config files, so the help comments above each setting stay as the version that wrote them had them.
**Why:** the files are yours: your own comments and layout are kept. `droptrace default-config` (with `events`, `report` or `secrets`) prints the current help.

## The scripts can't share a machine with a program

**What:** the scripts' installers don't check for a program edition already installed. On Linux they install the scripts engine as `/usr/local/bin/droptrace`, replacing the program (CLI, server or desktop app) without a warning. On Windows both put a `droptrace` command on the PATH and keep their files in `C:\ProgramData\DropTrace`; they haven't been tested together.
**Why:** the scripts are [on hold for a rewrite](#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite), which will fix it.
**Meanwhile:** install one edition per machine. To move from the scripts to a program, install the program over them: it carries on their history. Not the other way round.

## The fault report isn't PDF/UA

**What:** the fault report is a tagged PDF (screen readers read it in order: its headings, tables with their headers, links, and a description of each chart in words), but it doesn't claim PDF/UA, the accessibility standard, so a PDF/UA checker (veraPDF, PAC) fails it: its fonts aren't embedded, and it doesn't say it's PDF/UA.
**Why:** it uses the fonts every PDF reader has built in (Helvetica and Courier), which keeps the program and each PDF small: embedding means carrying a font in the program and writing the part of it used into each PDF.
**Meanwhile:** screen readers use the tags whether the fonts are embedded or not (the text uses a standard encoding, so it maps to Unicode). The text summary and the CSV tables in the evidence pack carry the same numbers as plain text.
