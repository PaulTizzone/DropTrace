# The `droptrace` command

Every program edition (CLI, server and desktop app, on Linux and Windows) is the same `droptrace` command: the server is it installed as a service, and the desktop app adds the window. On Windows it's on the PATH after installing.

## The CLI edition

The CLI edition is just this command: one file with no dependencies. `droptrace run` runs the monitor in the window; the installer below sets it up as the [server](server.md) (the service), with its web page off unless `WEB_PORT` is set (`--server` sets it).

```bash
# Linux (any distro, as root)
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh
```

On Windows, download `droptrace-windows-amd64.exe` (or `-arm64.exe`) from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest), rename it `droptrace.exe`, and run `.\droptrace.exe install` in an administrator PowerShell.

Reports come from [`droptrace export`](#exports), and `droptrace status` shows what's happening now.

## Commands

Commands that change things need root (Linux) or an administrator prompt (Windows).

| Command | What it does |
|---|---|
| `status` | Is it running, and what's the connection doing right now. Exit code 0 when it's running, so it works in scripts. |
| `check` | Checks the config and shows every setting and where it came from (default, file, or `DT_` variable), the event rules in use and the [baseline](configuration.md#baseline), and whether measuring it again looks worthwhile. It also lists the settings you've changed that this edition has no use for (kept for the editions that use them). |
| `setup [--yes]` | Measures the connection for 5 minutes and saves it as the [baseline](configuration.md#baseline) (also `calibrate`). Shows the old and new numbers and asks first, unless `--yes`. Run it as root or an administrator. |
| `set KEY=value ... [--stdin]` | Changes settings and restarts the service. Only those lines of the config change. `--stdin` also reads `KEY=value` lines from standard input: use it for an alert channel's `ALERT_n_URL`, `ALERT_n_TOKEN` or `ALERT_n_PASSWORD`, and `WEB_PASSWORD` (saved as its hash), so they're never on a command line (which other programs and EDR process logs can see). With `--profile` another profile's settings change, and nothing restarts. |
| `profile [list]` | Lists the [profiles](configuration.md#profiles); `*` marks the active one. |
| `profile new NAME [--blank \| --copy-from P]` | Makes a profile, copying the active one's settings unless `--blank` or `--copy-from`. |
| `profile use NAME` | Makes it the active profile and restarts the service, which then monitors it. |
| `profile rename OLD NEW` | Renames a profile and its log folder (not `default`). |
| `profile delete NAME [--logs]` | Deletes a profile's settings (not `default` or the active one). `--logs` deletes its logs too, after typing its name (`--yes` skips that). |
| `speedtest [--quick] [--provider cloudflare\|librespeed\|ookla] [--json] [--no-save]` | Tests download and upload speed with Cloudflare, or the LibreSpeed server or [Ookla's Speedtest CLI](dashboard.md#ookla-speedtest) (installed yourself) while they're turned on (`SPEEDTEST_LIBRESPEED`, `SPEEDTEST_OOKLA`) (`SPEEDTEST_PROVIDER` unless `--provider`; at most 250 MB, or 50 MB with `--quick`; Ookla's has no limit and no `--quick`; see [Speed test](dashboard.md#speed-test)). Saved to the logs and the report unless `--no-save`. |
| `diagnostics [list [--json] \| add OPTIONS \| edit N OPTIONS \| upgrade N [OPTIONS] [--yes] \| photo N FILE [--caption TEXT] \| delete N [--yes]]` | Your [Diagnostics](dashboard.md#diagnostics) entries: lists them, or hands a change to the service (it must be running; root, an administrator, or on Linux the `droptrace-logs` group). `--when "YYYY-MM-DD HH:MM"`, `--until`, `--compare yes` (show [what was measured before and since](dashboard.md#diagnostics)), `--by technician` (not you), `--device` with `--event` (a step tried, again for more), `--condition`, `--notes`, `--photo FILE` and more: `droptrace diagnostics help`. `edit` changes only what's given (`--remove-photo K`, `--photo-caption K TEXT`); `upgrade` shows an entry from an older version as it is and as it would be in the current layout, and asks before saving it; `photo` adds a photo (JPEG or PNG, up to 10 MB, four an entry). In Docker: `docker exec droptrace droptrace diagnostics …`. |
| `export ...` | Makes any [export](#exports). |
| `start`, `stop`, `restart` | Controls the service. |
| `import FILE [--name NAME]` | Makes a new profile from a [Viewer export](viewer.md#make-a-viewer-export), to [move to another computer](configuration.md#moving-to-another-computer): its settings, and its logs byte for byte, named after the computer it came from (or NAME). Every file must match the export's manifest. The active profile doesn't change. Needs root or an administrator (not in user mode). |
| `viewer [FILE] [--browser] [--no-open]` | Opens a Viewer export, evidence ZIP, or ZIP, `.tar.gz` or folder of logs in a read-only dashboard: see [DropTrace Viewer](viewer.md). |
| `collect [--days N] [--out FILE.zip]` | Saves the last N days (default 7) as the evidence ZIP (the same as `export zip`). |
| `web-password [--user NAME] [--stdin] [--print]` | Sets the web page's login: asks for the password twice without showing it (or reads one line from standard input, for scripts), and saves only its salted hash as `WEB_PASSWORD_HASH` in `secrets.conf`. `--user` sets `WEB_USER` in the same save; without it, it keeps `WEB_USER`, or asks for one if it's empty (with `--stdin`, give `--user`). Run it as root or an administrator. `--print` saves nothing and prints the hash instead, to paste into `secrets.conf` or `DT_WEB_PASSWORD_HASH` yourself. |
| `cert [show \| renew]` | The web page's HTTPS certificate: `show` prints its names, expiry and fingerprint; `renew` makes a new self-signed one (as root / administrator), used after a restart. See [HTTPS](server.md#https). |
| `cleanup` | Runs log cleanup now. It also runs by itself. |
| `test-alert [N]` | Sends a test through alert channel N, or every channel that's on (as root / administrator, since their secrets are in `secrets.conf`). |
| `healthcheck` | Exits 0 if the monitor is running and recording (Docker uses this). |
| `run` | Runs the monitor in this window instead of as a service. Ctrl+C stops it. |
| `service` | Runs the monitor as the installed service: what the service starts (systemd, OpenRC, runit, SysV, Docker; on Windows only the service manager can start it). Its log says `server` where `run`'s says `cli`. |
| `web-mfa [setup \| recovery-codes \| off]` | Two-step sign-in for the web page. With nothing, says whether it's on and how many recovery codes are left. `setup` shows the secret to type into an authenticator app (the web page's Settings shows a QR code too), asks for a code from it, then saves it and shows the ten one-time recovery codes. `recovery-codes` makes new ones (the old ones stop working). `off` turns it off without a code, for a lost phone. Run it as root or an administrator. `--print` (with `setup` or `recovery-codes`) saves nothing and prints the values for Docker's `.env` instead ([Docker](docker.md#settings-and-data)). |
| `install [KEY=value ...]` | Installs as a service (what the installers run). Linux: copies the program to `/usr/local/bin/droptrace`, writes the config if there isn't one, and sets up systemd, OpenRC, runit or SysV; `--no-start` skips starting it. Windows: without the MSI; `--no-tray` leaves out the tray icon. Settings given here are saved into the config. `--server` turns on the web page (HTTPS on 443 unless `WEB_PORT` is given; `--http` for plain HTTP on 80); when the page would have no login and someone's at a terminal, it asks for one as `web-password` does (Enter skips it); `--no-dynamic-setup` skips measuring the connection; `--firewall` opens the web page's ports in Windows Firewall, firewalld or ufw (`WEB_FIREWALL=on`; otherwise the firewall is left alone). |
| `uninstall [--purge]` | Removes what install did. `--purge` also deletes the config and logs: the whole standard log folder (`/var/log/droptrace`, or `C:\ProgramData\DropTrace\logs`), deleted profiles' logs included, and from a custom `LOG_DIR` only the files DropTrace wrote, your own Welcome Wizard marker (so it shows again) and, on Linux, the `droptrace` user and `droptrace-logs` group. Firewall ports you opened yourself stay open. |
| `desktop-install`, `desktop-uninstall` | Linux: adds or removes the desktop app's menu entry, autostart and admin prompt (`install.sh --gui` runs it). Uninstalling closes the app where it's open. |
| `logs-access` | Linux: lets your account read the logs (`sudo droptrace logs-access`, or **Give access** in the desktop app): adds it to the `droptrace-logs` group. Log out and back in once for it to take effect. |
| `tray` | Opens the desktop app (`droptrace-gui` does this by itself). |
| `default-config [events\|report\|secrets\|compose] [--out FILE]` | Prints (or saves) `droptrace.conf`, `events.conf`, `report.conf`, `secrets.conf` with every setting and its default (the same files every edition writes), or the server's `docker-compose.yml`. The [Configurator](configurator.md) makes them with your own settings. |
| `update [--check] [--yes] [--reinstall]` | Updates to the latest release, as root or administrator, keeping the edition, settings and logs: the download is checked against the release's signed `SHA256SUMS` first. `--check` only says whether there's a newer version; `--yes` doesn't ask (for scripts); `--reinstall` installs the latest release again when you have it (a repair). Docker and Flatpak say how to update them instead. See [updating](updating.md). To have it done by itself, set `UPDATE_AUTO` ([Automatic updates](automatic-updates.md)): `status` then says what's next, and the timer behind it runs `update --auto`, which isn't for running by hand. |
| `configurator [--no-open]`, `configurator --out FOLDER` | Opens the [Configurator](configurator.md#from-the-program) for this version in your browser, to make config files; it changes nothing here. With `--profile NAME` it starts from that profile. `--out` saves the page as files for a web server. |
| `version` | Shows the version, the edition (`cli`, `gui` or `viewer`) and the platform. |

Every command takes `--profile NAME` to use that profile's settings and logs instead of the active one's (`droptrace --profile Work export pdf`), or `--config FILE` to use another config file outside the profiles.

```bash
sudo droptrace set "TARGETS=1.1.1.1 Cloudflare, 9.9.9.9 Quad9" KEEP_DAYS=180
droptrace export pdf --days 30 --out ~/isp-report.pdf
droptrace status
```

## Exports

`droptrace export WHAT [period] [--out FILE]` makes what the dashboard's Export page makes ([what's in each](dashboard.md#downloads)):

| `WHAT` | Makes |
|---|---|
| `pdf` | The ISP fault report |
| `zip` | The evidence pack: the PDF, a text summary, CSV tables and the logs |
| `ai` | The [AI analysis export](dashboard.md#ai-analysis-export): the data and logs, with a guide for an AI assistant (no name, service number or secrets) |
| `csv` | One table as CSV: `--table incidents` (the default), `events`, `minutes` or `speedtests` |
| `txt` | The text summary |
| `log` | The full log: the raw, events and system logs together |
| `hits` | The raw log's failures, as the earlier `.hits.log` held: the rounds when a target missed, each dropout and its traceroutes, and the lines saying what measured them and how |
| `viewer` | A [DropTrace Viewer export](viewer.md#make-a-viewer-export): exactly what the Viewer needs to show this dashboard elsewhere |

The period is the last 7 days unless given: `--days N`, or `--from 2026-11-01 [--to 2026-11-30]` (whole days), or with times to the minute, in the logs' time zone: `--from "2026-11-30 22:00" --to "2026-12-01 06:00"`. Without `--out` the file is saved in the current folder, named after what it is and the period; `--out -` prints it instead. `export viewer` also takes `--all` (every day on record) and `--all-profiles` (one export per profile, into the folder `--out` names).

```bash
droptrace export zip --from 2026-11-01 --to 2026-11-30
droptrace export csv --table speedtests --out -
```
