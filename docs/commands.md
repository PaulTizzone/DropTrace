# The `droptrace` command

Every program edition (CLI, server and desktop app, on Linux and Windows) is the same `droptrace` command; the server adds the web page and the desktop app adds the window. On Windows it's on the PATH after installing. The [scripts](scripts.md#commands) have their own, similar commands.

## The CLI edition

The CLI edition is just this command and the service, with no web page and no window: one file with no dependencies.

```bash
# Linux (any distro, as root)
curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh
```

On Windows, download `droptrace-cli-windows-amd64.exe` (or `-arm64.exe`) from the [latest release](https://github.com/PaulTizzone/droptrace/releases/latest), rename it `droptrace.exe`, and run `.\droptrace.exe install` in an administrator PowerShell.

Reports come from `droptrace collect` (a ZIP with the PDF report, logs and data) and `droptrace status`.

## Commands

Commands that change things need root (Linux) or an administrator prompt (Windows).

| Command | What it does |
|---|---|
| `status` | Is it running, and what's the connection doing right now. Exit code 0 when it's running, so it works in scripts. |
| `check` | Checks the config and shows every setting and where it came from (default, file, or `DT_` variable). |
| `set KEY=value ...` | Changes settings and restarts the service. Only those lines of the config change. |
| `start`, `stop`, `restart` | Controls the service. (`on` and `off` work too, like the scripts.) |
| `collect [--days N] [--out FILE.zip]` | Saves the last N days (default 7) as a ZIP: PDF report, text summary, logs and data. |
| `cleanup` | Runs log cleanup now. It also runs by itself. |
| `test-webhook` | Sends a test alert to `WEBHOOK_URL`. |
| `healthcheck` | Exits 0 if the monitor is running and recording (Docker uses this). |
| `run` | Runs the monitor in this window instead of as a service. Ctrl+C stops it. |
| `install [KEY=value ...]` | Installs as a service (what the installers run). Linux: copies the program to `/usr/local/bin/droptrace`, writes the config if there isn't one, and sets up systemd, OpenRC, runit or SysV; `--no-start` skips starting it. Windows: without the MSI; `--no-tray` leaves out the tray icon. Settings given here are saved into the config. |
| `uninstall [--purge]` | Removes what install did. `--purge` also deletes the config and logs. |
| `desktop-install`, `desktop-uninstall` | Linux: adds or removes the desktop app's menu entry, autostart and admin prompt (`install.sh --gui` runs it). |
| `tray` | Opens the desktop app (`droptrace-gui` does this by itself). |
| `default-config [--out FILE]` | Prints (or saves) a config with every setting and its default: the same `droptrace.conf` every edition writes. |
| `version` | Shows the version, the edition (`cli`, `server` or `gui`) and the platform. |

Every command takes `--config FILE` to use another config file (or set `DT_CONFIG`).

```bash
sudo droptrace set "TARGETS=1.1.1.1 Cloudflare, 9.9.9.9 Quad9" KEEP_DAYS=180
droptrace collect --days 30 --out ~/isp-evidence.zip
droptrace status
```
