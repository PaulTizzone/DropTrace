# Configuration, profiles and timing

## Config files (one folder per profile)

Linux `/etc/droptrace/profiles/<name>/`, Windows `C:\ProgramData\DropTrace\profiles\<name>\`, user mode `$XDG_CONFIG_HOME/droptrace/profiles/<name>/`, Docker `/config/profiles/<name>/` (read-only; DT_PROFILE picks the profile, architecture.md). Each file starts with CONFIG_VERSION (releases.md).

- `droptrace.conf`: core (targets, timing, thresholds, checks, storage, web page incl. WEB_FIREWALL, updates, DYNAMIC_SETUP).
- `events.conf`: EVENT_ rules, NOTIFY_SEVERITY, the alert channels' ALERT_n_ settings (monitoring.md, #99).
- `report.conf`: optional service details for the ISP report (name, ISP, service/account number, connection type), edited in the wizard and Settings > Your service. The steps already taken moved to the Diagnostics tab (#100, logs-and-reports.md): they're not settings.
- `secrets.conf`: each alert channel's ALERT_n_URL, ALERT_n_TOKEN and ALERT_n_PASSWORD, and WEB_PASSWORD_HASH. Readable only by root/administrators and the service, and created that way (`writeSecretFile`). Never on a command line: not MSI properties (msi-configure ignores them); `set --stdin` reads KEY=value lines; `web-password` for the password; the desktop apps pass them to their admin prompt on stdin (Linux) or the pending folder (Windows). The Settings page shows only whether each is set. Any save moves a secret found in another file here. Never in a Viewer export or the Configurator. A normal user can't read it (`SecretsHidden`); LoadConfig then assumes a password while WEB_USER is set.
- Machine-wide, not per profile: `web-cert.pem` / `web-key.pem` in the config root; `firewall` (Linux, state: "Don't change this file").
- State beside the logs: `baseline.json` (written only by dynamic setup, `droptrace setup`, Re-measure), `speedtests.json`.

Rules for every file: the Settings page and `set` edit whichever file a key lives in, changing only the changed lines (the careful writer). A key found in another file still counts. Setting names are letters, numbers and `_`; values can't contain a double quote; numbers go through `parseFinite` (no NaN or infinity). A save refused for bad settings is a `settingsError` (apply-config exit "invalid"). Removed keys are ignored with a warning naming the replacement. Every setting can be set with `DT_<KEY>`, which wins over files. The app re-reads its settings when a file changes. The Settings page and the Configurator show a setting only while what it belongs to is chosen or on, after the choice that reveals it (#60); hidden ones keep their values, and `check` and the file still list every setting.

## Profiles

For roaming devices: each profile has its own config files and its own log folder (so its own baseline, report details, speed tests and exports).
- One active at a time, monitored by the one service. Chosen by hand, and by itself only when that's turned on (below).
- `default` always exists (can't be renamed or deleted); used when none is chosen or the chosen one is gone. The active name is in `<config root>/profile`; logs in `<log root>/<name>/`.
- Names: `[A-Za-z0-9_-]`, 1–32, not starting with `-`, unique ignoring case, no Windows device names. Inputs only accept those characters.
- `droptrace profile list|new|use|rename|delete`, `--profile NAME` on every command; the desktop app runs the same commands behind its admin prompt. The window can show any profile; the tray follows the monitored one.
- A new profile copies the active one's settings (not LOG_DIR) unless asked for standard ones. Switching restarts the service and moves the firewall ports. Deleting keeps logs unless asked. Cleanup covers every profile (own KEEP_DAYS; the active profile's size and free-space limits over all).
- `--config` bypasses profiles. `DT_CONFIG` is gone (Paul, 2026-12-09): only Docker used it.
- Wrong-network warning (#15): each profile remembers up to 32 networks (none dropped to make room, #118) by the router's MAC address in `networks.json` beside its logs (the first learned by itself; more through the banner's **Remember for** or `profile network add`, which reads the service's status; `forget` clears them). Only the MAC counts on every system (the Wi-Fi name is shown as detail, on Windows and Linux). Checked once a minute while the router answers; no check with no ARP entry (VPN, PPP) without profiles (--config), or in Docker. Warns only with two or more profiles: `EVENT_WRONG_NETWORK` (medium, `router | not this profile's network`) fires once when it stops matching, NETWORK lines in the system log, and a dashboard banner while it doesn't, with **Switch to** a profile that has seen it. Never switches by itself unless that's on.
- **Switching automatically (#118, Paul 2026-12-22 and 2026-12-26;** `engine/autoswitch.go`, `engine/automerge.go`, `logstore/merge.go`**):** one switch for the computer, off by default (`<config root>/auto-switch`, administrators only).
  - **Hold:** when an adapter or Wi-Fi goes down, the computer wakes, the router or the Wi-Fi's name changes, or the monitor starts after 2 minutes or more, lines go to `<logs root>/.hold` (raw, events, system, speed tests) with `hold.json` saying what's needed to place them. The live analyser follows them there. After a pause it begins when misses count again (they'd be a dropout in another profile's log, which doesn't show the pause). Diagnostics changes are refused during one.
  - **Identified** every 5 seconds from the kernel's or Windows' neighbour table, confirmed entries only (`netprobe.FreshRouterMAC`), so a router that ignores pings counts and an entry from the last network doesn't. Only the MAC decides; the Wi-Fi name only suggests a profile in the prompt.
  - **Same network:** the lines go back on the end of the profile's files, with no restart and no gap. **Another profile's:** the settings helper makes it active and restarts the service (a second or two), whose start merges the hold as a run of its own (START and SETTINGS at the hold's start, STOP there in the old profile). Several profiles with that router: the most recently monitored. **None's:** an automatic profile at once (the active one's settings, not report.conf; marked by an empty `automatic` file until named; at most 100).
  - **No router for 10 minutes while connected** (VPN, PPP, dead router): an automatic profile. If its router is then identified with no change of network since, its logs are added to the profile that knows it.
  - **The prompt** (banner, notification, `droptrace profile`): name it, or add it to another profile, until the computer leaves the network. Its Diagnostics entries count on from every other profile's, so a merge keeps their numbers.
  - **A pick by hand** holds until another router is identified.
  - **Merges** are done only by the monitor, before it starts recording: source bytes appended (a new gzip member to a compressed day), a journal and fsync per file so one cut off anywhere finishes exactly, refused unless the source is newer. What can't be merged is kept in `<logs root>/held-<time>`.
  - The raw log has no line for it (Paul): the system log says it all. A profile whose web page needs other firewall ports is still switched to, with a warning (the helper can't change the firewall).
  - Three failed switches put the hold back in the monitored profile's logs, with the wrong-network warning. Not in Docker, with `--config`, under other inits, or for `run` in a terminal; user mode does it in the app (`backend.RestartInApp`).
- The tray has a Profiles submenu (radio items; switching asks for an administrator, as `profile use`).

## Timing and thresholds

- PING_EVERY="1" (0.5–60 s), PING_TIMEOUT="2" (0.1–10 s, may exceed PING_EVERY: rounds overlap and are processed in send order). Applies to targets, router and hops. "in a row" counts pings; "within"/"for" windows are time. Downtime counted in seconds.
- HOP_COUNT="auto": hops up to the first ISP hop (first public or CGNAT-range address past private ones) plus one, at most 6. A number 0–10 still works.
- LATENCY_HIGH, LATENCY_SEVERE, JITTER_HIGH: a number (ms) or "auto" (per target, from the baseline), falling back to 150 / 400 / 30 ms. A number the user sets always wins. No JITTER_SEVERE.
- INTERFACE applies to pings, traceroutes, the path MTU test and the DNS, TCP, TLS and public IP checks (`ifaceDialer`); not the speed test.
- PUBLIC_IP_URLS must be https://; HTTPS→HTTP redirects refused.
- DNS_SERVERS default "system, 1.1.1.1, 8.8.8.8" (managed installs set `system`).
- Path MTU: not measured or set (agreed).
- Removed: DROP_AFTER (→ EVENT_DROPOUT), DEGRADED_LOSS/LATENCY/JITTER (→ quality rules, LATENCY_HIGH, JITTER_HIGH), WEBHOOK_EVENTS, WEBHOOK_URL, WEBHOOK_SEVERITY, WEBHOOK_FORMAT (→ alert channels, #99), TARGET, TRACE_PROTOCOL (scripts only).

## Dynamic setup (baseline)

- DYNAMIC_SETUP="on" by default; opt out with `install.sh --no-dynamic-setup`, MSI `DYNAMIC_SETUP=0`, Docker `DT_DYNAMIC_SETUP=off`.
- Runs once per profile: first start for CLI, server and Docker; the desktop app's Welcome Wizard offers "Measure my connection (about 5 minutes)" or "Use standard settings". Long enough for 250 pings per target (5–30 min), only if healthy (all targets answering, <2% loss, no wild swings); otherwise logs "baseline postponed: connection unstable" and retries next start or in an hour.
- Locks in: never re-runs automatically. Only `droptrace setup` (alias calibrate) or Re-measure (old vs new before saving).
- Measures per target latency (median, p95): high = max(p95 × 1.5, median + 30 ms, 40 ms), severe = max(high × 2.5, 100 ms); jitter limit = max(jitter × 3, 10 ms); router latency; which hops answer and the ISP's first hop; DNS and TCP times; IPv6 working; the CGNAT check's result (`cgnat_check`; `setup` keeps the last one); Wi-Fi vs wired. Shown with its ping count in the dashboard, `check` and the report. Reloaded when baseline.json changes.
