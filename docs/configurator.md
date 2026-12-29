# DropTrace Configurator

**Open it: <https://paultizzone.github.io/DropTrace/configurator/>** (for the latest release), or run `droptrace configurator` on a computer that has DropTrace: [offline, and for the version installed there](#from-the-program).

A web page that makes DropTrace's config files with the same Settings page as the desktop app, so a server, a Docker host or a fleet of machines can be set up without typing settings by hand. Open your current files to update them, or start from the defaults, then download the results or copy them.

It's DropTrace itself: the same defaults, help text, checks and event rule editor as the program. The website's is built for WebAssembly and runs in your browser. Nothing you open or type is sent anywhere, stored, or fetched from anywhere but the page's own site, and nothing needs installing.

## What it makes

| Mode | Files |
|---|---|
| **Programs** (CLI, desktop app, server, Docker) | `droptrace.conf`, `events.conf` and `report.conf`, plus a `docker-compose.yml` for the server edition with your settings in it |

Each file can be downloaded, copied, or copied as shell lines that write it (`cat > droptrace.conf <<'DROPTRACE_EOF' …`), for pasting into an SSH session as root. **For the profile** takes a [profile](configuration.md#profiles)'s name, and the steps shown and the copied shell lines then use its folder. **Line endings for the downloads** picks Linux (LF, the default) or Windows (CRLF, as the program writes its own files on Windows); opening a file with Windows line endings picks Windows. `docker-compose.yml` always has Linux ones. The program reads either.

**Updating files:** open them with **Open config files…** (or drop them on the page, or paste one in). Only the lines for settings you change are rewritten: comments, order and anything else in them are kept, as `droptrace set` does. A file in another config format (from another DropTrace version) is refused, as the program refuses it. A file that wasn't opened is only included when something in it changed, made from the defaults plus your changes, and the page says so: open your own copy to keep what's in it.

**The Compose file** is the repo's [docker-compose.yml](../docker-compose.yml) with your settings as `DT_` lines (only those that differ from the defaults; `LOG_DIR` is left out, as Docker keeps each profile's logs in `/data/<profile>`). It always turns the web page on (443, or your port), since that's what the server edition is for.

## What it never does

- **Secrets.** It never reads or writes `secrets.conf`, the web page's password or an alert channel's URL, token or password: one found in an opened file is taken out, and the page says so. It sets up the channels without them. Set them on the machine: `sudo droptrace web-password`, and `echo 'ALERT_1_URL=https://…' | sudo droptrace set --stdin`. In Docker both go in the `.env` file beside `docker-compose.yml` (its top says how), never in the file itself.
- **Tests.** The desktop app's Test buttons (ping, DNS, TCP, TLS, public IP) need the program on the machine, so they aren't there; the router and network adapter are typed in rather than found.
- **Applying them.** It hands you the files; putting them on a machine is up to you (below).

## Using the files

| Edition | Where they go |
|---|---|
| Programs | The profile's folder, which the page names: `/etc/droptrace/profiles/default/` on Linux, `C:\ProgramData\DropTrace\profiles\default\` on Windows, for the profile `default` (as root or an administrator; see [where files go](configuration.md#where-files-go)). Then `droptrace check` and `droptrace restart`. |
| Docker | `docker-compose.yml` in a folder of its own; follow the steps at its top. |

## From the program

```bash
droptrace configurator                       # opens the page in your browser
droptrace --profile office configurator      # with this computer's profile "office" open
droptrace configurator --out FOLDER          # saves the page, to put on a web server of your own
```

- **It works offline and always matches the version installed**, so use it for a computer that isn't on the latest release. It still only makes files: nothing on this computer is changed.
- **This computer's profiles** can be opened as a starting point. `secrets.conf` is never read, and a secret found in another file is taken out, as above.
- Like the [Viewer](viewer.md), it listens on `127.0.0.1` only, on a port picked each time, and lets in only the browser given its one-time address. It stops half an hour after the page is closed, or with Ctrl+C. `--no-open` prints the address without opening a browser.
- **`--out`** writes into a new or empty folder, or over a copy it saved before. The page needs a web server: browsers don't run it from a `file://` address. To try it: `python3 -m http.server -d FOLDER 8000`, then <http://127.0.0.1:8000/>. The releases' programs can do this; one you built with plain `go build` can't ([building](building.md#building)).
- Not in Docker, where no browser can reach it: use the website, or another computer.

## Versions

The website is published from each release, so it makes files for the latest release (its version is under its title). For any other version, use `droptrace configurator` on a computer that has it. A file from a newer DropTrace than the page knows is refused rather than changed.
