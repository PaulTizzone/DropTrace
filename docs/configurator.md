# DropTrace Configurator

**Open it: <https://paultizzone.github.io/DropTrace/configurator/>**

A web page that makes DropTrace's config files with the same Settings page as the desktop app, so a server, a Docker host or a fleet of machines can be set up without typing settings by hand. Open your current files to update them, or start from the defaults, then download the results or copy them.

It's DropTrace itself, built for WebAssembly, running in your browser: the same defaults, help text, checks and event rule editor as the program. Nothing you open or type is sent anywhere, stored, or fetched from anywhere but the page's own site, and nothing needs installing.

## What it makes

| Mode | Files |
|---|---|
| **Programs** (CLI, desktop app, server, Docker) | `droptrace.conf`, `events.conf` and `report.conf`, plus a `docker-compose.yml` for the server edition with your settings in it |
| **Scripts** | `droptrace-scripts.conf` (for the scripts, which are [on hold for a rewrite](known-limitations.md#the-scripts-and-rmm-scripts-are-on-hold-for-a-rewrite)) |

Each file can be downloaded, copied, or copied as shell lines that write it (`cat > droptrace.conf <<'DROPTRACE_EOF' …`), for pasting into an SSH session in the folder it goes in. **Line endings for the downloads** picks Linux (LF, the default) or Windows (CRLF, as the program writes its own files on Windows); opening a file with Windows line endings picks Windows. `docker-compose.yml` always has Linux ones. The program reads either.

**Updating files:** open them with **Open config files…** (or drop them on the page, or paste one in). Only the lines for settings you change are rewritten: comments, order and anything else in them are kept, as `droptrace set` does. A file in another config format (from another DropTrace version) is refused, as the program refuses it. A file that wasn't opened is only included when something in it changed, made from the defaults plus your changes, and the page says so: open your own copy to keep what's in it.

**The Compose file** is the repo's [docker-compose.yml](../docker-compose.yml) with your settings as `DT_` lines (only those that differ from the defaults; `LOG_DIR` is left out, as Docker keeps each profile's logs in `/data/<profile>`). It always turns the web page on (443, or your port), since that's what the server edition is for.

## What it never does

- **Secrets.** It never reads or writes `secrets.conf`, the web page's password or the webhook URL: one found in an opened file is taken out, and the page says so. Set them on the machine: `sudo droptrace web-password`, and `echo 'WEBHOOK_URL=https://…' | sudo droptrace set --stdin`. In Docker both go in the `.env` file beside `docker-compose.yml` (its top says how), never in the file itself.
- **Tests.** The desktop app's Test buttons (ping, DNS, TCP, public IP) need the program on the machine, so they aren't there; the router and network adapter are typed in rather than found.
- **Applying them.** It hands you the files; putting them on a machine is up to you (below).

## Using the files

| Edition | Where they go |
|---|---|
| Programs | The profile's folder: `/etc/droptrace/profiles/default/` on Linux, `C:\ProgramData\DropTrace\profiles\default\` on Windows (as root or an administrator; see [where files go](configuration.md#where-files-go)). Then `droptrace check` and `droptrace restart`. |
| Scripts | `/etc/droptrace/`, `C:\ProgramData\DropTrace\` or `/Library/Application Support/DropTrace/` (per-user installs: [Scripts](scripts.md)). Read the next time the scripts start. |
| Docker | `docker-compose.yml` in a folder of its own; follow the steps at its top. |

## Versions

The page is published from each release, so it makes files for the latest release (its version is under its title). A file from a newer DropTrace than the page knows is refused rather than changed.

## Running it yourself

To use it offline, or a version other than the latest, build it from the repo and serve the folder over HTTP (WebAssembly doesn't load from a `file://` page):

```bash
configurator/build.sh                                # -> dist/configurator/
python3 -m http.server -d dist/configurator 8000     # then open http://127.0.0.1:8000/
```
