# Changelog

What changed in each release, newest first. Each release's notes on GitHub are its section here; numbers like #55 are GitHub issues. Before v1.0, file formats can change between versions without being converted ([What an update changes](docs/updating.md#what-an-update-changes)): a **Formats** line says when they do.

The test releases before v0.4.0-beta were withdrawn: they're listed here as history, and can't be downloaded.

## Unreleased

### Added

- **An alert when a newer release fixes a security issue.** With `UPDATE_CHECK` on, a new event rule, `EVENT_SECURITY_UPDATE` (critical), sends a desktop notification and goes to your alert channels, and the dashboard's banner turns red and says what the release fixes. It's raised once for each such release, only when the fix is for your platform and newer than your version, and is never an incident or part of the fault report. What a release fixes comes from its new `release.json`, checked against the signed `SHA256SUMS`; if it can't be checked, DropTrace says so ([Update checks](docs/updating.md#update-checks), #147).
- Setting up a new install asks whether to check for updates: in the Welcome wizard, `install.sh` and `install.ps1`. A silent install still leaves `UPDATE_CHECK` off (#147).

- **Automatic updates**, off until you turn them on: DropTrace can install security updates, or every release, by itself (`UPDATE_AUTO`, or Settings → Updates). You choose when (`UPDATE_WHEN`), whether security updates wait (`UPDATE_SECURITY_NOW`) and how long a release must have been out (`UPDATE_DELAY`, 3 days). An update never interrupts an incident, a speed test or a baseline measurement, a release that changes a file format it can't upgrade from is held back, and DropTrace checks that the monitor is recording again afterwards. It works for installs made with `install.sh` on systemd and with the Windows MSI, from this version on, and can only be changed on the computer itself ([Automatic updates](docs/automatic-updates.md), #148).
- Three event rules for it: `EVENT_UPDATE_INSTALLED` (info), `EVENT_UPDATE_FAILED` (high) and `EVENT_UPDATE_HELD` (medium). `droptrace status` and the system log say what it's doing (#148).
- [A guide](docs/automatic-updates.md) to updating every other kind of install on a timer: Docker from its host, Linux without systemd, Windows without the MSI, and an RMM. It replaces the link to Watchtower, which is no longer maintained (#148).

### Changed

- With `UPDATE_CHECK` on, the service checks for updates whether or not its web page is on, and a check also reads the newer release's `release.json` from `github.com`, which redirects to `release-assets.githubusercontent.com`: allow both if you limit what DropTrace may reach ([Network lockdown](docs/network-lockdown.md), #147).
- An install now records what installed it (`installed-by` beside the config), so DropTrace knows what should update it. An update adds it to an older install (#148).
- On Linux, `install` and `install.sh` wait until the monitor is recording before they say "Installed and running". If it isn't after 20 seconds, they say so and where to look (#189).

### Fixed

- On OpenRC (Alpine, Gentoo, Artix), the service started but never recorded: its output log couldn't be made. Installing this version over an older one repairs it ([Troubleshooting](docs/troubleshooting.md#openrc-alpine-the-service-runs-but-nothing-is-recorded), #189).
- The system log's `SETTINGS CHANGED` no longer says "new in this version" of a setting that was only set for the first time, like a first alert channel's, or "no longer a setting" of one that was removed: it says `set to …` or `removed (was …)` (#190).
- Linux desktop app: when no password prompt could be shown, it says so and gives the command to run in a terminal instead. It used to say the prompt was cancelled ([Troubleshooting](docs/troubleshooting.md#linux-desktop-app-no-password-prompt-could-be-shown), #195).

## v0.12.0-beta - 2027-01-01

### Added

- **DropTrace says when measuring the baseline again looks worthwhile.** When a target's typical latency has been at least 50% and 10 ms above its baseline, or as far below it, for 7 days in a row, or a target has no baseline of its own, the Overview shows what was measured, with **Re-measure** and **Keep this baseline**. `droptrace status` and `check` say the same, and a new event rule, `EVENT_REMEASURE_SUGGESTED` (info), is raised once per change. Nothing is measured again by itself ([Baseline](docs/configuration.md#baseline), #152).

### Changed

- **Every baseline is kept, with its date.** The PDF's section 3 compares what was seen with each baseline in force in the period, and Details, the text summary and the AI export say when it changed. `droptrace check` lists the earlier ones. Reports also say that a latency or jitter limit typed as a number is used for the whole period ([Baseline](docs/configuration.md#baseline), #151).
- **Desktop notifications start at High**, not Medium, on a new install or profile (`NOTIFY_SEVERITY`), as alert channels already do. Medium events, such as repeated latency spikes, are still logged, open incidents and are in reports. An `events.conf` you already have keeps its setting ([Alerts](docs/dashboard.md#alerts), #182).
- The TrueNAS SCALE guide turns on DropTrace's own update banner (`DT_UPDATE_CHECK`, optional), as TrueNAS doesn't always show that a custom app has an update ([TrueNAS SCALE](docs/truenas.md), #174).

### Fixed

- **Measuring the baseline again no longer changes older days.** Reports judged every day by the newest baseline, so latency and jitter incidents from before it could appear, disappear or change severity. Each day is now judged by the baseline in force at the time. Baselines replaced before this version weren't kept, so the oldest one left covers those days (#151).
- Re-measure's window no longer shows the word "null" above its buttons (#151).

## v0.11.1-beta - 2027-01-01

### Added

- **Docker: speed tests and Settings on the web page**, off until you set `DT_WEB_SETTINGS: "on"`. Signed in, you can run a speed test, Re-measure, and try out any setting with its Test button. A container can't save its own settings, so **Show the lines to copy** lists just the variables to add, replace or remove: for `docker-compose.yml`, for a form such as TrueNAS's or Portainer's, or for `docker run`. Secrets are never shown ([Docker](docs/docker.md#speed-tests-and-settings-on-the-web-page), #176).
- **A guide to installing on TrueNAS SCALE** as a custom app, with the wizard or by pasting YAML: the dataset to make, a port that doesn't clash with TrueNAS's own, and limits on the logs (90 days and 1024 MiB, both easy to change) ([TrueNAS SCALE](docs/truenas.md), #174).
- **What each number means:** the blocks at the top of Overview and Details have an (i): hover, tap or use Tab for what's counted, how, what's left out and what it's useful for, with the limits in use. In the apps, the web page and the Viewer (#168).
- **Four more blocks on Details:** incidents, highest latency, target outages and route changes. The blocks are in rows by subject, and **No data** is now called **Not monitored** (#168).

## v0.11.0-beta - 2026-12-31

**Security update:** no

**Formats:** the raw log's `SPEEDTEST` line can say when a test was scheduled, and there's one for a scheduled test that gave no result ([log format](docs/log-format.md)).

### Added

- **Scheduled speed tests** (off by default): a speed test by itself at up to 8 times of day, Quick or Full, on Cloudflare or your LibreSpeed server, with the most data it can use a month shown in Settings. A test due during a dropout, or while the computer is using the network, waits and is then skipped, and the logs say why. The report marks scheduled tests, says how many didn't run, and gives the slowest, middle and fastest speeds in the busy hours and at other times. `SPEEDTEST_SCHEDULE`, `SPEEDTEST_TIMES` and `SPEEDTEST_SCHEDULE_TEST` ([Scheduled tests](docs/dashboard.md#scheduled-tests), #162).
- **The Viewer in your browser**, at https://paultizzone.github.io/DropTrace/viewer/: open a Viewer export, an evidence ZIP or a ZIP of logs with nothing to install, and make every export from it. The file stays in the page's memory and is never uploaded. Up to 31 days of logs and a 100 MB file; it's much slower than the installed Viewer, and shows how far it's got ([Viewer](docs/viewer.md#in-your-browser), #164).
- The website's front page links to the Viewer and the Configurator, instead of sending you to the Configurator. The Configurator's address is the same (#164).
- Your plan's speeds (`PLAN_DOWN` and `PLAN_UP`, optional) are printed in the report, beside the speed tests (#162).
- **Before and since**: tick it on a Diagnostics entry (work on the line, say) and the tab, the fault report, the text summary and the AI export show what was measured for the same length of time either side of it, from a day up to a week: how much was recorded, dropouts, time down, packet loss and latency. Figures only, never whether anything was fixed. In a terminal: `droptrace diagnostics edit N --compare yes` ([Diagnostics](docs/dashboard.md#diagnostics), #138).
- **`droptrace configurator`** opens the Configurator from the program itself: offline, and for the version installed, so older versions no longer need the website's. It can start from one of this computer's profiles (never its secrets), and changes nothing on the computer. `--out FOLDER` saves the page to host yourself ([Configurator](docs/configurator.md#from-the-program), #155).
- The Configurator asks which profile the files are for: its steps and copied shell commands use that profile's folder (#155).

### Changed

- Settings → Event rules: the Dropout rule's **Always on** label is now a greyed-out **On** the size of the other rules' switches, so every rule's name lines up. The reason it can't be turned off is still shown under it (#150).

### Security

- Release files and the Docker image are now built, and their build provenance signed, in workflows used for nothing else, with the signing in a job the build steps can't reach (SLSA Build L3). Each release checks every file's provenance before it's published, and you can check a download the same way ([Build provenance](docs/SIGNING.md#build-provenance), #163).

### Fixed

- Finished speed tests, link drops, link speed changes and address changes no longer show as still going (a **NOW** badge in Recent events, "still going" in the report's What was measured) (#171).
- The Viewer's Speed test card shows the latest test in an evidence ZIP or a ZIP of logs, instead of saying there are none (#171).
- Reports made in the Viewer no longer give the Viewer's own network link and version as the monitored computer's: the link says "not known" when the export doesn't have it, and the version is the one that recorded the logs (#169).
- In the Viewer, a dropout or problem that was still going when the logs end is timed up to then, not up to when you open the file (#169).
- Two Viewers open in the browser at once no longer shut each other out (#155).
- Settings: the notes about the config file, and problems with settings the page doesn't show, are lists with one item to a line, instead of one block of text (#149).

## v0.10.0-beta - 2026-12-29

### Added

- **Upgrade old Diagnostics entries**: entries from v0.9.0-beta and earlier stay as they are, in the reports too, until you upgrade them. The Diagnostics tab counts them and goes through them one at a time, the old entry beside the new one filled in from it, to check, change, save or skip. In a terminal: `droptrace diagnostics upgrade N` ([Diagnostics](docs/dashboard.md#diagnostics), #131).

### Changed

- **Diagnostics' steps tried are now rows**: a device, what you did to it or what happened to it, and an optional note, with only the events that go with the device offered and your own words for either. It takes in "What was affected" (every device: lost connection, say), and "What the lights showed" is now **Indicator status**. `droptrace diagnostics` has `--by`, `--device`, `--event`, `--event-note` and `--indicators` in place of `--step`, `--steps-other`, `--affected` and `--lights` (#131).
- **Diagnostics can say a technician did the work**: an entry has **Who did it**, and the reports head a technician's as "Work done by a technician". Equipment, cables and connectors can be **Tested: passed** or **Tested: fault found**, there's a **Connector** device, and the line test no longer says it was the ISP that ran it: say who in its notes (#131).
- **A dropout is now 3 lost in a row by default**, not 2: `EVENT_DROPOUT="high | all targets | 3 lost in a row"`. It also decides when a single target or the router counts as down. An installed `events.conf` keeps the count it has: to change it, Settings → Event rules → Dropout → Edit, or `sudo droptrace set "EVENT_DROPOUT=high | all targets | 3 lost in a row"`. Days already logged keep the count they were logged with, and the reports say which count applied, and from when if it changed in the period (#127).
- Settings → Event rules: the Dropout rule shows **Always on** with the reason, instead of a greyed-out switch that looked like a fault. Its severity, count, alerts and cooldown can still be edited (#128).
- **Details' By day is now by hour, day, week or month**, whichever suits the period: hours up to 3 days, days up to 31, weeks up to six months, then months. Its chart has a dashed line with the date where each new day, week, month or year starts, and hours, days or weeks with no data are grey. The fault report's table, the text summary and the AI export's `report.json` (`bars` and `unit`, instead of `days`) use the same ones (#129).
- The fault report has **Every incident** (now section 5) before **What was measured** (now 6). Links to `#incidents` and `#what-was-measured` still work (#133).
- **The fault report's charts suit the period.** A new chart shows the time down in each hour, day, week or month, with how many incidents of medium severity or worse started in it; up to 3 days it replaces Time of day, which stays for longer periods. Every chart along time has a grey dashed line with the date at each midnight, Monday, new month or new year, and labels to match, with none running into each other (#130).
- **Details' long lists start short**: Incidents, Event log and What was measured show their newest 5, and Traceroutes none, until **Show all**, which now shows every one instead of stopping at the newest few hundred. What was measured comes after the Event log, and events of the same kind in a row are one group, which opens to show each (#132).

### Fixed

- **Time down comes only from logged dropouts**, in every chart and figure. A round every target missed, but too few in a row to be a dropout, was drawn as time down in the charts, Insights, the busy hours and the fault report's time of day; it's now counted as packet loss, by the loss rules too, so the minutes add up to the dropouts. Reports on days already logged are corrected too, as they're worked out from the raw log. "Packet loss while connected" is now "Packet loss outside dropouts" (#127).
- Settings' **Remove …** button and `droptrace set --clear-removed` also take out v0.7.0-beta's old "Steps already taken" settings (`STEP_RESTARTED` and the rest), which stayed as "unknown setting" notes. Any that hold your own dates or notes are shown first, and it asks before removing them. The help DropTrace wrote above removed settings goes too; your own comments stay (#134).
- Settings no longer scrolls sideways on a phone when a file's path is long (#134).
- Insights' map and worst times, and the fault report's Time of day and worst hours, put time down in the wrong hours over periods longer than about a month (and most hours looked unmonitored in the map): they now come from each dropout's own times (#130).
- The fault report no longer leaves a heading at the foot of a page with its chart or table on the next (#130, #133).
- **Docker: a report no longer runs the container out of memory**, which stopped the recording until it started again, or ended a `docker exec` export with nothing made. Every edition now uses less memory for a long report, and the web page no longer holds on to up to 20 it had already shown. On a connection with hundreds of dropouts a day, that took two weeks of logs; a month now fits in Compose's 256 MB. For longer reports than that, raise `mem_limit` (three months fits in 1 GB: [fix](docs/troubleshooting.md#docker-the-container-restarts-or-an-export-stops-on-a-long-report), #141).
- Linux desktop app and Viewer: the window no longer opens taller than a small screen, which hid the last buttons of a page behind the taskbar (#142).
- Details no longer scrolls sideways on a phone when the period has time with no data, and What was measured fits a phone's width (#132).
- Reports list the targets in the order they're in Settings. Ones pinged equally often came in a different order each time the report was made (#145).

**Formats:** `diagnostics.json` is now format 2, with each entry's layout. Format 1 is read as before and every entry is kept, but v0.9.0-beta and earlier can't read format 2. The raw log's `DIAGNOSTICS` line can now say `upgraded` (#131).

## v0.9.0-beta - 2026-12-29

### Added

- **Graphs open full screen**: click one in Details, or the Overview's latency and packet loss, and zoom in by dragging, the mouse wheel, a pinch or the buttons, with finer points as you go, down to one minute. Dropouts and incidents of medium severity or worse are marked: click one to see it in Details. Lines can be hidden, the period shown in Details, and the graph saved as an image (PNG) with its title, period and time zone ([Graphs](docs/dashboard.md#graphs), #116).

### Changed

- The Viewer shows a period it has already worked out straight away, instead of reading its logs again each time for its first 10 minutes (#116).

### Removed

- **The wrong-network warning**, with `EVENT_WRONG_NETWORK`, `droptrace profile network` and the dashboard's **Remember for**. DropTrace is made for a computer that stays on one network, and no longer checks which one it's on or reads the router's MAC address. Profiles stay, for separate tests, and are switched by hand. An `EVENT_WRONG_NETWORK` line is ignored with a note, which Settings can remove; a rule of your own with the condition `not this profile's network` has to be deleted ([Profiles](docs/configuration.md#profiles), #15).

### Fixed

- The Viewer and the web page show every time in the logs' time zone, like the PDF and the exports, not in the time zone of the computer they're opened on (#119).
- Windows desktop app: photos can be added to Diagnostics entries. The window dropped any message from its page over 32,768 characters, which almost every photo is (#120).
- Windows: a `LOG_DIR` of your own is no longer refused as "not DropTrace's" once it holds Diagnostics entries or photos, or an imported profile's logs. Deleting such a profile with its logs, or uninstalling with purge, takes those files too, and on Linux they get the same owner and permissions as the logs (#121).
- Importing a Viewer export brings the photos on its Diagnostics entries too, not just the entries (#122).
- With `INTERFACE` (Network adapter) set, "Your usual DNS server failing" no longer stays on when the computer's DNS server runs on the computer itself, as systemd-resolved's `127.0.0.53` does (#124).
- **A dropout just before the computer slept no longer counts the sleep as time down**, which could show 0% uptime for a day or more. It ends at the last ping before the pause, and its verdict says so; still down up to a minute after waking is a second dropout. The same goes for DNS, TCP and TLS outages, a router or target not answering, a degraded connection and incidents. Reports on logs already recorded are corrected too, as they're worked out from the raw log; the events log keeps what was concluded at the time (#125).
- The first round of pings after the computer wakes is logged with the time it was sent, not the time planned before the sleep, so the log no longer shows an answer, or a lost ping, from before it (#126).
- Linux: `install.sh --gui` says when the desktop app is still open on the old version after an update, and to quit it and open it again.

## v0.8.0-beta - 2026-12-20

### Added

- The **Viewer can be installed**: on Windows from its own MSI (`DropTrace-Viewer-…-setup.msi`), just for you with no administrator needed, or for everyone with `ALLUSERS=1`; on Linux from a `.deb`, `.rpm` or Arch package, or a Flatpak, which shows the dashboard in its own window and reaches only the files you open with it. It's in the Start menu or app menu and in **Open with** for ZIP and `.tar.gz` files. The portable `.exe` and AppImage stay ([Viewer](docs/viewer.md#get-it), #112).
- The OpenSSF Scorecard runs weekly and on every push to main, with its results in code scanning and published to OpenSSF and a badge in the README, so the security baselines' Scorecard rows are measured (#97).
- Settings DropTrace no longer has (such as `DROP_AFTER` or `TARGET`) can be taken out of the config files: **Remove …** on the note at the top of Settings, or `droptrace set --clear-removed` (#107).
- A [Network lockdown](docs/network-lockdown.md) page: what DropTrace needs from the network, what's optional, and how to allow only that (#113).
- The web page has its own sign-in page and a **Sign out** link, and signs a browser out after 15 minutes with nobody using it (`WEB_SESSION_IDLE`; the dashboard refreshing itself doesn't count). **Remember me** keeps a browser signed in for 30 days (`WEB_SESSION_REMEMBER`), for a wall display. Restarting the service (an update, or a save from Settings) signs everyone out, and the sign-in page says which. Prometheus still signs in to `/metrics` with HTTP basic authentication; nothing else takes it any more (#111).
- **Two-step sign-in** for the web page, off until set up: after the password, a code from an authenticator app, or one of ten one-time recovery codes. Set it up in Settings → Web page → **Two-step sign-in** (a QR code and the secret as text) or with `droptrace web-mfa setup`; `droptrace web-mfa off` turns it off for a lost phone. Remember me covers both steps; `/metrics` stays password-only (#109).
- The Docker container can run as a user of your own instead of its root, with no capabilities at all: a `user:` line in `docker-compose.yml` ([how](docs/docker.md#running-as-another-user)). Root stays the default (#110).
- Windows and Linux record more about the network adapter carrying the internet, each with a setting that's on by default:
  - its traffic every 10 seconds, the average and the busiest second (`TRAFFIC`, #102);
  - a wired card's link speed, the adapter's errors, and on Linux its link dropping between the 3-second checks, which now counts in a dropout's verdict like the adapter going down (`ADAPTER_HEALTH`, #103);
  - its IPv4 address and IPv6 prefix, and each change (`ADDRESS_CHANGES`, #104).

  Each dropout's evidence shows the traffic just before it, and any errors, speed or address changes near it. The Logs tab has a **Traffic** choice.
- **Photos** on Diagnostics entries: up to four an entry (JPEG or PNG, up to 10 MB each), each with an optional caption, from the Diagnostics tab or `droptrace diagnostics photo N FILE`. DropTrace keeps its own copy without the location and camera details a phone adds, the right way up and at most 2048 pixels across. The fault report prints the latest entry's photos small with their captions, the evidence ZIP and the Viewer export carry them all, and the raw log's `DIAGNOSTICS` line records each photo's SHA-256 (#106).
- **TLS checks** and a **path MTU test** (#105). Every 30 seconds DropTrace opens a TLS (HTTPS) connection to 1.1.1.1 and 8.8.8.8 and times the handshake, checking the certificate (`TLS_CHECKS`, `TLS_EVERY`): a connection that opens but whose handshake stalls or fails is how "some sites won't load" shows up, and it's a **TLS failing** event. Every hour it finds the largest packet that gets through to the first target unfragmented (`MTU_EVERY`), and a change is a **Path MTU changed** event. Both show on the Overview and in the report, with their own lines in the raw log (`TLS`, `MTU`).

### Changed

- On Linux the desktop app's **Import…** uses GTK's own Open box (no kdialog or zenity needed), and `droptrace-gui viewer FILE` opens the Viewer in a window of its own, not the browser (#112).
- On Windows a failed TCP check says why in a few words, as on Linux (`connection refused`, `connection reset`), not Windows' own sentence in the system's language (#105).
- Alerts can go to up to five **alert channels**, each ntfy, Discord, Slack, Gotify, a JSON webhook or **email** (SMTP with STARTTLS or TLS), with its own minimum severity, sending each alert as it happens or a **digest** every so often, daily or weekly (critical alerts still go straight away). Each channel has its own queue, so one that's down holds up no other. Settings → Alerts lists them with Add, Edit, Test and Remove, and the Welcome Wizard adds the first; `droptrace test-alert N` tests one. **Formats:** `WEBHOOK_URL`, `WEBHOOK_SEVERITY` and `WEBHOOK_FORMAT` are gone, so an existing webhook stops: set it up again as channel 1 (`ALERT_1_TYPE` and `ALERT_1_SEVERITY` in `events.conf`, `ALERT_1_URL` in `secrets.conf`); `test-webhook` is now `test-alert`, and the MSI no longer takes the webhook's settings (#99).
- DropTrace is now licensed under the GNU GPL, version 3 or later, instead of the MIT licence. It stays free to use, copy and change; anyone who passes on a copy, changed or not, must pass on its source under the GPL too. v0.7.2-beta and earlier stay under MIT (#115).
- Without root or `CAP_NET_RAW` (user mode, or the container run as another user), DropTrace now traces routes and watches the hops through the kernel's ping sockets, so verdicts are as precise as with root (#110).

### Fixed

- The PDF's charts show the date beside the time when they run past midnight, so a report over a day no longer seems to go back in time (#114).
- Alerts and the events log keep acronyms in capitals mid-sentence: "DNS outage ended" and "pings stopped: inside the ISP or beyond", not "dns" and "isp" (#99).

### Removed

- The old bash and PowerShell scripts and RMM scripts (`DropTrace-RMM.ps1` too), on hold since they were left out of releases: they wrote a log format the programs no longer read. The Configurator's Scripts mode and `droptrace default-config scripts` went with them. The scripts will be rewritten near v1.0 (#20).

## v0.7.2-beta - 2026-12-14

**Security update:** yes (Windows): Log files already there when LOGS_READABLE_BY was switched to admins could still be read by other users of the computer.

### Security

- Windows: switching to `LOGS_READABLE_BY=admins` now takes every user's read access off the log files already there, not only the folder: when the change was made in the signed-in desktop session (tested with an elevated task there), Windows left them readable, today's log included, by anyone who knew a file's name. Every install, update and settings save now resets them, so updating repairs a machine already switched (#108).

### Fixed

- With `LOGS_READABLE_BY=admins`, a standard user's desktop app: the Diagnostics tab says the entries can't be shown there and saves a new one through the administrator prompt (it said the monitor wasn't running, or showed no entries), and on Linux the Overview says only administrators can read the logs (it suggested restarting the service) (#100).

## v0.7.1-beta - 2026-12-14

### Added

- The **Diagnostics** tab, after Details: a history of your own entries, each with when (a moment or a period), the steps you tried, the conditions (rain, a storm, a power cut, a technician's visit…), what was affected, your contact with the ISP, what the lights on the NTD, NTU or modem showed, and notes, all optional, with Edit and Delete. The fault report shows the latest in full and the earlier ones as a line each; an entry that overlaps an incident is shown beside it as your note (in the report and Details), never as a cause; every export carries them all. Each change is a `DIAGNOSTICS` line in the raw log, without the entry's text. Saved from the desktop app, the web page (with `WEB_SETTINGS` on and signed in) and `droptrace diagnostics` (#100).

### Removed

- Settings → Steps already taken, and `STEP_*` and `STEPS_OTHER` in report.conf: the steps are in the Diagnostics tab now. Dates already in report.conf aren't moved: add them as an entry (an old report.conf warns that they're unknown settings) (#100).

### Changed

- README: badges under the title, the "in active development" and "not tested on real systems" warnings removed, and the Use at your own risk and cybersecurity baseline notices combined into one short Caution (detail on the Wiki's new Caution page).
- Documentation: the scripts and RMM scripts are described only as pending a complete rewrite from scratch (a lighter version of the app; the RMM scripts designed last), and the GitHub update check is listed in the server page's outgoing connections.
- Connection types and wording for any network: FTTC and FTTN no longer say NBN (#100).

**Formats:** the raw log has a new `DIAGNOSTICS` line (still log format 3; earlier versions skip it), `diagnostics.json` (format 1) sits beside the logs and goes into every export, and report.conf no longer has the steps.

## v0.7.0-beta - 2026-12-14

### Added

- The public IP is checked as soon as a dropout ends, not up to 5 minutes later, and each dropout shows the public IP before and after it (in What was measured, the incidents and the reports), so a new address can be tied to the dropout (#92).
- Patterns in when dropouts happen, once there are 3 or more: busy hours (7–11 pm) against the rest of the day, dropouts that began at the same time on different days, and the time between dropouts. In Details → Insights, the PDF's fault summary and the text report; numbers only, never a cause (#93).
- Steps already taken: in Settings (and the Configurator) you can put the date you restarted the modem and router, tried another cable, plugged a computer straight into the router, checked the NBN box's lights and turned off other devices, plus anything else in your own words (no dates after today). The fault report lists them under your service details as your own account, so the ISP's help desk can skip asking (`STEP_*` and `STEPS_OTHER` in report.conf, #94).
- Configurator: downloads can have Windows line endings (CRLF); it picks them when a file you open has them (#95).
- `droptrace export viewer --all` exports every day on record, and `--all-profiles` makes one Viewer export per profile, into the folder `--out` names (#96).
- LAN addresses to ping (`LAN_ADDRESSES`): devices on your side that a traceroute never shows, such as a bridged modem. They count as your side in the verdicts, so "the modem answered, the ISP's first hop didn't" gives Router to ISP, and one that stops answering while your router answers gives Local network. In Settings → Router & route, the dashboard's path, the reports and `droptrace check` (which says when one doesn't answer: not every router passes traffic to a modem's address). A new default rule, `EVENT_LAN_UNREACHABLE`, and the watches `lan <ip>` and `any lan` (#91).

### Fixed

- A TCP outage, and the TCP failing event, ended when the TCP check that worked started, not when its connection opened: a check that started just before the connection came back made TCP look like it worked a few seconds before it did (#98).

**Formats:** the raw log's `SETTINGS` line names the LAN addresses (`LAN …`, or `LAN off`) and `PING` lines can hold `lan` replies. Still log format 3, but an earlier version (an older Viewer) skips the `PING` lines that hold them.

## v0.6.0-beta - 2026-12-13

### Added

- The web page can change the settings too: signed in, it has Settings, Profiles, the speed test and Re-measure, as in the desktop app (`WEB_SETTINGS`, on by default; Linux with systemd, and Windows). Saves are made by a separate helper that the system confines to DropTrace's own folders, with no network, and each one is logged with who saved it and from where. A few things stay on the machine itself: the page's HTTPS, ports, firewall rule and login, `WEB_SETTINGS`, your own certificate, a log folder elsewhere, and deleting logs. Secrets change only over HTTPS. The page won't monitor a profile whose own page is off or can't save, and a profile made there with the standard settings keeps the page's settings and login (#87). Profile changes made there are in the system log too (`PROFILES`, #88). `WEB_SETTINGS=off` keeps the page read-only. In Docker, and with OpenRC, runit or SysV, the page stays read-only (#80).

### Changed

- Documentation slimmed: each guide in `docs/` keeps the essentials and points to its page in the new GitHub Wiki for longer explanations, alternatives and every option. The README's feature list and edition comparison moved there too (#49).
- New Troubleshooting page (docs and Wiki), starting with Docker's "permission denied" on a `./data` folder you made yourself (#66).
- Ookla's Speedtest CLI: DropTrace's own install steps for each system, tested on 12 December 2026, are on the Wiki's new Installing Ookla Speedtest CLI page, linked from `droptrace check`, Settings and the speed test card. On Windows, winget's copy is no longer used (its permissions let the installing account change it): install the zip as the page shows (#73).
- Settings, Speed test compares the three providers (#79).
- With update checks on (`UPDATE_CHECK=on`), the dashboard shows a banner while a newer release is out, with **More info** on how to update this install (and **Install update** in the desktop app). The web page and Docker get it too: with the web page on, the service now checks GitHub for the latest version every six hours (off by default, as before) (#81).

### Fixed

- Linux desktop app: Install update always failed after the administrator's password, with "the downloaded program won't run on this machine"; nothing was changed. From v0.5.1-beta, update once with `sudo droptrace update` (#86).
- Windows desktop app: Install update seemed to do nothing, because its question (and the other messages from the page's buttons and the tray menu) opened behind the window. They now open on top (#81).
- The desktop app didn't start at sign-in, and its menu's Settings entry didn't open: given only its own options (`--background`, `--settings`, the installer's `--open`), `droptrace-gui` refused them as an unknown command (#85).
- Linux desktop app: it said "Only administrators can read DropTrace's logs (LOGS_READABLE_BY=admins)" whenever it couldn't read them, including when the account just wasn't in the `droptrace-logs` group yet, or was added since it logged in. It now says which, and **Give access** (or `sudo droptrace logs-access`) adds the account with an administrator's password (#77).

- Settings didn't notice Ookla's Speedtest CLI installed while the app was open: **Check again** beside it looks afresh (#78).
- Fedora's own `speedtest` program (a different one) was refused with "didn't run: exit status 1"; the message now says it isn't Ookla's and to remove it (#73).
- An event inside its cooldown that opened a new incident left it with no title and no events: `INCIDENT medium : 0 events` in the events log, and "undefined" on the Overview banner (#72, #65).
- Linux: `uninstall --purge` left `/etc/droptrace` (each profile's change notes) and `/var/lib/droptrace/updates` (#68). `uninstall --purge` and the MSI's `PURGE=1` also delete the Welcome Wizard marker of the person running them (Linux: the one behind `sudo` or `pkexec`; the MSI: the person who started it, none when it runs as SYSTEM), so the wizard shows again after a reinstall; other people's are left (#68).
- Windows: `droptrace.exe install` (without the MSI) stopped with "creating the service failed: The account name is invalid…", and left no service. Over `ssh` without `-t`, `install --server` also waited for a login nobody could type: it now asks only when its input is the console, and otherwise says how to set the login afterwards, as on Linux (#84).
- `uninstall --purge` on Linux left the log folders no profile pointed at any more (a deleted profile's, or the one used before `LOG_DIR` changed) and `/var/log/droptrace` holding them. It now deletes the whole standard log folder, as Windows already did; a custom `LOG_DIR` still loses only DropTrace's own files (#83).
- A dropout soon after the monitor restarted (after every settings change and update) was placed as "Unknown" or "Past your network", saying the router or hops "weren't answering reliably", when they had been: the replies from before the restart now count, and a probe pinged too few times to judge says so (#71).
- TCP and DNS outages ended at the next usual check (every 30 s), so they and their incidents were logged as lasting longer than the dropout. A TCP outage (and the TCP failing event) now ends at the first TCP check that works (the checks every 2 s during a dropout count), and DNS is checked once as soon as the connection's back (#74).
- DropTrace's own speed tests in the evidence (#75): incidents and degraded spells a speed test set off are marked "Measured during a DropTrace speed test" in the reports, and not counted when the test alone made them; a speed test during the first baseline or a Re-measure makes it measure again; a test the server cut short (403 or 429, after several tests from one address) isn't saved, since it measured the server's limit, not the line; a latency under load that wasn't measured shows as "?" on the card and is empty in speedtests.csv, not 0. The SPEEDTEST line says how long the test took, and `?` for a latency not measured.
- `export --from/--to` with times says the times it saved, and `update --reinstall` ends with "Reinstalled DropTrace ..." (#76).
- The desktop app's speed test card follows providers turned on or off with `droptrace set` without being reopened; "Hops watched" no longer stays "auto" for minutes when the monitor started during a dropout (the traceroute when it ends finds the hops); the Overview's tiles follow a dropout as it starts and ends instead of lagging up to a minute; and on Linux, `uninstall` closes the desktop app where it's still open (#76).
- Windows: `set` and `web-password` list the settings they changed, as on Linux, and `install.ps1` waits for the service's first status before showing it, so a fresh install no longer says "not recording right now" (#76).
- A speed test's latency under 1 ms (a server on your network) said "0 ms" in `droptrace speedtest`, the system log and the PDF; it now has one decimal (#88).
- After an update, a setting new in the version (or no longer a setting) was logged in `SETTINGS CHANGED` as "not saved through DropTrace: the config files were edited or replaced". It now says DropTrace's version changed (#88).
- A `LOG_DIR` change gave no `SETTINGS CHANGED` line, as the new folder had nothing to compare with. It's now in both folders' system logs, saying where the logs moved, how and by whom (#88).
- Windows: the Overview kept saying "clock not synced" when Windows Time was checked just as it started, before its first sync. It's now believed only when two checks 10 minutes apart say so, and a clock whose state can't be told says why ("Windows Time only runs while it syncs") in Details and `droptrace status` (#88).
- The desktop app's Welcome Wizard opened by itself for standard accounts too, which can't save it without an administrator. It now opens by itself only for administrators; anyone can still open it from the top of Settings (#88).

## v0.5.1-beta - 2026-12-12

### Added

- The system log records every update attempt and how it ended: `UPDATE STARTED`, `UPDATE CANCELLED` (an administrator prompt cancelled), `UPDATE FAILED` with why, and `REINSTALLED` for the same version. `UPDATE CHECK` says whether the app or the command line asked (#55).
- Custom ranges with times, not only dates, on Details, Logs and Export, in the logs' time zone (#53).
- The PDF report has its contents on page 1, bookmarks, and links between sections (#56), and is tagged for screen readers: headings, tables with their headers, and a description of each chart (#59).
- Ookla's Speedtest CLI as a third speed test provider, when it's installed (#54).
- The AI analysis export: the data and logs with a guide that tells an AI what was measured, what was calculated and what DropTrace concluded (Export card, `droptrace export ai`) (#61).
- The install scripts take a version: `install.sh --version 0.4.0`, `install.ps1 -Version 0.4.0` (#64).

### Changed

- Settings shows only what applies: LibreSpeed and Ookla are each turned on or off, and the speed test card offers only those that are on. The Configurator's Web page section shows only the port while the page is off (#60).

### Fixed

- `droptrace update` no longer suggests `--reinstall` where it can't update (Docker, the Flatpak, a copy that isn't installed).

### Removed

- The test releases before v0.4.0-beta were withdrawn, with their Docker images. The messages and docs that pointed to them are gone, including the v0.3.0-alpha Viewer for log format 2 (#69).

## v0.5.0-beta - 2026-12-11

**Security update:** yes: Saves by root or an administrator into a log folder could write through a link left there by the service's account.

### Added

- `droptrace update` updates an install from the command line on Linux and Windows, keeping the edition, settings and logs (`--check`, `--yes`, `--reinstall`). The Linux desktop app's **Install update** runs it (#50).
- Linux watches network adapters and Wi-Fi as Windows does: Wi-Fi connecting and disconnecting, its signal, and adapters going down (#21).
- The system log records settings changes (how and by whom; a secret only as set, changed or cleared), updates and update checks (#48). The Logs tab groups its kinds.
- **Import…** in the desktop app makes a new profile from a Viewer export (#32).
- LibreSpeed as a second speed test provider (#39).
- **What was measured**: a facts-only list in the PDF, the text report and the dashboard (#44). **Where the pings stopped** on Details (#42).
- Connection type takes any text, with common types suggested (#51).
- A warning when the time zone is UTC only because nothing chose one (#41).
- With only nftables or iptables on Linux, the exact firewall commands for the web page, and how that system keeps them after a restart (#38).

### Changed

- The desktop app's speed test runs in the service, with no UAC or pkexec prompt (#36).
- The web page's ports are opened in the firewall only when asked: `WEB_FIREWALL` is off by default, and `install --firewall` replaces `--no-firewall` (#38).
- Conclusions name the other possible causes, not one, with softer wording and flags for packet loss (#42, #43). A failed DNS check says the lookups failed, not that the server stopped answering.
- The Probes table splits pings into sent, received and lost (#46).
- `install.ps1` prints the `msiexec` command, and the WebView2 installer's source, version, signature, switches and result (#34, #35).
- Built with Go 1.27.5, which fixes four vulnerabilities in Go's standard library.

### Fixed

- Expanded events stay open across the web page's live refreshes (#45).
- The footer says HTTPS or plain HTTP as the page was served (#47).
- Linux log folders are setgid, so files the service makes later stay readable by `droptrace-logs` (#40).

### Security

- Saves by root or an administrator into a log folder never write through a link (#30).

## v0.4.0-beta - 2026-12-09

### Changed

- DropTrace is split into the engine (measures, and writes the raw log), the analyser (reads only the log, live or from files) and the front ends. The editions build on each other: CLI, server, desktop app; the Viewer is the analyser and window without the engine (#31).
- The installed monitor is the server edition, started with `droptrace service`.
- Docker profiles live in `/config/profiles/<name>` and `/data/<name>`; `DT_PROFILE` picks one.

### Added

- `droptrace import` makes a new profile from a Viewer export.
- Reports name the computers that recorded the period.
- `droptrace check` notes changed settings this edition can't use.
- A `--server` install asks for the web page's login at a terminal (#28).
- A wrong-network warning for profiles, and a Profiles menu in the tray (#15).
- A Web page section, with its login, in the desktop app's Settings (#29).
- The dashboard, reports and `status` say which stretches of the log they left out for being in another format (#33).

### Fixed

- Linux `uninstall --purge` also deletes the upgrade backups, the layout file and the `droptrace-logs` group (#27).

### Removed

- The upgrade code for earlier versions: before v1.0 a file in another format is refused with a message saying what to do.

**Formats:** log format 3, the raw log (what was measured), with the events and system logs beside it. Updating from the test releases before it isn't supported: install fresh ([updating](docs/updating.md#updating)).

## v0.3.0-alpha - 2026-12-08 (withdrawn)

### Added

- Signed checksums: each release's `SHA256SUMS` is signed with DropTrace's release key, and the installers and updater check it (#18). The updater's elevated step checks the signature itself (#16).
- **Check for updates now** in both desktop apps' tray menu and Settings (#11).
- The web page's ports opened in firewalld or ufw at install (#12).

### Changed

- MIT licence from this version on.
- The scripts and RMM scripts are on hold for a rewrite, and left out of releases.
- `web-password --user` sets the user and password in one step; `WEB_USER` alone is saved, and the page stays off until there's a password (#9).
- The speed test downloads in 8 MiB requests; a 403 or 429 partway keeps what was measured (#10).
- Every release's Docker image is tagged `latest`.

### Fixed

- Releases attach only DropTrace's own files (#26).

## v0.2.0-alpha - 2026-12-06 (withdrawn)

### Added

- The DropTrace Viewer: the Viewer export, and a read-only dashboard for logs from elsewhere, released portable (Windows `.exe`, Linux AppImage). The scripts make Viewer exports too (`collect --viewer`).
- The Configurator: config files and a Compose file, made in the browser.
- Updates between versions upgrade the config and state files.
- The web page logs every sign-in and wrong login.
- Signed build provenance and an SBOM for each release and the Docker image.

### Changed

- The web password is stored only as a slow hash (`WEB_PASSWORD_HASH`).
- The Windows service runs as its own account, `NT SERVICE\droptrace`.
- Verdicts: private ISP hops no longer count as your network, "Past your network" when no ISP hop narrows it down, and a real CGNAT check.
- Docker: the password never on a command line, resource limits, the build image pinned by digest.
- The release workflow publishes each release itself.
- The RMM script is suspended.

**Formats:** config files carry `CONFIG_VERSION`; the state files and the install carry a format number; log format 2.

## v0.1.0-alpha - 2026-12-05 (withdrawn)

The first release, combining the earlier network-trace projects into one program.

- The monitor: pings every second, a dropout after two missed, TCP checks and a traceroute during each, verdicts on where it happened, incidents, event rules and alerts (desktop notifications, webhooks).
- Dynamic setup: a 5-minute baseline of the connection on first start.
- The speed test (Cloudflare, quick or full).
- The ISP fault report (PDF, text and CSV) and `droptrace export`.
- The dashboard, with incidents, insights and the baseline; the Welcome Wizard; Settings with an event rules editor.
- Profiles: separate settings and logs for each network.
- The web page: off by default, HTTPS with a self-signed certificate, a login with lockout.
- Editions: the Windows MSI with its tray app and window, the Linux server and desktop app, the Docker image, and the scripts and RMM script.
- Secrets in `secrets.conf`, readable by administrators only and never on a command line; the Linux service as its own user; `LOGS_READABLE_BY`.
