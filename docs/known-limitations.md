# Known limitations

Things DropTrace deliberately doesn't do, or doesn't do yet, that a review or a careful reader may flag. Each says what happens, why, whether it's for good or planned to change, and what to do meanwhile. Problems that are simply bugs go in the [issue tracker](https://github.com/PaulTizzone/droptrace/issues) instead.

| | Limitation | Status |
|---|---|---|
| 1 | [The scripts and RMM scripts aren't available yet](#the-scripts-and-rmm-scripts-arent-available-yet) | Temporary |
| 2 | [The desktop app's update isn't checked for a publisher](#the-desktop-apps-update-isnt-checked-for-a-publisher) | Temporary, until releases are signed |
| 3 | [Automatic updates: what they rely on, and a line that's always faulty](#automatic-updates-what-they-rely-on-and-a-line-thats-always-faulty) | By design; the publisher check waits for signing |
| 4 | [Releases aren't code-signed](#releases-arent-code-signed) | Temporary |
| 5 | [The self-signed certificate lasts 10 years](#the-self-signed-certificate-lasts-10-years) | By design; proper certificates planned before v1.0 |
| 6 | [The web page sends no HSTS header](#the-web-page-sends-no-hsts-header) | By design |
| 7 | [The web page's second step isn't phishing-resistant](#the-web-pages-second-step-isnt-phishing-resistant) | By design |
| 8 | [The HTTP redirect uses whatever host name was asked for](#the-http-redirect-uses-whatever-host-name-was-asked-for) | By design |
| 9 | [The administrator prompt doesn't show what's being saved](#the-administrator-prompt-doesnt-show-whats-being-saved) | Windows' design |
| 10 | [Uninstalling leaves what's in each person's own folders](#uninstalling-leaves-whats-in-each-persons-own-folders) | By design |
| 11 | [The speed test ignores INTERFACE](#the-speed-test-ignores-interface) | By design for v1 |
| 12 | [Docker needs host networking, and runs as root inside by default](#docker-needs-host-networking-and-runs-as-root-inside-by-default) | By design |
| 13 | [Your config files keep the help of the version that wrote them](#your-config-files-keep-the-help-of-the-version-that-wrote-them) | By design |
| 14 | [The fault report isn't PDF/UA](#the-fault-report-isnt-pdfua) | Temporary |

## The scripts and RMM scripts aren't available yet

**What:** the scripts will be a lighter version of the app, for network stability monitoring only, written from scratch near v1.0; the RMM scripts will be designed last, to work with them. The old ones were removed from the repository.
**Meanwhile:** use the [programs](editions.md). To deploy through an RMM tool, use its own software deployment for the MSI (`msiexec /i DropTrace-...-x64.msi /qn TRAY=0 DNS_SERVERS=system LOGS_READABLE_BY=admins`), and check on it with `droptrace status` run as an administrator.

## The desktop app's update isn't checked for a publisher

**What:** the Windows tray app's **Install update**, and its administrator step (`droptrace install-update`), install only an MSI listed in a release's `SHA256SUMS` signed with DropTrace's release key, and Windows Installer refuses an older version. They can't yet also check the MSI's Authenticode publisher, because nothing is code-signed. So any DropTrace release (the current one, or one newer than what's installed) can be installed this way once an administrator approves the prompt.
**Why:** the publisher check is written and switches on once releases are signed (`releasePublisher`, [SIGNING.md](SIGNING.md)).
**Meanwhile:** leave `UPDATE_CHECK` off on managed machines and deploy updates yourself, and never approve a DropTrace administrator prompt you didn't start.

## Automatic updates: what they rely on, and a line that's always faulty

**What:** with [`UPDATE_AUTO`](automatic-updates.md) on (it's off by default), releases are installed as root or SYSTEM with nobody watching, trusted by DropTrace's release key alone until releases are code-signed. An update also waits, for as long as it takes, for an open incident to end, so a connection that always has one may never be updated.
**Why:** an update restarts the monitor, and the evidence of a fault matters more than the update. The service itself can't install anything: it can hold an update back, never choose one.
**Meanwhile:** the system log and `droptrace status` say when an update is waiting: run `sudo droptrace update` yourself. On managed machines leave `UPDATE_AUTO` off and deploy updates.

## Releases aren't code-signed

**What:** the programs and the MSI carry no Authenticode signature, so application control can only allow them by hash and SmartScreen warns about downloads. Every release file does carry signed build provenance ([how to check it](SIGNING.md#build-provenance)), which proves where it was built, but Windows and application control don't read it.
**Why:** signing costs money or needs a sponsor; the plan is in [SIGNING.md](SIGNING.md).
**Meanwhile:** allow releases by hash, or sign builds you've reviewed with your own certificate. See [Hardened and managed installs](hardening.md#application-control).

## The self-signed certificate lasts 10 years

**What:** with `WEB_TLS` on and no certificate of your own, the web page makes a self-signed one valid for 10 years, and never renews it by itself (`droptrace cert renew` does). Public certificates last a year or less.
**Why:** a self-signed certificate is trusted by hand, once, on your own network; making it expire would break the page and bring back the browser's warning each time. The short lifetimes are rules for public certificate authorities.
**Meanwhile:** use your own certificate (`WEB_CERT`, `WEB_KEY`), or put the page behind a reverse proxy that has one. Proper certificates (for example from a certificate authority, automatically) are planned before v1.0.

## The web page sends no HSTS header

**What:** the HTTPS page doesn't send `Strict-Transport-Security`.
**Why:** browsers ignore it from a certificate they don't trust, which a self-signed one is. With your own certificate, a reverse proxy in front can add it.

## The web page's second step isn't phishing-resistant

**What:** the page's optional [two-step sign-in](server.md#security) takes a code from an authenticator app (or a recovery code), which a fake page could ask for and pass on. There are no passkeys or security keys, and `/metrics` takes the password only.
**Why:** passkeys and security keys need the page reached by a name, not an IP address, and a certificate the browser trusts, which the self-signed one isn't; the page is off unless you turn it on, and meant for your own network. What it can change is fenced in (`WEB_SETTINGS`; [server](server.md#settings-from-the-web-page)), and `WEB_SETTINGS=off` makes it read-only. Only hashes of the password and recovery codes are stored, and wrong tries lock an address out.
**Meanwhile:** turn on two-step sign-in. Where phishing-resistant multi-factor sign-in is needed (Essential Eight asks for it on anything reachable from the internet), keep `WEB_BIND` on `127.0.0.1` and put the page behind a proxy that does it (Microsoft Entra application proxy, Cloudflare Access, Authentik), with `WEB_TRUSTED_PROXY` set.

## The HTTP redirect uses whatever host name was asked for

**What:** with HTTPS on, the plain HTTP port sends browsers to `https://` at the same host name and path they asked for.
**Why:** the page has no fixed name of its own (it's reached by IP, `hostname.local` and so on). Go's web server already refuses malformed host names, so all someone can do is send their own request back to a name they chose. The redirect is temporary (307), so browsers don't remember it.

## The administrator prompt doesn't show what's being saved

**What:** saving settings in the Windows desktop app opens a UAC prompt for `droptrace-gui.exe apply-config @<file>`; the prompt can't show which settings will change. The file sits in `C:\ProgramData\DropTrace\pending\`, where only the person who made it can change it, until the elevated helper reads it.
**Why:** UAC shows the program, not its arguments; no program can change that. The helper only saves DropTrace's own settings, through the same checks as `droptrace set`.
**Meanwhile:** on managed machines install with `TRAY=0` and change settings as an administrator (`droptrace set`), and don't approve DropTrace prompts in someone else's session.

## Uninstalling leaves what's in each person's own folders

**What:** a purge deletes the config and logs, but not the dashboard window's cache in each person's `%LOCALAPPDATA%\droptrace`, or other people's Welcome Wizard marker (`%APPDATA%\DropTrace\.welcomed`, `~/.config/droptrace/.welcomed` on Linux), so after a reinstall the wizard doesn't show for them. A purge deletes the marker of the person who runs it: `droptrace uninstall --purge` (on Linux, the one behind `sudo` or `pkexec`), or `msiexec /x ... PURGE=1` started from their own session. Run silently as SYSTEM (an RMM), the MSI deletes nobody's.
**Why:** deleting inside folders other people control, as SYSTEM or root, could be redirected with a link to delete something else. Each person can delete their own.
**Meanwhile:** delete `%LOCALAPPDATA%\droptrace` and the marker as that person, or with your RMM in each user's context.

## The speed test ignores INTERFACE

**What:** the speed test always uses the default route, even when `INTERFACE` is set for the pings and checks.
**Why:** agreed for v1: a speed test is an extra, off unless someone runs one or turns on the schedule, and the default route is normally the interface being monitored.

## Docker needs host networking, and runs as root inside by default

**What:** `docker-compose.yml` uses `network_mode: host`, and by default the container runs as its own root user. Scanners and the CIS Docker Benchmark flag an image without a `USER`.
**Why:** in Docker's own network the container would find Docker's gateway instead of your router, and every traceroute would gain a hop, so the verdicts would be wrong. As root it pings, traces and serves port 443 with just two capabilities, and works on any host. Docker gives a container run as another user no capabilities at all, so it pings through the kernel's ping sockets, which the host has to allow, and can't use ports below 1024. Root stays the default; Compose drops every other capability, forbids gaining more and makes the filesystem read-only apart from `/data`, so root in the container can do very little.
**Meanwhile:** run it as a user of your own ([how](docker.md#running-as-another-user)), on a host or VM set aside for monitoring, and keep those Compose settings if you write your own.

## Your config files keep the help of the version that wrote them

**What:** updating never rewrites your config files, so the help comments above each setting stay as the version that wrote them had them.
**Why:** the files are yours: your own comments and layout are kept. `droptrace default-config` (with `events`, `report` or `secrets`) prints the current help.

## The fault report isn't PDF/UA

**What:** the fault report is a tagged PDF (screen readers read it in order: its headings, tables with their headers, links, and a description of each chart in words), but it doesn't claim PDF/UA, the accessibility standard, so a PDF/UA checker (veraPDF, PAC) fails it: its fonts aren't embedded, and it doesn't say it's PDF/UA.
**Why:** it uses the fonts every PDF reader has built in (Helvetica and Courier), which keeps the program and each PDF small: embedding means carrying a font in the program and writing the part of it used into each PDF.
**Meanwhile:** screen readers use the tags whether the fonts are embedded or not (the text uses a standard encoding, so it maps to Unicode). The text summary and the CSV tables in the evidence pack carry the same numbers as plain text.
